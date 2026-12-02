package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/jakubdyszkiewicz/isodev/internal/paths"
)

// Several isodev processes change secrets: the running proxy refreshes
// logins while commands store and delete them. A lock file makes each change,
// and each read-then-write, one step for all of them.

func withLock(fn func() error) error {
	dir := filepath.Join(paths.StateDir(), "locks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "secrets.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()
	return fn()
}

// locked makes every change to a store take the lock.
type locked struct{ Store }

func (l locked) Set(name string, value []byte) error {
	return withLock(func() error { return l.Store.Set(name, value) })
}

func (l locked) Delete(name string) error {
	return withLock(func() error { return l.Store.Delete(name) })
}

// Update changes a secret based on its current value, as one step: no other
// isodev process can store or delete a secret in between. fn gets the current
// value, and whether there is one, and returns the value to store; with write
// false, nothing changes. Update returns what the secret is afterwards.
func Update(store Store, name string, fn func(current []byte, found bool) (next []byte, write bool, err error)) ([]byte, error) {
	if l, ok := store.(locked); ok {
		store = l.Store
	}
	var result []byte
	err := withLock(func() error {
		current, err := store.Get(name)
		found := err == nil
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		next, write, err := fn(current, found)
		if err != nil {
			return err
		}
		if !write {
			result = current
			if !found {
				return ErrNotFound
			}
			return nil
		}
		result = next
		return store.Set(name, next)
	})
	return result, err
}
