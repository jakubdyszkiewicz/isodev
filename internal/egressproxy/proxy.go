package egressproxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jakubdyszkiewicz/isodev/internal/config"
	"github.com/jakubdyszkiewicz/isodev/internal/secrets"
)

// Server is the egress proxy.
//
// Containers use it as their HTTPS proxy, so every HTTPS connection arrives
// as a CONNECT request. Connections to a host with a stored credential are
// intercepted: the proxy terminates TLS with a certificate from its CA, adds
// the credential to each request and forwards it over a new, verified TLS
// connection. All other connections are tunnelled without being read.
//
// Plain requests to the proxy's own address serve the CA certificate and the
// SSH signing endpoints.
//
// Every request must carry the token of a container; see auth.go.
type Server struct {
	// Logf, if set, receives the proxy's log lines. Credentials, headers and
	// query strings are never logged.
	Logf func(format string, args ...any)
	// Prompt asks the user to approve a credential helper request. New sets
	// it to PromptUser.
	Prompt func(PromptRequest) (Decision, error)
	// Workspace, if set, returns the workspace directory of a container, for
	// the approval prompt.
	Workspace func(container string) string

	cfg       config.EgressProxy
	vault     *vault
	services  map[string]*service
	refreshes keyedMutex

	// dial opens the connections to upstream servers and tunnel targets.
	dial      func(ctx context.Context, network, addr string) (net.Conn, error)
	transport *http.Transport
	// client makes the proxy's own requests, such as Codex token refreshes.
	client  *http.Client
	reverse *httputil.ReverseProxy

	intercepted *connListener
	inner       *http.Server

	// live holds the open connections of containers, for revoke.
	liveMu sync.Mutex
	live   map[io.Closer]identity

	approvals   approvals
	helperMu    sync.Mutex
	helperCache map[string]cachedOutput

	caMu     sync.Mutex
	caRaw    []byte
	caParsed *CA
}

// New returns a proxy for cfg that reads its credentials from store.
func New(cfg config.EgressProxy, store secrets.Store) *Server {
	s := &Server{cfg: cfg, vault: newVault(store), Prompt: PromptUser}
	s.dial = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: publicOnly}).DialContext
	s.transport = &http.Transport{
		// The proxy connects directly, whatever proxy variables it inherits.
		Proxy:               nil,
		DialContext:         func(ctx context.Context, network, addr string) (net.Conn, error) { return s.dial(ctx, network, addr) },
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        100,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 15 * time.Second,
	}
	s.client = &http.Client{Transport: s.transport, Timeout: 30 * time.Second}
	s.reverse = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			// The destination is the CONNECT target, never the Host header,
			// so a request can't carry a credential to another host.
			host := pr.In.Context().Value(targetKey{}).(target).host
			pr.Out.URL.Scheme = "https"
			pr.Out.URL.Host = host
			pr.Out.Host = host
		},
		Transport:     s.transport,
		FlushInterval: -1, // Stream responses, such as server-sent events.
		ErrorLog:      nil,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			s.logf("%s %s%s: %v", r.Method, r.Host, r.URL.Path, err)
			http.Error(w, "isodev egress proxy: the upstream request failed", http.StatusBadGateway)
		},
	}
	s.buildServices()
	s.intercepted = newConnListener()
	s.inner = &http.Server{
		Handler:           http.HandlerFunc(s.serveIntercepted),
		ReadHeaderTimeout: 30 * time.Second,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, targetKey{}, c.(*interceptedConn).target)
		},
	}
	go func() { _ = s.inner.Serve(s.intercepted) }()
	go s.revoke(revokeInterval)
	return s
}

// Close stops serving intercepted connections.
func (s *Server) Close() error {
	s.transport.CloseIdleConnections()
	return s.inner.Close()
}

// ListenAndServe serves on the configured address until ctx is cancelled.
func (s *Server) ListenAndServe(ctx context.Context) error {
	l, err := net.Listen("tcp", s.cfg.Listen)
	if err != nil {
		return err
	}
	outer := &http.Server{Handler: s, ReadHeaderTimeout: 30 * time.Second}
	go func() {
		<-ctx.Done()
		_ = outer.Close()
		_ = s.Close()
	}()
	if err := outer.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// revokeInterval is how often open connections are checked against the
// current tokens. Tests shorten it.
var revokeInterval = 2 * time.Second

// publicOnly refuses connections to the host itself. Containers must not
// reach services that listen on the host's loopback interface through the
// proxy; on Linux they can't reach them at all otherwise.
func publicOnly(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return fmt.Errorf("connections to %s are not allowed through the egress proxy", host)
	}
	return nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodConnect:
		client, ok := s.authenticate(r, "Proxy-Authorization")
		if !ok {
			w.Header().Set("Proxy-Authenticate", authRealm)
			http.Error(w, "isodev egress proxy: a container token is required; recreate the container with `isodev up --recreate`", http.StatusProxyAuthRequired)
			return
		}
		s.serveConnect(w, r, client)
	case r.URL.IsAbs():
		http.Error(w, "isodev egress proxy: only HTTPS is proxied; unset HTTP_PROXY", http.StatusBadRequest)
	default:
		s.serveControl(w, r)
	}
}

