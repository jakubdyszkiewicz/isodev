package egressproxy

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jakubdyszkiewicz/isodev/internal/secrets"
)

// Codex's ChatGPT login is a set of OAuth tokens in ~/.codex/auth.json: an
// access token for chatgpt.com, an ID token that describes the account, and a
// refresh token that is replaced each time it is used. The proxy keeps the
// real set and refreshes it. Containers get the same file with the token
// signatures cut off: Codex can still read the account and expiry from it,
// but the tokens authenticate nothing.

const (
	codexClientID    = "app_EMoamEEZ73f0CkXaXp7hrann"
	codexPlaceholder = "isodev-egress-proxy-placeholder"
)

// Codex's OAuth endpoints and the redirect URL registered for its client.
// Tests replace them.
var (
	codexTokenURL     = "https://auth.openai.com/oauth/token" //nolint:gosec // A URL, not a credential.
	codexAuthorizeURL = "https://auth.openai.com/oauth/authorize"
	codexRedirectURL  = "http://localhost:1455/auth/callback"
)

// codexScope is what `codex login` requests.
const codexScope = "openid profile email offline_access api.connectors.read api.connectors.invoke"

type codexTokens struct {
	IDToken      string `json:"id_token"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	AccountID    string `json:"account_id,omitempty"`
}

// CodexAuth is a parsed auth.json. Fields that isodev doesn't know are kept.
type CodexAuth struct {
	fields map[string]json.RawMessage
	Tokens codexTokens
}

// ParseCodexAuth reads an auth.json that holds a ChatGPT login.
func ParseCodexAuth(data []byte) (CodexAuth, error) {
	var a CodexAuth
	if err := json.Unmarshal(data, &a.fields); err != nil {
		return a, fmt.Errorf("not a Codex auth.json: %w", err)
	}
	if raw, ok := a.fields["tokens"]; ok {
		if err := json.Unmarshal(raw, &a.Tokens); err != nil {
			return a, fmt.Errorf("not a Codex auth.json: tokens: %w", err)
		}
	}
	if a.Tokens.AccessToken == "" || a.Tokens.RefreshToken == "" {
		return a, errors.New("this auth.json has no ChatGPT login; log in with `codex login` and choose ChatGPT. API keys aren't supported")
	}
	return a, nil
}

func (a CodexAuth) marshal(tokens codexTokens, refreshed time.Time) ([]byte, error) {
	out := map[string]json.RawMessage{}
	for k, v := range a.fields {
		out[k] = v
	}
	raw, err := json.Marshal(tokens) //nolint:gosec // Encoded for the secret store, or placeholders for containers.
	if err != nil {
		return nil, err
	}
	out["tokens"] = raw
	if !refreshed.IsZero() {
		out["last_refresh"], _ = json.Marshal(refreshed.UTC().Format(time.RFC3339Nano))
	}
	return json.MarshalIndent(out, "", "  ")
}

// Marshal encodes the login for the secret store.
func (a CodexAuth) Marshal() ([]byte, error) { return a.marshal(a.Tokens, time.Time{}) }

// AccountID is the ChatGPT account the tokens belong to.
func (a CodexAuth) AccountID() string {
	if a.Tokens.AccountID != "" {
		return a.Tokens.AccountID
	}
	var claims struct {
		Auth struct {
			AccountID string `json:"chatgpt_account_id"`
		} `json:"https://api.openai.com/auth"`
	}
	for _, token := range []string{a.Tokens.IDToken, a.Tokens.AccessToken} {
		if jwtClaims(token, &claims) && claims.Auth.AccountID != "" {
			return claims.Auth.AccountID
		}
	}
	return ""
}

// Describe returns the account's email and plan, when the ID token has them.
func (a CodexAuth) Describe() (string, string) {
	var claims struct {
		Email string `json:"email"`
		Auth  struct {
			Plan string `json:"chatgpt_plan_type"`
		} `json:"https://api.openai.com/auth"`
	}
	jwtClaims(a.Tokens.IDToken, &claims)
	return claims.Email, claims.Auth.Plan
}

// Expiry is when the access token expires; zero if it doesn't say.
func (a CodexAuth) Expiry() time.Time { return jwtExpiry(a.Tokens.AccessToken) }

// Placeholder returns an auth.json for containers: the same login with
// tokens that authenticate nothing.
func (a CodexAuth) Placeholder() ([]byte, error) {
	out := a
	out.fields = map[string]json.RawMessage{}
	for k, v := range a.fields {
		out.fields[k] = v
	}
	// A leftover API key would be a real credential.
	out.fields["OPENAI_API_KEY"] = json.RawMessage("null")
	return out.marshal(a.placeholderTokens(), time.Now())
}

func (a CodexAuth) placeholderTokens() codexTokens {
	return codexTokens{
		IDToken:      unsignJWT(a.Tokens.IDToken),
		AccessToken:  unsignJWT(a.Tokens.AccessToken),
		RefreshToken: codexPlaceholder,
		AccountID:    a.Tokens.AccountID,
	}
}

// unsignJWT replaces a JWT's signature, which leaves its claims readable and
// makes it worthless as a credential. Other tokens are replaced whole.
func unsignJWT(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return codexPlaceholder
	}
	return parts[0] + "." + parts[1] + "." + base64.RawURLEncoding.EncodeToString([]byte(codexPlaceholder))
}

// jwtClaims decodes the claims of a JWT into v without verifying it.
func jwtClaims(token string, v any) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return false
	}
	return json.Unmarshal(payload, v) == nil
}

func jwtExpiry(token string) time.Time {
	var claims struct {
		Exp float64 `json:"exp"`
	}
	if !jwtClaims(token, &claims) || claims.Exp == 0 {
		return time.Time{}
	}
	return time.Unix(int64(claims.Exp), 0)
}

// refreshCodex exchanges the refresh token for new tokens, as Codex does.
func refreshCodex(ctx context.Context, client *http.Client, a CodexAuth) (CodexAuth, error) {
	body, err := json.Marshal(map[string]string{
		"client_id":     codexClientID,
		"grant_type":    "refresh_token",
		"refresh_token": a.Tokens.RefreshToken,
		"scope":         "openid profile email",
	})
	if err != nil {
		return a, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, codexTokenURL, bytes.NewReader(body))
	if err != nil {
		return a, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return a, fmt.Errorf("refresh the Codex login: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return a, fmt.Errorf("refresh the Codex login: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("refresh the Codex login: %s", resp.Status)
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			return a, rejectedError{err.Error() + "; log in again with: isodev egress-proxy codex login"}
		}
		return a, err
	}
	var fresh codexTokens
	if err := json.Unmarshal(data, &fresh); err != nil || fresh.AccessToken == "" {
		return a, errors.New("refresh the Codex login: the response has no access token")
	}
	a.Tokens.AccessToken = fresh.AccessToken
	if fresh.IDToken != "" {
		a.Tokens.IDToken = fresh.IDToken
	}
	if fresh.RefreshToken != "" {
		a.Tokens.RefreshToken = fresh.RefreshToken
	}
	return a, nil
}

// CodexLogin signs in to ChatGPT as `codex login` does, with the
// authorization code flow and PKCE on Codex's client, and stores the login.
// It listens on port 1455, the redirect URL registered for that client, so
// Codex must not be logging in at the same time.
func CodexLogin(ctx context.Context, store secrets.Store, opts LoginOptions) (CodexAuth, error) {
	if opts.Timeout == 0 {
		opts.Timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	code, verifier, err := authorize(ctx, authorization{
		name:        "ChatGPT",
		endpoint:    codexAuthorizeURL,
		redirectURL: codexRedirectURL,
		params: url.Values{
			"client_id":                  {codexClientID},
			"scope":                      {codexScope},
			"id_token_add_organizations": {"true"},
			"codex_cli_simplified_flow":  {"true"},
			"originator":                 {"codex_cli_rs"},
		},
	}, opts)
	if err != nil {
		return CodexAuth{}, err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {codexRedirectURL},
		"client_id":     {codexClientID},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, codexTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return CodexAuth{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := issuerClient.Do(req)
	if err != nil {
		return CodexAuth{}, fmt.Errorf("complete the ChatGPT login: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return CodexAuth{}, fmt.Errorf("complete the ChatGPT login: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return CodexAuth{}, fmt.Errorf("complete the ChatGPT login: the token request was refused: %s", resp.Status)
	}
	var tokens codexTokens
	if err := json.Unmarshal(data, &tokens); err != nil || tokens.AccessToken == "" || tokens.RefreshToken == "" {
		return CodexAuth{}, errors.New("complete the ChatGPT login: the response has no access and refresh token")
	}
	// The same file that `codex login` writes.
	auth := CodexAuth{Tokens: tokens, fields: map[string]json.RawMessage{
		"auth_mode":      json.RawMessage(`"chatgpt"`),
		"OPENAI_API_KEY": json.RawMessage("null"),
	}}
	auth.Tokens.AccountID = auth.AccountID()
	stored, err := auth.marshal(auth.Tokens, time.Now())
	if err != nil {
		return CodexAuth{}, err
	}
	return auth, store.Set(secretCodex, stored)
}
