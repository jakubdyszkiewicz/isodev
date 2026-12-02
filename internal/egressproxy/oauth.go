package egressproxy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jakubdyszkiewicz/isodev/internal/config"
	"github.com/jakubdyszkiewicz/isodev/internal/secrets"
)

// Token is the stored login of an OAuth service.
type Token struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	Expiry       time.Time `json:"expiry,omitempty"`
}

// Expired reports whether the access token has expired or is about to.
func (t Token) Expired() bool {
	return !t.Expiry.IsZero() && time.Until(t.Expiry) < time.Minute
}

// issuerClient talks to OAuth issuers. Issuers come from the user's own
// configuration, so there is no restriction on where it connects.
var issuerClient = &http.Client{Timeout: 30 * time.Second}

type oauthEndpoints struct {
	Authorization string `json:"authorization_endpoint"`
	Token         string `json:"token_endpoint"`
}

// discover finds the issuer's endpoints from its metadata document.
func discover(ctx context.Context, issuer string) (oauthEndpoints, error) {
	base := strings.TrimSuffix(issuer, "/")
	var lastErr error
	for _, path := range []string{"/.well-known/openid-configuration", "/.well-known/oauth-authorization-server"} {
		var e oauthEndpoints
		err := getJSON(ctx, base+path, &e)
		if err == nil && e.Authorization != "" && e.Token != "" {
			return e, nil
		}
		if err == nil {
			err = fmt.Errorf("%s%s lists no authorization and token endpoints", base, path)
		}
		lastErr = err
	}
	return oauthEndpoints{}, fmt.Errorf("discover the endpoints of issuer %s: %w", issuer, lastErr)
}

func getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := issuerClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", u, resp.Status)
	}
	return json.Unmarshal(body, v)
}

// rejectedError is an OAuth error response: the issuer understood the request
// and refused it, so retrying won't help.
type rejectedError struct{ msg string }

func (e rejectedError) Error() string { return e.msg }

// tokenRequest posts a token request and decodes the response. previous
// supplies the refresh token when the issuer doesn't send a new one.
func tokenRequest(ctx context.Context, tokenURL string, form url.Values, previous Token) (Token, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := issuerClient.Do(req)
	if err != nil {
		return Token{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Token{}, err
	}
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    any    `json:"expires_in"`
		Error        string `json:"error"`
		Description  string `json:"error_description"`
	}
	decodeErr := json.Unmarshal(body, &out)
	if resp.StatusCode != http.StatusOK || out.Error != "" {
		detail := strings.TrimSpace(out.Error + " " + out.Description)
		if detail == "" {
			detail = resp.Status
		}
		err := fmt.Errorf("token request to %s failed: %s", tokenURL, detail)
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			return Token{}, rejectedError{err.Error()}
		}
		return Token{}, err
	}
	if decodeErr != nil || out.AccessToken == "" {
		return Token{}, fmt.Errorf("token response from %s has no access token", tokenURL)
	}
	tok := Token{AccessToken: out.AccessToken, RefreshToken: out.RefreshToken}
	if tok.RefreshToken == "" {
		tok.RefreshToken = previous.RefreshToken
	}
	// Some issuers send expires_in as a string.
	var seconds float64
	switch v := out.ExpiresIn.(type) {
	case float64:
		seconds = v
	case string:
		_, _ = fmt.Sscanf(v, "%f", &seconds)
	}
	if seconds > 0 {
		tok.Expiry = time.Now().Add(time.Duration(seconds) * time.Second).UTC().Truncate(time.Second)
	}
	return tok, nil
}

// refreshOAuth exchanges the refresh token for a new access token.
func refreshOAuth(ctx context.Context, svc config.OAuthService, tok Token) (Token, error) {
	endpoints, err := discover(ctx, svc.Login.Issuer)
	if err != nil {
		return Token{}, err
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok.RefreshToken}, "client_id": {svc.Login.ClientID}}
	if svc.Login.Scope != "" {
		form.Set("scope", svc.Login.Scope)
	}
	if svc.Login.Audience != "" {
		form.Set("audience", svc.Login.Audience)
	}
	return tokenRequest(ctx, endpoints.Token, form, tok)
}

// LoadToken returns the stored login of the OAuth service name, or
// secrets.ErrNotFound.
func LoadToken(store secrets.Store, name string) (Token, error) {
	data, err := store.Get(oauthSecret(name))
	if err != nil {
		return Token{}, err
	}
	return parseToken(data)
}

func parseToken(data []byte) (Token, error) {
	var tok Token
	if err := json.Unmarshal(data, &tok); err != nil || tok.AccessToken == "" {
		return Token{}, errors.New("stored OAuth login is invalid; log in again")
	}
	return tok, nil
}

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// LoginOptions adjusts Login.
type LoginOptions struct {
	// Out receives the URL to open.
	Out io.Writer
	// OpenBrowser opens the login URL. A nil function or a failure leaves it
	// to the user to open the printed URL.
	OpenBrowser func(url string) error
	// Timeout is how long to wait for the login; the default is five minutes.
	Timeout time.Duration
}

