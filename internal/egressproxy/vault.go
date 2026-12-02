package egressproxy

import (
	"errors"
	"sync"
	"time"

	"github.com/jakubdyszkiewicz/isodev/internal/secrets"
)

// vault reads secrets for the running proxy. It remembers each answer for a
// short time, so that a burst of requests doesn't query the store for every
// one, while a token stored or deleted by another isodev command still takes
// effect within seconds.
type vault struct {
	store secrets.Store
	ttl   time.Duration

	mu      sync.Mutex
	entries map[string]vaultEntry
}

type vaultEntry struct {
	value []byte
	found bool
	read  time.Time
}

func newVault(store secrets.Store) *vault {
	return &vault{store: store, ttl: 3 * time.Second, entries: map[string]vaultEntry{}}
}

// get returns the secret and whether it exists.
func (v *vault) get(name string) ([]byte, bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if e, ok := v.entries[name]; ok && time.Since(e.read) < v.ttl {
		return e.value, e.found, nil
	}
	value, err := v.store.Get(name)
	if err != nil && !errors.Is(err, secrets.ErrNotFound) {
		return nil, false, err
	}
	e := vaultEntry{value: value, found: err == nil, read: time.Now()}
	v.entries[name] = e
	return e.value, e.found, nil
}

// fresh is get without the cache, for decisions that must not act on a value
// another process has just replaced, such as using a one-time refresh token.
func (v *vault) fresh(name string) ([]byte, bool, error) {
	v.mu.Lock()
	delete(v.entries, name)
	v.mu.Unlock()
	return v.get(name)
}

func (v *vault) set(name string, value []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.store.Set(name, value); err != nil {
		return err
	}
	v.entries[name] = vaultEntry{value: value, found: true, read: time.Now()}
	return nil
}
