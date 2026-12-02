package egressproxy

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"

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

func newAuthKey(store secrets.Store) ([]byte, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	key := []byte(hex.EncodeToString(raw))
	return key, store.Set(secretAuthKey, key)
}

// RotateAuthKey replaces the key, which invalidates the tokens of all
// existing containers.
func RotateAuthKey(store secrets.Store) error {
	_, err := newAuthKey(store)
	return err
}

func token(key []byte, container string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("isodev-egress-proxy-v1:" + container))
	return hex.EncodeToString(mac.Sum(nil))
}

// ContainerToken returns the token of the container called name, creating
// the key first if there is none.
func ContainerToken(store secrets.Store, name string) (string, error) {
	key, err := store.Get(secretAuthKey)
	if errors.Is(err, secrets.ErrNotFound) {
		key, err = newAuthKey(store)
	}
	if err != nil {
		return "", err
	}
	return token(key, name), nil
}

// authenticate returns the name of the container whose token the request
// carries in the given header.
func (s *Server) authenticate(r *http.Request, header string) (string, bool) {
	// BasicAuth reads Authorization; give it the header in question.
	probe := http.Request{Header: http.Header{"Authorization": {r.Header.Get(header)}}}
	name, given, ok := probe.BasicAuth()
	if !ok || name == "" {
		return "", false
	}
	key, found, err := s.vault.get(secretAuthKey)
	if err != nil || !found {
		if err != nil {
			s.logf("auth: %v", err)
		}
		return "", false
	}
	if subtle.ConstantTimeCompare([]byte(given), []byte(token(key, name))) != 1 {
		return "", false
	}
	return name, true
}