// ca returns the stored CA, reloading it after it was rotated.
func (s *Server) ca() (*CA, error) {
	data, found, err := s.vault.get(secretCA)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, credentialError{"there is no CA; create one with: isodev egress-proxy ca rotate"}
	}
	s.caMu.Lock()
	defer s.caMu.Unlock()
	if s.caParsed == nil || !bytes.Equal(data, s.caRaw) {
		ca, err := parseCA(data)
		if err != nil {
			return nil, err
		}
		s.caRaw, s.caParsed = data, ca
	}
	return s.caParsed, nil
}

func (s *Server) serveConnect(w http.ResponseWriter, r *http.Request, client identity) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil {
		http.Error(w, "isodev egress proxy: invalid CONNECT target", http.StatusBadRequest)
		return
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if svc := s.services[host]; svc != nil && port == "443" {
		stored := false
		for _, secret := range svc.secrets {
			_, found, err := s.vault.get(secret)
			if err != nil {
				s.fail(w, svc.name, err)
				return
			}
			stored = stored || found
		}
		if stored || svc.explicit {
			s.intercept(w, target{host: host, service: svc, client: client})
			return
		}
	}
	s.tunnel(w, r, net.JoinHostPort(host, port), client)
}

type targetKey struct{}

// target is where an intercepted connection was going.
type target struct {
	host    string
	service *service
	// client is the container that opened the connection.
	client identity
}

// interceptedConn is the TLS connection to a container, with its target.
type interceptedConn struct {
	*tls.Conn
	target target
	// closed runs once when the connection closes.
	closed func()
}

func (c *interceptedConn) Close() error {
	c.closed()
	return c.Conn.Close()
}

// intercept terminates the container's TLS connection and hands it to the
// inner server, which adds credentials to its requests.
func (s *Server) intercept(w http.ResponseWriter, t target) {
	ca, err := s.ca()
	if err == nil && !ca.Covers(t.host) {
		err = credentialError{"the CA doesn't cover " + t.host + ", which was added after the CA was created; replace the CA with `isodev egress-proxy ca rotate` and trust the new certificate in your containers"}
	}
	if err != nil {
		s.fail(w, t.service.name, err)
		return
	}
	cert, err := ca.leaf(t.host)
	if err != nil {
		s.fail(w, t.service.name, err)
		return
	}
	conn, err := hijack(w)
	if err != nil {
		s.logf("%s: %v", t.host, err)
		return
	}
	tlsConn := tls.Server(conn, &tls.Config{
		Certificates: []tls.Certificate{*cert},
		MinVersion:   tls.VersionTLS12,
		// HTTP/1.1 only, which also carries WebSocket upgrades.
		NextProtos: []string{"http/1.1"},
	})
	untrack := s.track(conn, t.client)
	if !s.intercepted.deliver(&interceptedConn{Conn: tlsConn, target: t, closed: sync.OnceFunc(untrack)}) {
		untrack()
		_ = conn.Close()
	}
}

// tunnel connects the client to addr and copies bytes both ways.
func (s *Server) tunnel(w http.ResponseWriter, r *http.Request, addr string, id identity) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	upstream, err := s.dial(ctx, "tcp", addr)
	cancel()
	if err != nil {
		http.Error(w, "isodev egress proxy: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer upstream.Close()
	client, err := hijack(w)
	if err != nil {
		s.logf("%s: %v", addr, err)
		return
	}
	defer client.Close()
	defer s.track(client, id)()
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(upstream, client)
		closeWrite(upstream)
		close(done)
	}()
	_, _ = io.Copy(client, upstream)
	closeWrite(client)
	<-done
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = c.Close()
}

