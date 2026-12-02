package egressproxy

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"io"
	"net/http"
	"time"

	"github.com/jakubdyszkiewicz/isodev/internal/secrets"
)

// Containers authenticate to the proxy with a token of their own. A token is
// the HMAC of the container's name under a key that only the host has, so the
// proxy checks tokens without keeping a list, knows which container sent a
// request, and no container can derive another's token. Replacing the key
// revokes every token.

const (
	secretAuthKey = "auth-key"
	authRealm     = `Basic realm="isodev egress proxy"`
)

func newAuthKey() ([]byte, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	return []byte(hex.EncodeToString(raw)), nil
}

// RotateAuthKey replaces the key, which invalidates the tokens of all
// existing containers. A running proxy also closes their open connections.
func RotateAuthKey(store secrets.Store) error {
	key, err := newAuthKey()
	if err != nil {
		return err
	}
	return store.Set(secretAuthKey, key)
}

func token(key []byte, container string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("isodev-egress-proxy-v1:" + container))
	return hex.EncodeToString(mac.Sum(nil))
}

// ContainerToken returns the token of the container called name, creating
// the key first if there is none.
func ContainerToken(store secrets.Store, name string) (string, error) {
	// Two containers created at the same moment must not each make a key:
	// the second would invalidate the first one's token.
	key, err := secrets.Update(store, secretAuthKey, func(_ []byte, found bool) ([]byte, bool, error) {
		if found {
			return nil, false, nil
		}
		key, err := newAuthKey()
		return key, true, err
	})
	if err != nil {
		return "", err
	}
	return token(key, name), nil
}

// identity is an authenticated container. The token is kept so that a
// connection can be checked again after the key was rotated.
type identity struct{ name, token string }

// authenticate returns the container whose token the request carries in the
// given header.
func (s *Server) authenticate(r *http.Request, header string) (identity, bool) {
	// BasicAuth reads Authorization; give it the header in question.
	probe := http.Request{Header: http.Header{"Authorization": {r.Header.Get(header)}}}
	name, given, ok := probe.BasicAuth()
	id := identity{name, given}
	return id, ok && s.valid(id)
}

// valid reports whether the identity's token is the container's current one.
func (s *Server) valid(id identity) bool {
	if id.name == "" {
		return false
	}
	key, found, err := s.vault.get(secretAuthKey)
	if err != nil || !found {
		if err != nil {
			s.logf("auth: %v", err)
		}
		return false
	}
	return subtle.ConstantTimeCompare([]byte(id.token), []byte(token(key, id.name))) == 1
}

// track registers an open connection of a container and returns a function
// that forgets it. Tracked connections are closed when their token stops
// being valid; see revoke.
func (s *Server) track(conn io.Closer, id identity) func() {
	s.liveMu.Lock()
	if s.live == nil {
		s.live = map[io.Closer]identity{}
	}
	s.live[conn] = id
	s.liveMu.Unlock()
	return func() {
		s.liveMu.Lock()
		delete(s.live, conn)
		s.liveMu.Unlock()
	}
}

// revoke closes the open connections whose token is no longer valid, until
// the server closes. A token is only checked when a connection is opened, so
// without this, a connection opened before `auth rotate` would keep working.
func (s *Server) revoke(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.intercepted.done:
			return
		case <-ticker.C:
		}
		s.liveMu.Lock()
		open := make(map[io.Closer]identity, len(s.live))
		for conn, id := range s.live {
			open[conn] = id
		}
		s.liveMu.Unlock()
		for conn, id := range open {
			if !s.valid(id) {
				s.logf("auth: closing a connection of %s, whose token was revoked", id.name)
				_ = conn.Close()
			}
		}
	}
}
