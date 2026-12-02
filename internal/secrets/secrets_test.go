package secrets

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func checkStore(t *testing.T, s Store, name string) {
	t.Helper()
	t.Cleanup(func() { _ = s.Delete(name) })
	if _, err := s.Get(name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get of a missing secret: %v", err)
	}
	if err := s.Delete(name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete of a missing secret: %v", err)
	}
	for _, value := range []string{"first", "second \x00 value\nwith lines"} {
		if err := s.Set(name, []byte(value)); err != nil {
			t.Fatal(err)
		}
		got, err := s.Get(name)
		if err != nil || !bytes.Equal(got, []byte(value)) {
			t.Fatalf("Get = %q, %v; want %q", got, err, value)
		}
	}
	if err := s.Delete(name); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Delete: %v", err)
	}
}

func TestFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	checkStore(t, Files{Dir: dir}, "github")
	if err := (Files{Dir: dir}).Set("github", []byte("x")); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{dir: 0700, filepath.Join(dir, "github"): 0600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s has mode %o, want %o", path, got, want)
		}
	}
	if err := (Files{Dir: dir}).Set("../escape", []byte("x")); err == nil {
		t.Error("expected an invalid name error")
	}
}

// TestPlatformStore exercises the real store of this system, which on macOS
// is the login keychain, so it only runs with ISODEV_KEYCHAIN_TEST=1.
func TestPlatformStore(t *testing.T) {
	if os.Getenv("ISODEV_KEYCHAIN_TEST") != "1" {
		t.Skip("set ISODEV_KEYCHAIN_TEST=1 to test the system's secret store")
	}
	checkStore(t, platformStore(), "isodev-test-secret")
}
