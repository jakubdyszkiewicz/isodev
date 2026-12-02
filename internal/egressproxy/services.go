package egressproxy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jakubdyszkiewicz/isodev/internal/config"
)

// service is a set of hosts whose requests get credentials.
type service struct {
	name string
	// secrets are the credentials the service uses. While none is stored, the
	// hosts of a built-in service pass through the proxy untouched.
	secrets []string
	// explicit services are configured by the user, so a missing credential
	// is an error instead.
	explicit bool
	// apply adds the credential to a request to host.
	apply func(ctx context.Context, r *http.Request, host string) error
	// answer, if set, may respond to a request itself instead of forwarding it.
	answer func(w http.ResponseWriter, r *http.Request, host string) bool
}

// credentialError is a problem with a stored credential that the user fixes
// with an isodev command. Its text is sent to the client.
type credentialError struct{ msg string }

func (e credentialError) Error() string { return e.msg }

// headerRule replaces a credential header that a request carries. A request
// without the header is left alone: the client chooses how it authenticates,
// and a request without a credential doesn't get one.
type headerRule struct {
	header, format string
	// secret holds the token, and missing says what to do when there is none.
	secret, missing string
}

func (s *Server) applyRules(r *http.Request, rules []headerRule) error {
	for _, rule := range rules {
		if r.Header.Get(rule.header) == "" {
			continue
		}
		token, err := s.staticToken(rule.secret, rule.missing)
		if err != nil {
			return err
		}
		r.Header.Set(rule.header, strings.ReplaceAll(rule.format, "{token}", token))
	}
	return nil
}

// ruleService is a built-in service that only applies header rules.
func (s *Server) ruleService(name string, rules []headerRule) *service {
	svc := &service{name: name, apply: func(_ context.Context, r *http.Request, _ string) error {
		return s.applyRules(r, rules)
	}}
	for _, rule := range rules {
		svc.secrets = append(svc.secrets, rule.secret)
	}
	return svc
}

// services indexes the proxy's services by host.
func (s *Server) buildServices() {
	s.services = map[string]*service{}
	add := func(svc *service, hosts ...string) {
		for _, h := range hosts {
			s.services[h] = svc
		}
	}
	const command = "isodev egress-proxy "
	add(&service{name: "github", secrets: []string{secretGitHub}, apply: s.applyGitHub}, config.EgressProxyServiceHosts()["github"]...)
	// Claude Code sends Authorization with a subscription token and X-Api-Key
	// with an API key; each is replaced with the stored one of its kind.
	add(s.ruleService("claude", []headerRule{
		{"Authorization", "Bearer {token}", SecretClaudeOAuthToken, "no Claude OAuth token is stored; store one with: " + command + "claude set oauth-token"},
		{"X-Api-Key", "{token}", SecretClaudeAPIKey, "no Claude API key is stored; store one with: " + command + "claude set api-key"},
	}), "api.anthropic.com")
	add(&service{name: "codex", secrets: []string{secretCodex}, apply: s.applyCodex, answer: s.answerCodex}, "chatgpt.com", "auth.openai.com")
	add(s.ruleService("codex", []headerRule{
		{"Authorization", "Bearer {token}", SecretCodexAPIKey, "no OpenAI API key is stored; store one with: " + command + "codex set api-key"},
	}), "api.openai.com")
	for _, svc := range s.cfg.OAuth {
		name := svc.Name
		add(&service{name: "oauth." + name, secrets: []string{oauthSecret(name)}, explicit: true, apply: func(ctx context.Context, r *http.Request, _ string) error {
			return s.applyOAuth(ctx, r, name, svc)
		}}, svc.Hosts...)
	}
	for _, key := range s.cfg.APIKeys {
		name := key.Name
		missing := "no API key is stored for " + name + "; store one with: " + command + "api-key set " + name
		add(&service{name: "api_keys." + name, secrets: []string{APIKeySecret(name)}, explicit: true, apply: func(_ context.Context, r *http.Request, _ string) error {
			return modifyHeaders(r, key.ModifyHeaders, func() (string, error) { return s.staticToken(APIKeySecret(name), missing) })
		}}, key.Hosts...)
	}
}

