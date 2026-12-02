package egressproxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jakubdyszkiewicz/isodev/internal/config"
	"github.com/jakubdyszkiewicz/isodev/internal/secrets"
	"github.com/jakubdyszkiewicz/isodev/internal/testutil"
)

// upstreamRequest is what the fake upstream saw.
type upstreamRequest struct {
	Host   string
	Path   string
	Header http.Header
}

// harness runs a proxy in front of one fake TLS upstream that stands in for
// every host, and a client configured as a container would be.
type harness struct {
	t        *testing.T
	store    secrets.Files
	server   *Server
	proxy    *httptest.Server
	upstream *httptest.Server
	client   *http.Client
	// token authenticates the container "isodev-test".
	token string

	mu   sync.Mutex
	seen []upstreamRequest
}

func newHarness(t *testing.T, cfg config.EgressProxy) *harness {
	t.Helper()
	testutil.Home(t) // The secrets lock lives in the state directory.
	h := &harness{t: t, store: secrets.Files{Dir: filepath.Join(t.TempDir(), "secrets")}}
	cfg.Listen = config.DefaultEgressProxyListen
	h.upstream = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.seen = append(h.seen, upstreamRequest{Host: r.Host, Path: r.URL.Path, Header: r.Header.Clone()})
		h.mu.Unlock()
		fmt.Fprint(w, "upstream")
	}))
	t.Cleanup(h.upstream.Close)

	ca, err := RotateCA(h.store, cfg)
	if err != nil {
		t.Fatal(err)
	}
	h.token, err = ContainerToken(h.store, "isodev-test")
	if err != nil {
		t.Fatal(err)
	}
	h.server = New(cfg, h.store)
	h.server.vault.ttl = 0
	h.server.Logf = t.Logf
	// Every upstream host is the fake server.
	h.server.dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, h.upstream.Listener.Addr().String())
	}
	pool := x509.NewCertPool()
	pool.AddCert(h.upstream.Certificate())
	h.server.transport.TLSClientConfig = &tls.Config{RootCAs: pool, ServerName: "example.com"}
	h.proxy = httptest.NewServer(h.server)
	t.Cleanup(func() { h.proxy.Close(); h.server.Close() })
	h.client = h.newClient(ca, false)
	return h
}

// newClient returns a client that uses the proxy and trusts only ca, or
// nothing at all with insecure.
func (h *harness) newClient(ca *CA, insecure bool) *http.Client {
	proxyURL, _ := url.Parse(h.proxy.URL)
	proxyURL.User = url.UserPassword("isodev-test", h.token)
	tlsConfig := &tls.Config{InsecureSkipVerify: insecure}
	if ca != nil {
		tlsConfig.RootCAs = x509.NewCertPool()
		tlsConfig.RootCAs.AddCert(ca.Cert)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), TLSClientConfig: tlsConfig}
	h.t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 10 * time.Second}
}

func (h *harness) set(name, value string) {
	h.t.Helper()
	if err := h.store.Set(name, []byte(value)); err != nil {
		h.t.Fatal(err)
	}
}