// authorization is one authorization code request with PKCE.
type authorization struct {
	// name is what the user logs in to, for messages.
	name string
	// endpoint is the issuer's authorization endpoint.
	endpoint    string
	redirectURL string
	// params are added to the request, next to the standard ones.
	params url.Values
}

// authorize sends the user to the issuer and waits for the redirect back. It
// listens on the redirect URL only until then, and returns the authorization
// code with the PKCE verifier that redeems it.
func authorize(ctx context.Context, a authorization, opts LoginOptions) (string, string, error) {
	redirect, err := url.Parse(a.redirectURL)
	if err != nil {
		return "", "", err
	}
	state, err := randomString(24)
	if err != nil {
		return "", "", err
	}
	verifier, err := randomString(48)
	if err != nil {
		return "", "", err
	}
	challenge := sha256.Sum256([]byte(verifier))

	type result struct {
		code string
		err  error
	}
	results := make(chan result, 1)
	path := redirect.Path
	if path == "" {
		path = "/"
	}
	mux := http.NewServeMux()
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var res result
		switch {
		case q.Get("state") != state:
			http.Error(w, "This login wasn't started by isodev.", http.StatusBadRequest)
			return // Not ours; keep waiting.
		case q.Get("error") != "":
			res.err = fmt.Errorf("the issuer refused the login: %s", strings.TrimSpace(q.Get("error")+" "+q.Get("error_description")))
		case q.Get("code") == "":
			res.err = errors.New("the issuer returned no authorization code")
		default:
			res.code = q.Get("code")
		}
		message := "Login complete. You can close this tab."
		if res.err != nil {
			message = "Login failed: " + res.err.Error()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, "<!doctype html><title>isodev</title><p>%s</p>", html.EscapeString(message))
		select {
		case results <- res:
		default:
		}
	})
	// "localhost" can mean either address family to the browser.
	addresses := []string{net.JoinHostPort("127.0.0.1", redirect.Port())}
	if redirect.Hostname() == "localhost" {
		addresses = append(addresses, net.JoinHostPort("::1", redirect.Port()))
	}
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	defer server.Close()
	for i, addr := range addresses {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			if i > 0 {
				continue // IPv6 may be unavailable.
			}
			return "", "", fmt.Errorf("listen on the redirect URL %s: %w", a.redirectURL, err)
		}
		go func() { _ = server.Serve(l) }()
	}

	q := url.Values{
		"response_type":         {"code"},
		"redirect_uri":          {a.redirectURL},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	for k, v := range a.params {
		q[k] = v
	}
	authURL := a.endpoint
	if strings.Contains(authURL, "?") {
		authURL += "&" + q.Encode()
	} else {
		authURL += "?" + q.Encode()
	}
	if opts.Out != nil {
		fmt.Fprintf(opts.Out, "Open this URL to log in to %s:\n\n  %s\n\nWaiting for the login to complete...\n", a.name, authURL)
	}
	if opts.OpenBrowser != nil {
		_ = opts.OpenBrowser(authURL)
	}
	select {
	case res := <-results:
		return res.code, verifier, res.err
	case <-ctx.Done():
		return "", "", fmt.Errorf("login to %s didn't complete: %w", a.name, ctx.Err())
	}
}

// Login signs in to the OAuth service with the authorization code flow and
// PKCE, and stores the tokens.
func Login(ctx context.Context, store secrets.Store, name string, svc config.OAuthService, opts LoginOptions) (Token, error) {
	if opts.Timeout == 0 {
		opts.Timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	endpoints, err := discover(ctx, svc.Login.Issuer)
	if err != nil {
		return Token{}, err
	}
	params := url.Values{"client_id": {svc.Login.ClientID}}
	if svc.Login.Scope != "" {
		params.Set("scope", svc.Login.Scope)
	}
	if svc.Login.Audience != "" {
		params.Set("audience", svc.Login.Audience)
	}
	code, verifier, err := authorize(ctx, authorization{name: name, endpoint: endpoints.Authorization, redirectURL: svc.Login.RedirectURL, params: params}, opts)
	if err != nil {
		return Token{}, err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {svc.Login.RedirectURL},
		"client_id":     {svc.Login.ClientID},
		"code_verifier": {verifier},
	}
	tok, err := tokenRequest(ctx, endpoints.Token, form, Token{})
	if err != nil {
		return Token{}, err
	}
	data, err := json.Marshal(tok) //nolint:gosec // Encoded for the secret store.
	if err != nil {
		return Token{}, err
	}
	return tok, store.Set(oauthSecret(name), data)
}