// modifyHeaders applies a service's header rules to a request. The token is
// only fetched if a rule needs it, so a request that gets no credential also
// causes no refresh and no error about a missing one.
func modifyHeaders(r *http.Request, m config.ModifyHeaders, token func() (string, error)) error {
	apply := append([]config.HeaderValue{}, m.Set...)
	for _, h := range m.Replace {
		if r.Header.Get(h.Name) != "" {
			apply = append(apply, h)
		}
	}
	for _, h := range m.Remove {
		r.Header.Del(h)
	}
	if len(apply) == 0 {
		return nil
	}
	value, err := token()
	if err != nil {
		return err
	}
	for _, h := range apply {
		r.Header.Set(h.Name, strings.ReplaceAll(h.Value, "{token}", value))
	}
	return nil
}

// staticToken returns a stored token that is used as it is. missing is the
// message for when there is none.
func (s *Server) staticToken(secret, missing string) (string, error) {
	data, found, err := s.vault.get(secret)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(data))
	if !found || token == "" {
		return "", credentialError{missing}
	}
	return token, nil
}

// GitHub gets its token on every request, also those without a credential:
// Git sends none until a server asks for one.
func (s *Server) applyGitHub(_ context.Context, r *http.Request, host string) error {
	token, err := s.staticToken(secretGitHub, "no GitHub token is stored; store one with: isodev egress-proxy github set token")
	if err != nil {
		return err
	}
	switch host {
	case "github.com", "gist.github.com":
		// Git over HTTPS takes the token as a password.
		r.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)))
	default:
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return nil
}