// do sends a request through the proxy and returns the response, its body
// and what the upstream saw, if the request reached it.
func (h *harness) do(client *http.Client, method, rawURL string, header http.Header) (*http.Response, string, *upstreamRequest) {
	h.t.Helper()
	h.mu.Lock()
	h.seen = nil
	h.mu.Unlock()
	req, err := http.NewRequest(method, rawURL, strings.NewReader(""))
	if err != nil {
		h.t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := client.Do(req)
	if err != nil {
		h.t.Fatalf("%s %s: %v", method, rawURL, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.seen) == 0 {
		return resp, string(body), nil
	}
	return resp, string(body), &h.seen[len(h.seen)-1]
}

func TestInjectsGitHubAndClaudeTokens(t *testing.T) {
	h := newHarness(t, config.EgressProxy{})
	h.set(secretGitHub, "ghp_real\n")
	h.set(secretClaude, "sk-ant-oat01-real")

	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:ghp_real"))
	for _, tc := range []struct{ url, want string }{
		{"https://api.github.com/user", "Bearer ghp_real"},
		{"https://uploads.github.com/x", "Bearer ghp_real"},
		{"https://github.com/owner/repo.git/info/refs?service=git-upload-pack", basic},
		{"https://api.anthropic.com/v1/messages", "Bearer sk-ant-oat01-real"},
	} {
		resp, body, seen := h.do(h.client, http.MethodGet, tc.url, http.Header{"Authorization": {"Bearer placeholder"}})
		if resp.StatusCode != http.StatusOK || body != "upstream" || seen == nil {
			t.Fatalf("%s: status %d, body %q", tc.url, resp.StatusCode, body)
		}
		u, _ := url.Parse(tc.url)
		if got := seen.Header.Get("Authorization"); got != tc.want || seen.Host != u.Host {
			t.Errorf("%s: upstream saw host %q and Authorization %q, want %q", tc.url, seen.Host, got, tc.want)
		}
	}
	// Git sends no credential until asked; GitHub gets the token anyway.
	if _, _, seen := h.do(h.client, http.MethodGet, "https://github.com/owner/repo.git/info/refs", nil); seen == nil || seen.Header.Get("Authorization") != basic {
		t.Errorf("request without a credential to github.com: %+v", seen)
	}
}

// Claude, OpenAI and api_keys services replace the credential header that a
// request carries, and only that one.
func TestReplacesOnlyHeadersTheClientSent(t *testing.T) {
	h := newHarness(t, config.EgressProxy{APIKeys: []config.APIKey{{
		Name:          "opencode-go",
		Hosts:         []string{"opencode.ai"},
		ModifyHeaders: config.ModifyHeaders{Replace: []config.HeaderValue{{Name: "Authorization", Value: "Bearer {token}"}, {Name: "X-Api-Key", Value: "{token}"}}},
	}}})
	h.set(SecretClaudeOAuthToken, "oauth-real")
	h.set(SecretClaudeAPIKey, "key-real")
	h.set(SecretCodexAPIKey, "openai-real")
	h.set(APIKeySecret("opencode-go"), "go-real")
	for _, tc := range []struct {
		url                        string
		sent                       http.Header
		wantAuthorization, wantKey string
	}{
		{"https://api.anthropic.com/v1/messages", http.Header{"Authorization": {"Bearer placeholder"}}, "Bearer oauth-real", ""},
		{"https://api.anthropic.com/v1/messages", http.Header{"X-Api-Key": {"placeholder"}}, "", "key-real"},
		{"https://api.anthropic.com/v1/messages", nil, "", ""},
		{"https://api.openai.com/v1/responses", http.Header{"Authorization": {"Bearer placeholder"}}, "Bearer openai-real", ""},
		{"https://opencode.ai/inference/go/openai/v1/chat/completions", http.Header{"Authorization": {"Bearer placeholder"}}, "Bearer go-real", ""},
		{"https://opencode.ai/inference/go/anthropic/v1/messages", http.Header{"X-Api-Key": {"placeholder"}}, "", "go-real"},
		{"https://opencode.ai/docs/", nil, "", ""},
	} {
		_, _, seen := h.do(h.client, http.MethodPost, tc.url, tc.sent)
		if seen == nil {
			t.Fatalf("%s with %v did not reach the upstream", tc.url, tc.sent)
		}
		if a, k := seen.Header.Get("Authorization"), seen.Header.Get("X-Api-Key"); a != tc.wantAuthorization || k != tc.wantKey {
			t.Errorf("%s with %v: upstream saw Authorization %q and X-Api-Key %q, want %q and %q", tc.url, tc.sent, a, k, tc.wantAuthorization, tc.wantKey)
		}
	}

	// A header whose credential isn't stored fails with what to run.
	if err := h.store.Delete(SecretClaudeAPIKey); err != nil {
		t.Fatal(err)
	}
	resp, body, seen := h.do(h.client, http.MethodPost, "https://api.anthropic.com/v1/messages", http.Header{"X-Api-Key": {"placeholder"}})
	if resp.StatusCode != http.StatusBadGateway || seen != nil || !strings.Contains(body, "claude set api-key") {
		t.Errorf("API key request without a stored key: %d %q", resp.StatusCode, body)
	}
	if err := h.store.Delete(APIKeySecret("opencode-go")); err != nil {
		t.Fatal(err)
	}
	resp, body, seen = h.do(h.client, http.MethodPost, "https://opencode.ai/inference/go/openai/v1/responses", http.Header{"Authorization": {"Bearer placeholder"}})
	if resp.StatusCode != http.StatusBadGateway || seen != nil || !strings.Contains(body, "api-key set opencode-go") {
		t.Errorf("api_keys request without a stored key: %d %q", resp.StatusCode, body)
	}
}

// A host without a stored credential, and any unknown host, is tunnelled: the
// client talks TLS to the upstream itself and nothing is added.
func TestTunnelsWithoutCredential(t *testing.T) {
	h := newHarness(t, config.EgressProxy{})
	client := h.newClient(nil, true)
	for _, target := range []string{"https://api.github.com/user", "https://example.org/"} {
		resp, _, seen := h.do(client, http.MethodGet, target, http.Header{"Authorization": {"Bearer mine"}})
		if seen == nil || seen.Header.Get("Authorization") != "Bearer mine" {
			t.Fatalf("%s: the request was changed: %+v", target, seen)
		}
		if !resp.TLS.PeerCertificates[0].Equal(h.upstream.Certificate()) {
			t.Errorf("%s: the connection was intercepted", target)
		}
	}
}

// The destination is the CONNECT target, so a Host header can't redirect a
// credential, and upstream sees the target as the host.
func TestHostHeaderDoesNotChooseDestination(t *testing.T) {
	h := newHarness(t, config.EgressProxy{})
	h.set(secretGitHub, "ghp_real")
	req, _ := http.NewRequest(http.MethodGet, "https://api.github.com/user", nil)
	req.Host = "attacker.example"
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.seen) != 1 || h.seen[0].Host != "api.github.com" {
		t.Fatalf("upstream saw %+v", h.seen)
	}
}

func TestRefusesPlainHTTPProxying(t *testing.T) {
	h := newHarness(t, config.EgressProxy{})
	resp, _, seen := h.do(h.client, http.MethodGet, "http://example.org/", nil)
	if resp.StatusCode != http.StatusBadRequest || seen != nil {
		t.Fatalf("status %d, upstream saw %+v", resp.StatusCode, seen)
	}
}

func TestPublicOnly(t *testing.T) {
	for addr, allowed := range map[string]bool{
		"127.0.0.1:80": false, "[::1]:80": false, "0.0.0.0:80": false, "169.254.169.254:80": false, "[fe80::1]:80": false,
		"140.82.112.3:443": true, "10.0.0.5:443": true, "[2606:50c0:8000::154]:443": true,
	} {
		if err := publicOnly("tcp", addr, nil); (err == nil) != allowed {
			t.Errorf("publicOnly(%s) = %v, want allowed=%v", addr, err, allowed)
		}
	}
}

func TestCAIsLimitedToConfiguredHosts(t *testing.T) {
	store := secrets.Files{Dir: t.TempDir()}
	cfg := config.EgressProxy{OAuth: []config.OAuthService{{Name: "gateway", Hosts: []string{"ai-gateway.example.com"}}}}
	ca, err := EnsureCA(store, cfg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := EnsureCA(store, cfg)
	if err != nil || again.Fingerprint() != ca.Fingerprint() {
		t.Fatalf("EnsureCA replaced the CA: %v", err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca.Cert)
	for host, valid := range map[string]bool{"api.github.com": true, "ai-gateway.example.com": true, "example.org": false, "notgithub.com": false} {
		leaf, err := ca.leaf(host)
		if err != nil {
			t.Fatal(err)
		}
		_, err = leaf.Leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: host})
		if (err == nil) != valid {
			t.Errorf("certificate for %s: verify = %v, want valid=%v", host, err, valid)
		}
		if ca.Covers(host) != valid {
			t.Errorf("Covers(%s) = %v", host, !valid)
		}
	}
	cfg.OAuth = append(cfg.OAuth, config.OAuthService{Name: "other", Hosts: []string{"new.example.net"}})
	if missing := ca.Uncovered(cfg); len(missing) != 1 || missing[0] != "new.example.net" {
		t.Errorf("Uncovered = %v", missing)
	}
}

// A host added to the configuration after the CA was created fails with a
// message instead of a certificate that clients would reject.
func TestUncoveredHostIsRefused(t *testing.T) {
	h := newHarness(t, config.EgressProxy{})
	h.server.cfg.OAuth = []config.OAuthService{{Name: "late", Hosts: []string{"late.example.com"}}}
	h.server.buildServices()
	_, err := h.client.Get("https://late.example.com/")
	if err == nil || !strings.Contains(err.Error(), "Bad Gateway") {
		t.Fatalf("expected the CONNECT to fail with 502, got %v", err)
	}
}

func TestRotatedCAIsPickedUp(t *testing.T) {
	h := newHarness(t, config.EgressProxy{})
	h.set(secretGitHub, "ghp_real")
	if resp, _, _ := h.do(h.client, http.MethodGet, "https://api.github.com/user", nil); resp.StatusCode != http.StatusOK {
		t.Fatal(resp.Status)
	}
	ca, err := RotateCA(h.store, h.server.cfg)
	if err != nil {
		t.Fatal(err)
	}
	h.client.CloseIdleConnections()
	if _, err := h.client.Get("https://api.github.com/user"); err == nil {
		t.Fatal("the old CA is still in use")
	}
	if resp, _, _ := h.do(h.newClient(ca, false), http.MethodGet, "https://api.github.com/user", nil); resp.StatusCode != http.StatusOK {
		t.Fatal(resp.Status)
	}
}

// controlRequest sends a request to the proxy's own endpoints.
func (h *harness) controlRequest(method, path, host, body string) (*http.Response, string) {
	h.t.Helper()
	req, err := http.NewRequest(method, h.proxy.URL+path, strings.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	req.SetBasicAuth("isodev-test", h.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, string(data)
}

func TestControlEndpoints(t *testing.T) {
	h := newHarness(t, config.EgressProxy{})
	resp, body := h.controlRequest(http.MethodGet, "/ca.crt", "host.docker.internal:9870", "")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(body, "-----BEGIN CERTIFICATE-----") || strings.Contains(body, "PRIVATE KEY") {
		t.Fatalf("ca.crt: %d %q", resp.StatusCode, body)
	}
	// A page on another site can reach a local port under its own name.
	if resp, _ := h.controlRequest(http.MethodPost, "/ssh/sign", "attacker.example", "data"); resp.StatusCode != http.StatusForbidden {
		t.Errorf("request with a foreign host: %d", resp.StatusCode)
	}
	if resp, body := h.controlRequest(http.MethodGet, "/ssh/public-key", "", ""); resp.StatusCode != http.StatusBadGateway || !strings.Contains(body, "import-key") {
		t.Errorf("public key without a key: %d %q", resp.StatusCode, body)
	}
}

// fakeJWT builds an unsigned token with the given claims.
func fakeJWT(t *testing.T, claims map[string]any, signature string) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"RS256"}`)) + "." + enc(payload) + "." + enc([]byte(signature))
}

func TestCodex(t *testing.T) {
	h := newHarness(t, config.EgressProxy{})
	account := map[string]any{"chatgpt_account_id": "acct-1", "chatgpt_plan_type": "pro"}
	token := func(name string, exp time.Time) string {
		return fakeJWT(t, map[string]any{"exp": exp.Unix(), "email": "me@example.com", "https://api.openai.com/auth": account}, "real-signature-"+name)
	}
	expired := token("old", time.Now().Add(-time.Hour))
	renewed := token("new", time.Now().Add(time.Hour))

	refreshes := 0
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["grant_type"] != "refresh_token" || body["refresh_token"] != "refresh-1" || body["client_id"] != codexClientID {
			http.Error(w, "bad refresh", http.StatusBadRequest)
			return
		}
		refreshes++
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": renewed, "id_token": renewed, "refresh_token": "refresh-2"})
	}))
	defer issuer.Close()
	oldURL := codexTokenURL
	codexTokenURL = issuer.URL
	defer func() { codexTokenURL = oldURL }()
	// The refresh request goes to the fake issuer, not through the fake upstream.
	h.server.client = issuer.Client()

	input := fmt.Sprintf(`{"OPENAI_API_KEY":"sk-leftover","auth_mode":"chatgpt","tokens":{"id_token":%q,"access_token":%q,"refresh_token":"refresh-1"},"last_refresh":"2026-01-01T00:00:00Z"}`, expired, expired)
	auth, err := ParseCodexAuth([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := auth.Marshal()
	h.set(secretCodex, string(stored))

	// The expired token is refreshed, stored and used.
	_, _, seen := h.do(h.client, http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", http.Header{"Authorization": {"Bearer placeholder"}})
	if seen == nil || seen.Header.Get("Authorization") != "Bearer "+renewed || seen.Header.Get("Chatgpt-Account-Id") != "acct-1" {
		t.Fatalf("upstream saw %+v", seen)
	}
	h.do(h.client, http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", nil)
	if refreshes != 1 {
		t.Errorf("%d refreshes, want 1", refreshes)
	}
	data, _ := h.store.Get(secretCodex)
	if after, err := ParseCodexAuth(data); err != nil || after.Tokens.RefreshToken != "refresh-2" || after.Tokens.AccessToken != renewed {
		t.Errorf("the refreshed login was not stored: %v", err)
	}

	// Containers only ever get tokens without the signature.
	checkPlaceholder := func(what, body string) {
		t.Helper()
		if strings.Contains(body, "real-signature") || strings.Contains(body, base64.RawURLEncoding.EncodeToString([]byte("real-signature-new"))) || strings.Contains(body, "refresh-2") || strings.Contains(body, "sk-leftover") {
			t.Errorf("%s leaks a credential: %s", what, body)
		}
		var tokens codexTokens
		if strings.Contains(body, `"tokens"`) {
			var file struct{ Tokens codexTokens }
			_ = json.Unmarshal([]byte(body), &file)
			tokens = file.Tokens
		} else {
			_ = json.Unmarshal([]byte(body), &tokens)
		}
		if exp := jwtExpiry(tokens.AccessToken); time.Until(exp) < 30*time.Minute {
			t.Errorf("%s: the placeholder doesn't keep the expiry: %s", what, body)
		}
	}
	resp, body := h.controlRequest(http.MethodGet, "/codex/auth.json", "", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"auth_mode"`) {
		t.Fatalf("auth.json: %d %s", resp.StatusCode, body)
	}
	checkPlaceholder("auth.json", body)

	// Codex's own refresh is answered by the proxy and never reaches OpenAI.
	resp, body, seen = h.do(h.client, http.MethodPost, "https://auth.openai.com/oauth/token", nil)
	if resp.StatusCode != http.StatusOK || seen != nil || refreshes != 1 {
		t.Fatalf("refresh from the container: %d, reached upstream: %v, refreshes: %d", resp.StatusCode, seen != nil, refreshes)
	}
	checkPlaceholder("refresh response", body)
	// Other requests to auth.openai.com are forwarded without credentials.
	_, _, seen = h.do(h.client, http.MethodGet, "https://auth.openai.com/.well-known/openid-configuration", nil)
	if seen == nil || seen.Header.Get("Authorization") != "" {
		t.Errorf("auth.openai.com request: %+v", seen)
	}
}