// hijack takes over the connection of a CONNECT request and confirms the
// tunnel to the client.
func hijack(w http.ResponseWriter) (net.Conn, error) {
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, "isodev egress proxy: this connection can't be tunnelled", http.StatusInternalServerError)
		return nil, err
	}
	if _, err := conn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		_ = conn.Close()
		return nil, err
	}
	// The client may have sent bytes right after the CONNECT request.
	if rw.Reader.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: rw.Reader}, nil
	}
	return conn, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func (c *bufferedConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return c.Close()
}

// connListener feeds hijacked connections to the inner HTTP server.
type connListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func newConnListener() *connListener {
	return &connListener{conns: make(chan net.Conn), done: make(chan struct{})}
}

func (l *connListener) deliver(c net.Conn) bool {
	select {
	case l.conns <- c:
		return true
	case <-l.done:
		return false
	}
}

func (l *connListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *connListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *connListener) Addr() net.Addr { return &net.TCPAddr{} }

// statusWriter records the response status for the log.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// serveIntercepted handles a request from an intercepted connection.
func (s *Server) serveIntercepted(w http.ResponseWriter, r *http.Request) {
	t := r.Context().Value(targetKey{}).(target)
	sw := &statusWriter{ResponseWriter: w}
	defer func() {
		s.logf("%s: %s %s%s %d from %s", t.service.name, r.Method, t.host, r.URL.Path, sw.status, t.client.name)
	}()
	// The token was checked when the connection opened; it may have been
	// revoked since.
	if !s.valid(t.client) {
		sw.Header().Set("Connection", "close")
		http.Error(sw, "isodev egress proxy: this container's token was revoked; recreate the container with `isodev up --recreate`", http.StatusProxyAuthRequired)
		return
	}
	if t.service.answer != nil && t.service.answer(sw, r, t.host) {
		return
	}
	if err := t.service.apply(r.Context(), r, t.host); err != nil {
		s.fail(sw, t.service.name, err)
		return
	}
	s.reverse.ServeHTTP(sw, r)
}

// controlHost reports whether a request to the proxy's own endpoints names
// the proxy as its host. A web page that the user visits can make a browser
// send requests to a local port under its own host name (DNS rebinding);
// those are refused.
func (s *Server) controlHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	listen, _, _ := net.SplitHostPort(s.cfg.Listen)
	switch strings.Trim(host, "[]") {
	case config.EgressProxyHost, "localhost", "127.0.0.1", "::1", listen:
		return true
	}
	return false
}

// serveControl serves the proxy's own endpoints.
func (s *Server) serveControl(w http.ResponseWriter, r *http.Request) {
	if !s.controlHost(r.Host) {
		http.Error(w, "isodev egress proxy: unknown host", http.StatusForbidden)
		return
	}
	client, ok := s.authenticate(r, "Authorization")
	if !ok {
		w.Header().Set("WWW-Authenticate", authRealm)
		http.Error(w, "isodev egress proxy: a container token is required", http.StatusUnauthorized)
		return
	}
	route := r.Method + " " + r.URL.Path
	if name, ok := strings.CutPrefix(route, "POST /credential-helpers/"); ok {
		s.serveHelper(w, r, client.name, name)
		return
	}
	switch route {
	case "GET /":
		fmt.Fprintln(w, "isodev egress proxy")
	case "GET /ca.crt":
		ca, err := s.ca()
		if err != nil {
			s.fail(w, "ca", err)
			return
		}
		w.Header().Set("Content-Type", "application/x-pem-file")
		_, _ = w.Write(ca.CertPEM)
	case "GET /ssh/public-key":
		signer, err := s.signer()
		if err != nil {
			s.fail(w, "ssh", err)
			return
		}
		fmt.Fprintln(w, AuthorizedKey(signer.PublicKey()))
	case "POST /ssh/sign":
		signer, err := s.signer()
		if err != nil {
			s.fail(w, "ssh", err)
			return
		}
		message, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSignSize))
		if err != nil {
			http.Error(w, "isodev egress proxy: ssh: the data to sign is too large or incomplete", http.StatusBadRequest)
			return
		}
		signature, err := signGit(signer, message)
		if err != nil {
			s.fail(w, "ssh", err)
			return
		}
		s.logf("ssh: signed %d bytes in the git namespace for %s", len(message), client.name)
		_, _ = w.Write(signature)
	case "GET /codex/auth.json":
		auth, err := s.codexAuth(r.Context())
		if err != nil {
			s.fail(w, "codex", err)
			return
		}
		placeholder, err := auth.Placeholder()
		if err != nil {
			s.fail(w, "codex", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(append(placeholder, '\n'))
	default:
		http.NotFound(w, r)
	}
}