// keyedMutex serializes token refreshes per service.
type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func (k *keyedMutex) lock(key string) func() {
	k.mu.Lock()
	if k.locks == nil {
		k.locks = map[string]*sync.Mutex{}
	}
	m := k.locks[key]
	if m == nil {
		m = &sync.Mutex{}
		k.locks[key] = m
	}
	k.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// oauthToken returns a valid access token of the OAuth service, refreshing
// and storing it when it has expired.
func (s *Server) oauthToken(ctx context.Context, name string, svc config.OAuthService) (string, error) {
	login := "; log in with: isodev egress-proxy oauth login " + name
	load := func(get func(string) ([]byte, bool, error)) (Token, error) {
		data, found, err := get(oauthSecret(name))
		if err != nil {
			return Token{}, err
		}
		if !found {
			return Token{}, credentialError{"not logged in to " + name + login}
		}
		tok, err := parseToken(data)
		if err != nil {
			return Token{}, credentialError{err.Error() + login}
		}
		return tok, nil
	}
	tok, err := load(s.vault.get)
	if err != nil {
		return "", err
	}
	if !tok.Expired() {
		return tok.AccessToken, nil
	}
	defer s.refreshes.lock(oauthSecret(name))()
	// Another request, or a login, may have replaced the token meanwhile.
	stored, _, err := s.vault.fresh(oauthSecret(name))
	if err != nil {
		return "", err
	}
	if tok, err = load(s.vault.get); err != nil {
		return "", err
	}
	if !tok.Expired() {
		return tok.AccessToken, nil
	}
	if tok.RefreshToken == "" {
		return "", credentialError{"the login to " + name + " has expired and has no refresh token" + login}
	}
	fresh, err := refreshOAuth(ctx, svc, tok)
	if err != nil {
		var rejected rejectedError
		if errors.As(err, &rejected) {
			return "", credentialError{err.Error() + login}
		}
		return "", err
	}
	data, err := json.Marshal(fresh) //nolint:gosec // Encoded for the secret store.
	if err != nil {
		return "", err
	}
	// The refresh took a while. If the user logged out or in again meanwhile,
	// that stands: the refreshed token is dropped.
	replaced, err := s.vault.replace(oauthSecret(name), stored, data)
	if err != nil {
		return "", err
	}
	if !replaced {
		s.logf("oauth.%s: the login changed during a refresh; the refreshed token was dropped", name)
		if tok, err = load(s.vault.get); err != nil {
			return "", err
		}
		if tok.Expired() {
			return "", credentialError{"the login to " + name + " changed during a refresh; try again"}
		}
		return tok.AccessToken, nil
	}
	s.logf("oauth.%s: refreshed the access token", name)
	return fresh.AccessToken, nil
}

func (s *Server) applyOAuth(ctx context.Context, r *http.Request, name string, svc config.OAuthService) error {
	return modifyHeaders(r, svc.ModifyHeaders, func() (string, error) { return s.oauthToken(ctx, name, svc) })
}

// codexAuth returns the Codex login with an access token that is valid for a
// while, refreshing and storing it when needed.
func (s *Server) codexAuth(ctx context.Context) (CodexAuth, error) {
	const hint = "; log in with: isodev egress-proxy codex oauth-login"
	load := func(get func(string) ([]byte, bool, error)) (CodexAuth, error) {
		data, found, err := get(secretCodex)
		if err != nil {
			return CodexAuth{}, err
		}
		if !found {
			return CodexAuth{}, credentialError{"no Codex login is stored" + hint}
		}
		auth, err := ParseCodexAuth(data)
		if err != nil {
			return CodexAuth{}, credentialError{"the stored Codex login is invalid" + hint}
		}
		return auth, nil
	}
	expiring := func(a CodexAuth) bool {
		exp := a.Expiry()
		return !exp.IsZero() && time.Until(exp) < 5*time.Minute
	}
	auth, err := load(s.vault.get)
	if err != nil || !expiring(auth) {
		return auth, err
	}
	defer s.refreshes.lock(secretCodex)()
	stored, _, err := s.vault.fresh(secretCodex)
	if err != nil {
		return CodexAuth{}, err
	}
	if auth, err = load(s.vault.get); err != nil || !expiring(auth) {
		return auth, err
	}
	fresh, err := refreshCodex(ctx, s.client, auth)
	if err != nil {
		var rejected rejectedError
		if errors.As(err, &rejected) {
			return CodexAuth{}, credentialError{err.Error()}
		}
		return CodexAuth{}, err
	}
	data, err := fresh.Marshal()
	if err != nil {
		return CodexAuth{}, err
	}
	// As for OAuth logins: a login deleted or replaced during the refresh stands.
	replaced, err := s.vault.replace(secretCodex, stored, data)
	if err != nil {
		return CodexAuth{}, err
	}
	if !replaced {
		s.logf("codex: the login changed during a refresh; the refreshed login was dropped")
		if auth, err = load(s.vault.get); err != nil {
			return CodexAuth{}, err
		}
		if expiring(auth) {
			return CodexAuth{}, credentialError{"the Codex login changed during a refresh; try again"}
		}
		return auth, nil
	}
	s.logf("codex: refreshed the login")
	return fresh, nil
}

func (s *Server) applyCodex(ctx context.Context, r *http.Request, host string) error {
	if host != "chatgpt.com" {
		return nil // Only the token endpoint of auth.openai.com is special; see answerCodex.
	}
	auth, err := s.codexAuth(ctx)
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+auth.Tokens.AccessToken)
	if id := auth.AccountID(); id != "" {
		r.Header.Set("ChatGPT-Account-Id", id)
	}
	return nil
}

// answerCodex answers Codex's token refreshes itself. The container only has
// placeholder tokens, so a refresh must not reach OpenAI; it gets placeholders
// that match the proxy's current login instead.
func (s *Server) answerCodex(w http.ResponseWriter, r *http.Request, host string) bool {
	if host != "auth.openai.com" || r.URL.Path != "/oauth/token" {
		return false
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return true
	}
	auth, err := s.codexAuth(r.Context())
	if err != nil {
		s.fail(w, "codex", err)
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(auth.placeholderTokens()) //nolint:gosec // Placeholders, not credentials.
	return true
}

// fail reports a request that the proxy couldn't add credentials to.
func (s *Server) fail(w http.ResponseWriter, service string, err error) {
	s.logf("%s: %v", service, err)
	msg := "isodev egress proxy: " + service + ": "
	var cred credentialError
	if errors.As(err, &cred) {
		msg += cred.msg
	} else {
		msg += "credentials are unavailable; see the proxy's log"
	}
	w.Header().Set("X-Isodev-Egress-Proxy-Error", "1")
	http.Error(w, msg, http.StatusBadGateway)
}

func (s *Server) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}