func TestParseCodexAuthRejectsAPIKeyLogin(t *testing.T) {
	if _, err := ParseCodexAuth([]byte(`{"OPENAI_API_KEY":"sk-x","tokens":null}`)); err == nil {
		t.Fatal("expected an error")
	}
}

// fakeIssuer is an OAuth issuer that approves every login.
func fakeIssuer(t *testing.T) (*httptest.Server, *[]url.Values) {
	t.Helper()
	var tokenRequests []url.Values
	var challenge string
	mux := http.NewServeMux()
	var server *httptest.Server
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"authorization_endpoint": server.URL + "/authorize", "token_endpoint": server.URL + "/token"})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		challenge = q.Get("code_challenge")
		if q.Get("client_id") != "client-1" || q.Get("code_challenge_method") != "S256" || q.Get("scope") != "openid offline_access" || q.Get("audience") != "api://gateway" {
			http.Error(w, "bad authorization request", http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=code-1&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		tokenRequests = append(tokenRequests, r.PostForm)
		switch r.PostForm.Get("grant_type") {
		case "authorization_code":
			verifier := sha256Base64(r.PostForm.Get("code_verifier"))
			if r.PostForm.Get("code") != "code-1" || verifier != challenge {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "access-1", "refresh_token": "refresh-1", "expires_in": 3600})
		case "refresh_token":
			if r.PostForm.Get("refresh_token") != "refresh-1" {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": "token revoked"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "access-2", "expires_in": "3600"})
		}
	})
	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server, &tokenRequests
}

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port
}

