// Package secrets stores the egress proxy's credentials: in the macOS
// Keychain, or in files readable only by the owner on other systems.
package secrets

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/jakubdyszkiewicz/isodev/internal/paths"
)

// ErrNotFound reports that no secret is stored under a name.
var ErrNotFound = errors.New("secret not found")

// Store keeps named secrets.
type Store interface {
	// Get returns the secret, or ErrNotFound.
	Get(name string) ([]byte, error)
	// Set stores the secret, replacing an earlier value.
	Set(name string, value []byte) error
	// Delete removes the secret, or returns ErrNotFound.
	Delete(name string) error
	// Location describes where secrets are kept, for messages.
	Location() string
}

// ForceFiles makes Open return the file store on every system. Tests set it
// so that they never touch the user's keychain.
var ForceFiles bool

// Open returns the store for this system. Its changes are serialized with
// those of other isodev processes; see Update.
func Open() Store {
	if ForceFiles {
		return locked{Files{Dir: paths.SecretsDir()}}
	}
	return locked{platformStore()}
}

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

func checkName(name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("invalid secret name %q", name)
	}
	return nil
}

// Files stores each secret as a file in Dir, readable only by the owner.
type Files struct{ Dir string }

func (f Files) Location() string { return f.Dir }

func (f Files) Get(name string) ([]byte, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(f.Dir, name))
	if os.IsNotExist(err) {
		return nil, ErrNotFound
	}
	return b, err
}

func (f Files) Set(name string, value []byte) error {
	if err := checkName(name); err != nil {
		return err
	}
	if err := os.MkdirAll(f.Dir, 0700); err != nil {
		return err
	}
	// The directory may predate this call with a wider mode.
	if err := os.Chmod(f.Dir, 0700); err != nil { //nolint:gosec // A directory needs the execute bit.
		return err
	}
	tmp, err := os.CreateTemp(f.Dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(value); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(f.Dir, name))
}

func (f Files) Delete(name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	err := os.Remove(filepath.Join(f.Dir, name))
	if os.IsNotExist(err) {
		return ErrNotFound
	}
	return err
}