func TestOAuthLoginRefreshAndInject(t *testing.T) {
	issuer, tokenRequests := fakeIssuer(t)
	svc := config.OAuthService{
		Name:  "gateway",
		Hosts: []string{"ai-gateway.example.com"},
		Login: config.OAuthLogin{Issuer: issuer.URL, ClientID: "client-1", Audience: "api://gateway", Scope: "openid offline_access",
			RedirectURL: "http://localhost:" + freePort(t) + "/callback"},
		ModifyHeaders: config.ModifyHeaders{Set: []config.HeaderValue{{Name: "X-Gateway-Auth", Value: "Token {token}"}}, Remove: []string{"X-Api-Key"}},
	}
	h := newHarness(t, config.EgressProxy{OAuth: []config.OAuthService{svc}})

	// Not logged in: the request fails with what to do, and isn't forwarded.
	resp, body, seen := h.do(h.client, http.MethodGet, "https://ai-gateway.example.com/v1/chat", nil)
	if resp.StatusCode != http.StatusBadGateway || seen != nil || !strings.Contains(body, "oauth login gateway") {
		t.Fatalf("not logged in: %d %q", resp.StatusCode, body)
	}

	// The "browser" follows the issuer's redirect to the local listener.
	tok, err := Login(context.Background(), h.store, "gateway", svc, LoginOptions{Timeout: 10 * time.Second, OpenBrowser: func(u string) error {
		go func() {
			if resp, err := http.Get(u); err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken != "access-1" || tok.RefreshToken != "refresh-1" || tok.Expiry.IsZero() {
		t.Fatalf("token = %+v", tok)
	}
	// The listener is gone once the login completes.
	redirect, _ := url.Parse(svc.Login.RedirectURL)
	if conn, err := net.DialTimeout("tcp", "127.0.0.1:"+redirect.Port(), time.Second); err == nil {
		conn.Close()
		t.Error("the redirect listener is still open")
	}

	_, _, seen = h.do(h.client, http.MethodGet, "https://ai-gateway.example.com/v1/chat", http.Header{"X-Api-Key": {"placeholder"}})
	if seen == nil || seen.Header.Get("X-Gateway-Auth") != "Token access-1" || seen.Header.Get("X-Api-Key") != "" {
		t.Fatalf("upstream saw %+v", seen)
	}

	// An expired access token is refreshed; the refresh token is kept when
	// the issuer doesn't send a new one.
	tok.Expiry = time.Now().Add(-time.Minute)
	data, _ := json.Marshal(tok)
	h.set(oauthSecret("gateway"), string(data))
	_, _, seen = h.do(h.client, http.MethodGet, "https://ai-gateway.example.com/v1/chat", nil)
	if seen == nil || seen.Header.Get("X-Gateway-Auth") != "Token access-2" {
		t.Fatalf("after refresh upstream saw %+v", seen)
	}
	stored, err := LoadToken(h.store, "gateway")
	if err != nil || stored.AccessToken != "access-2" || stored.RefreshToken != "refresh-1" || stored.Expired() {
		t.Errorf("stored token = %+v, %v", stored, err)
	}
	if last := (*tokenRequests)[len(*tokenRequests)-1]; last.Get("client_id") != "client-1" || last.Get("audience") != "api://gateway" {
		t.Errorf("refresh request = %v", last)
	}

	// A refused refresh tells the user to log in again.
	stored.RefreshToken, stored.Expiry = "revoked", time.Now().Add(-time.Minute)
	data, _ = json.Marshal(stored)
	h.set(oauthSecret("gateway"), string(data))
	resp, body, seen = h.do(h.client, http.MethodGet, "https://ai-gateway.example.com/v1/chat", nil)
	if resp.StatusCode != http.StatusBadGateway || seen != nil || !strings.Contains(body, "token revoked") || !strings.Contains(body, "oauth login gateway") {
		t.Fatalf("revoked: %d %q", resp.StatusCode, body)
	}
}

func TestLoginRejectsForeignState(t *testing.T) {
	issuer, _ := fakeIssuer(t)
	port := freePort(t)
	svc := config.OAuthService{Login: config.OAuthLogin{Issuer: issuer.URL, ClientID: "client-1", RedirectURL: "http://127.0.0.1:" + port + "/callback"}}
	store := secrets.Files{Dir: t.TempDir()}
	_, err := Login(context.Background(), store, "gateway", svc, LoginOptions{Timeout: 2 * time.Second, OpenBrowser: func(string) error {
		go func() {
			if resp, err := http.Get("http://127.0.0.1:" + port + "/callback?code=stolen&state=guess"); err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}})
	if err == nil {
		t.Fatal("a callback with the wrong state completed the login")
	}
	if _, err := LoadToken(store, "gateway"); err == nil {
		t.Fatal("a token was stored")
	}
}

func TestCheckGitHub(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") + " " + r.URL.Path {
		case "Bearer user-token /user":
			w.Header().Set("X-OAuth-Scopes", "repo")
			fmt.Fprint(w, `{"login":"octocat"}`)
		case "Bearer app-token /user":
			http.Error(w, `{"message":"Resource not accessible by integration"}`, http.StatusForbidden)
		case "Bearer app-token /rate_limit":
			fmt.Fprint(w, `{}`)
		default:
			http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
		}
	}))
	defer api.Close()
	old := githubAPI
	githubAPI = api.URL
	defer func() { githubAPI = old }()
	for token, want := range map[string]Status{
		"user-token": {Valid: true, Detail: "logged in as octocat with scopes repo"},
		"app-token":  {Valid: true, Detail: "accepted by GitHub; the token doesn't belong to a user"},
		"bad":        {Valid: false, Detail: "401 Unauthorized: Bad credentials"},
	} {
		got, err := CheckGitHub(context.Background(), token)
		if err != nil || got != want {
			t.Errorf("CheckGitHub(%s) = %+v, %v; want %+v", token, got, err, want)
		}
	}
}

func TestCodexLogin(t *testing.T) {
	access := fakeJWT(t, map[string]any{"exp": time.Now().Add(time.Hour).Unix()}, "sig")
	id := fakeJWT(t, map[string]any{"email": "me@example.com", "https://api.openai.com/auth": map[string]any{"chatgpt_account_id": "acct-1", "chatgpt_plan_type": "pro"}}, "sig")
	var challenge string
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/authorize":
			q := r.URL.Query()
			challenge = q.Get("code_challenge")
			if q.Get("client_id") != codexClientID || q.Get("scope") != codexScope || q.Get("codex_cli_simplified_flow") != "true" || q.Get("response_type") != "code" {
				http.Error(w, "bad authorization request", http.StatusBadRequest)
				return
			}
			http.Redirect(w, r, q.Get("redirect_uri")+"?code=code-1&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
		case "/oauth/token":
			_ = r.ParseForm()
			if r.PostForm.Get("code") != "code-1" || sha256Base64(r.PostForm.Get("code_verifier")) != challenge || r.PostForm.Get("redirect_uri") != codexRedirectURL {
				http.Error(w, "bad token request", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": access, "id_token": id, "refresh_token": "refresh-1"})
		}
	}))
	defer issuer.Close()
	oldToken, oldAuthorize, oldRedirect := codexTokenURL, codexAuthorizeURL, codexRedirectURL
	codexTokenURL, codexAuthorizeURL, codexRedirectURL = issuer.URL+"/oauth/token", issuer.URL+"/oauth/authorize", "http://localhost:"+freePort(t)+"/auth/callback"
	defer func() { codexTokenURL, codexAuthorizeURL, codexRedirectURL = oldToken, oldAuthorize, oldRedirect }()

	store := secrets.Files{Dir: t.TempDir()}
	_, err := CodexLogin(context.Background(), store, LoginOptions{Timeout: 10 * time.Second, OpenBrowser: func(u string) error {
		go func() {
			if resp, err := http.Get(u); err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	// What was stored is a login that the proxy, and Codex, can read back.
	data, _ := store.Get(secretCodex)
	auth, err := ParseCodexAuth(data)
	if err != nil {
		t.Fatal(err)
	}
	email, plan := auth.Describe()
	if auth.Tokens.RefreshToken != "refresh-1" || auth.Tokens.AccountID != "acct-1" || email != "me@example.com" || plan != "pro" || !strings.Contains(string(data), `"last_refresh"`) {
		t.Fatalf("stored login: %s", data)
	}
}

// Only containers with a token of their own get anything from the proxy:
// no interception, no tunnel and none of its own endpoints.
func TestRequiresContainerToken(t *testing.T) {
	h := newHarness(t, config.EgressProxy{})
	h.set(secretGitHub, "ghp_real")
	other, err := ContainerToken(h.store, "isodev-other")
	if err != nil || other == h.token {
		t.Fatalf("tokens are not per container: %v", err)
	}
	for name, user := range map[string]*url.Userinfo{
		"no token":                  nil,
		"wrong token":               url.UserPassword("isodev-test", "guess"),
		"another container's token": url.UserPassword("isodev-test", other),
		"no name":                   url.UserPassword("", h.token),
	} {
		proxyURL, _ := url.Parse(h.proxy.URL)
		proxyURL.User = user
		transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
		for _, target := range []string{"https://api.github.com/user", "https://example.org/"} {
			_, err := (&http.Client{Transport: transport}).Get(target)
			if err == nil || !strings.Contains(err.Error(), "Proxy Authentication Required") {
				t.Errorf("%s, %s: %v", name, target, err)
			}
		}
		transport.CloseIdleConnections()

		req, _ := http.NewRequest(http.MethodPost, h.proxy.URL+"/ssh/sign", strings.NewReader("data"))
		if user != nil {
			password, _ := user.Password()
			req.SetBasicAuth(user.Username(), password)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: the signing endpoint answered %d", name, resp.StatusCode)
		}
	}
	h.mu.Lock()
	reached := len(h.seen)
	h.mu.Unlock()
	if reached != 0 {
		t.Errorf("%d unauthenticated requests reached the upstream", reached)
	}

	// Rotating the key revokes the token.
	if err := RotateAuthKey(h.store); err != nil {
		t.Fatal(err)
	}
	h.client.CloseIdleConnections()
	if _, err := h.client.Get("https://api.github.com/user"); err == nil || !strings.Contains(err.Error(), "Proxy Authentication Required") {
		t.Errorf("a revoked token still works: %v", err)
	}
}

func TestCredentialHelpers(t *testing.T) {
	requireCommands(t, "sh")
	counter := filepath.Join(t.TempDir(), "runs")
	run := []string{"sh", "-c", `echo run >> "$COUNTER"; printf 'token-%s' "$SUFFIX"`}
	h := newHarness(t, config.EgressProxy{CredentialHelpers: []config.CredentialHelper{
		{Name: "asked", Command: run, Environment: map[string]string{"COUNTER": counter, "SUFFIX": "a"}, Approval: config.ApprovalPrompt},
		{Name: "open", Command: run, Environment: map[string]string{"COUNTER": counter, "SUFFIX": "b"}, Approval: config.ApprovalAlways, Cache: "1h"},
		{Name: "failing", Command: []string{"sh", "-c", "echo secret-detail >&2; exit 3"}, Approval: config.ApprovalAlways},
	}})
	var prompts []PromptRequest
	answer := Deny
	h.server.Prompt = func(req PromptRequest) (Decision, error) {
		prompts = append(prompts, req)
		return answer, nil
	}
	h.server.Workspace = func(name string) string { return "/src/" + name }
	runs := func() int {
		data, _ := os.ReadFile(counter)
		return strings.Count(string(data), "run")
	}
	request := func(name string) (int, string) {
		t.Helper()
		resp, body := h.controlRequest(http.MethodPost, "/credential-helpers/"+name, "", "")
		return resp.StatusCode, body
	}

	// Denied: nothing runs, and the next request is refused without a dialog.
	if code, body := request("asked"); code != http.StatusForbidden || !strings.Contains(body, "denied") || runs() != 0 {
		t.Fatalf("denied request: %d %q, %d runs", code, body, runs())
	}
	if prompts[0] != (PromptRequest{Helper: "asked", Container: "isodev-test", Workspace: "/src/isodev-test", Timeout: promptTimeout}) {
		t.Errorf("prompt = %+v", prompts[0])
	}
	if code, _ := request("asked"); code != http.StatusForbidden || len(prompts) != 1 {
		t.Fatalf("request during the cooldown: %d, %d prompts", code, len(prompts))
	}
	h.server.approvals.denied = nil

	// Allow Once asks again the next time.
	answer = AllowOnce
	for i := 2; i <= 3; i++ {
		if code, body := request("asked"); code != http.StatusOK || body != "token-a" || len(prompts) != i {
			t.Fatalf("allowed once: %d %q, %d prompts", code, body, len(prompts))
		}
	}
	// Always Allow doesn't, for this container only.
	answer = AlwaysAllow
	request("asked")
	answer = Deny
	if code, body := request("asked"); code != http.StatusOK || body != "token-a" || len(prompts) != 4 {
		t.Fatalf("always allowed: %d %q, %d prompts", code, body, len(prompts))
	}
	other, _ := ContainerToken(h.store, "isodev-other")
	req, _ := http.NewRequest(http.MethodPost, h.proxy.URL+"/credential-helpers/asked", nil)
	req.SetBasicAuth("isodev-other", other)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || len(prompts) != 5 || prompts[4].Container != "isodev-other" {
		t.Fatalf("another container: %d, prompts %+v", resp.StatusCode, prompts)
	}

	// approval: always never asks, and the cache saves runs.
	before := runs()
	for i := 0; i < 3; i++ {
		if code, body := request("open"); code != http.StatusOK || body != "token-b" {
			t.Fatalf("open helper: %d %q", code, body)
		}
	}
	if runs() != before+1 || len(prompts) != 5 {
		t.Errorf("cached helper ran %d times with %d prompts", runs()-before, len(prompts))
	}

	// A failing command's output stays on the host.
	if code, body := request("failing"); code != http.StatusBadGateway || strings.Contains(body, "secret-detail") {
		t.Errorf("failing helper: %d %q", code, body)
	}
	if code, _ := request("missing"); code != http.StatusNotFound {
		t.Errorf("unknown helper: %d", code)
	}
	// Without a token there is no dialog at all.
	resp, err = http.Post(h.proxy.URL+"/credential-helpers/asked", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || len(prompts) != 5 {
		t.Errorf("unauthenticated request: %d, %d prompts", resp.StatusCode, len(prompts))
	}
}

// Requests that arrive while a dialog is open share its answer.
func TestCredentialHelperPromptsOnce(t *testing.T) {
	requireCommands(t, "sh")
	h := newHarness(t, config.EgressProxy{CredentialHelpers: []config.CredentialHelper{
		{Name: "asked", Command: []string{"sh", "-c", "printf token"}, Approval: config.ApprovalPrompt},
	}})
	release := make(chan struct{})
	var mu sync.Mutex
	prompts := 0
	h.server.Prompt = func(PromptRequest) (Decision, error) {
		mu.Lock()
		prompts++
		mu.Unlock()
		<-release
		return AllowOnce, nil
	}
	var wg sync.WaitGroup
	codes := make([]int, 5)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, _ := h.controlRequest(http.MethodPost, "/credential-helpers/asked", "", "")
			codes[i] = resp.StatusCode
		}()
	}
	time.Sleep(300 * time.Millisecond)
	close(release)
	wg.Wait()
	for _, code := range codes {
		if code != http.StatusOK {
			t.Errorf("status %d", code)
		}
	}
	if prompts != 1 {
		t.Errorf("%d dialogs for concurrent requests, want 1", prompts)
	}
}

// Connections that were open when the key was rotated stop working: the next
// request on an intercepted connection is refused, and tunnels are closed.
func TestRotationClosesOpenConnections(t *testing.T) {
	old := revokeInterval
	revokeInterval = 20 * time.Millisecond
	defer func() { revokeInterval = old }()
	h := newHarness(t, config.EgressProxy{})
	h.set(secretGitHub, "ghp_real")

	// An intercepted connection, kept alive by the client.
	if resp, _, seen := h.do(h.client, http.MethodGet, "https://api.github.com/user", nil); resp.StatusCode != http.StatusOK || seen == nil {
		t.Fatal(resp.Status)
	}
	// A tunnel.
	tunnel, err := net.Dial("tcp", h.proxy.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer tunnel.Close()
	auth := base64.StdEncoding.EncodeToString([]byte("isodev-test:" + h.token))
	fmt.Fprintf(tunnel, "CONNECT example.org:443 HTTP/1.1\r\nHost: example.org:443\r\nProxy-Authorization: Basic %s\r\n\r\n", auth)
	reply := make([]byte, len("HTTP/1.1 200"))
	if _, err := io.ReadFull(tunnel, reply); err != nil || string(reply) != "HTTP/1.1 200" {
		t.Fatalf("CONNECT: %q, %v", reply, err)
	}

	if err := RotateAuthKey(h.store); err != nil {
		t.Fatal(err)
	}
	// The same client connection is reused, or was closed; either way no
	// request gets a credential any more.
	h.mu.Lock()
	h.seen = nil
	h.mu.Unlock()
	resp, err := h.client.Get("https://api.github.com/user")
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode != http.StatusProxyAuthRequired {
			t.Errorf("request on an old connection: %s", resp.Status)
		}
	}
	h.mu.Lock()
	reached := len(h.seen)
	h.mu.Unlock()
	if reached != 0 {
		t.Error("a request with a revoked token reached the upstream")
	}
	_ = tunnel.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.Copy(io.Discard, tunnel); err != nil {
		t.Errorf("the tunnel was not closed after the rotation: %v", err)
	}
}

// Containers created at the same moment, before there is a key, all get
// tokens of the one key that ends up stored.
func TestConcurrentFirstTokensShareOneKey(t *testing.T) {
	testutil.Home(t)
	store := secrets.Files{Dir: filepath.Join(t.TempDir(), "secrets")}
	tokens := make([]string, 16)
	var wg sync.WaitGroup
	for i := range tokens {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok, err := ContainerToken(store, fmt.Sprintf("isodev-%d", i))
			if err != nil {
				t.Error(err)
			}
			tokens[i] = tok
		}()
	}
	wg.Wait()
	key, err := store.Get(secretAuthKey)
	if err != nil {
		t.Fatal(err)
	}
	for i, tok := range tokens {
		if tok != token(key, fmt.Sprintf("isodev-%d", i)) {
			t.Fatalf("token %d was derived from a key that was overwritten", i)
		}
	}
}

// A logout, or a new login, while the proxy is refreshing the token is not
// undone by the refresh.
func TestRefreshDoesNotUndoLogoutOrLogin(t *testing.T) {
	var h *harness
	duringRefresh := func() {}
	var issuer *httptest.Server
	issuer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			_ = json.NewEncoder(w).Encode(map[string]string{"authorization_endpoint": issuer.URL + "/authorize", "token_endpoint": issuer.URL + "/token"})
			return
		}
		duringRefresh()
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "refreshed", "expires_in": 3600})
	}))
	defer issuer.Close()
	svc := config.OAuthService{Name: "gateway", Hosts: []string{"gateway.example.com"}, Login: config.OAuthLogin{Issuer: issuer.URL, ClientID: "c", RedirectURL: "http://localhost:1/cb"},
		ModifyHeaders: config.ModifyHeaders{Set: []config.HeaderValue{{Name: "Authorization", Value: "Bearer {token}"}}}}
	h = newHarness(t, config.EgressProxy{OAuth: []config.OAuthService{svc}})
	expired := func() string {
		data, _ := json.Marshal(Token{AccessToken: "old", RefreshToken: "r", Expiry: time.Now().Add(-time.Minute)})
		return string(data)
	}

	h.set(oauthSecret("gateway"), expired())
	duringRefresh = func() { _ = h.store.Delete(oauthSecret("gateway")) }
	resp, _, seen := h.do(h.client, http.MethodGet, "https://gateway.example.com/", nil)
	if resp.StatusCode != http.StatusBadGateway || seen != nil {
		t.Errorf("request after a logout during the refresh: %d, forwarded: %v", resp.StatusCode, seen != nil)
	}
	if _, err := h.store.Get(oauthSecret("gateway")); !errors.Is(err, secrets.ErrNotFound) {
		t.Errorf("the refresh stored a token after the logout: %v", err)
	}

	h.set(oauthSecret("gateway"), expired())
	duringRefresh = func() {
		data, _ := json.Marshal(Token{AccessToken: "new-login", Expiry: time.Now().Add(time.Hour)})
		_ = h.store.Set(oauthSecret("gateway"), data)
	}
	_, _, seen = h.do(h.client, http.MethodGet, "https://gateway.example.com/", nil)
	if seen == nil || seen.Header.Get("Authorization") != "Bearer new-login" {
		t.Errorf("request after a login during the refresh: %+v", seen)
	}
	if tok, err := LoadToken(h.store, "gateway"); err != nil || tok.AccessToken != "new-login" {
		t.Errorf("the refresh overwrote the new login: %+v, %v", tok, err)
	}
}

// An OAuth service can use replace too: the token goes into the header the
// client sent, and a request without one causes no login error.
func TestOAuthReplace(t *testing.T) {
	svc := config.OAuthService{Name: "gateway", Hosts: []string{"gateway.example.com"}, Login: config.OAuthLogin{Issuer: "https://login.example.com", ClientID: "c", RedirectURL: "http://localhost:1/cb"},
		ModifyHeaders: config.ModifyHeaders{Replace: []config.HeaderValue{{Name: "Authorization", Value: "Bearer {token}"}, {Name: "X-Api-Key", Value: "{token}"}}}}
	h := newHarness(t, config.EgressProxy{OAuth: []config.OAuthService{svc}})
	// Not logged in, and no credential header: forwarded untouched.
	if resp, _, seen := h.do(h.client, http.MethodGet, "https://gateway.example.com/health", nil); resp.StatusCode != http.StatusOK || seen == nil || seen.Header.Get("Authorization") != "" {
		t.Fatalf("request without a credential: %d %+v", resp.StatusCode, seen)
	}
	if resp, body, seen := h.do(h.client, http.MethodGet, "https://gateway.example.com/v1", http.Header{"X-Api-Key": {"placeholder"}}); resp.StatusCode != http.StatusBadGateway || seen != nil || !strings.Contains(body, "oauth login gateway") {
		t.Fatalf("request with a credential while logged out: %d %q", resp.StatusCode, body)
	}
	data, _ := json.Marshal(Token{AccessToken: "access", Expiry: time.Now().Add(time.Hour)})
	h.set(oauthSecret("gateway"), string(data))
	_, _, seen := h.do(h.client, http.MethodGet, "https://gateway.example.com/v1", http.Header{"X-Api-Key": {"placeholder"}})
	if seen == nil || seen.Header.Get("X-Api-Key") != "access" || seen.Header.Get("Authorization") != "" {
		t.Fatalf("upstream saw %+v", seen)
	}
}
