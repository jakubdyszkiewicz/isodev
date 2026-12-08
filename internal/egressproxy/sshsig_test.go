package egressproxy

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/jakubdyszkiewicz/isodev/internal/config"
	"github.com/jakubdyszkiewicz/isodev/internal/secrets"
)

func sha256Base64(s string) string {
	sum := sha256.Sum256([]byte(s))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func privateKeyPEM(t *testing.T, key any, passphrase string) []byte {
	t.Helper()
	var block *pem.Block
	var err error
	if passphrase != "" {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(key, "comment", []byte(passphrase))
	} else {
		block, err = ssh.MarshalPrivateKey(key, "comment")
	}
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(block)
}

func requireCommands(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("%s is not installed", name)
		}
	}
}

// Signatures of every key type verify with OpenSSH, in the git namespace only.
func TestSignaturesVerifyWithOpenSSH(t *testing.T) {
	requireCommands(t, "ssh-keygen")
	_, ed, _ := ed25519.GenerateKey(rand.Reader)
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	for name, key := range map[string]any{"ed25519": ed, "ecdsa": ec, "rsa": rsaKey} {
		t.Run(name, func(t *testing.T) {
			store := secrets.Files{Dir: t.TempDir()}
			public, err := ImportSSHKey(store, privateKeyPEM(t, key, ""), nil)
			if err != nil {
				t.Fatal(err)
			}
			h := &Server{vault: newVault(store)}
			signer, err := h.signer()
			if err != nil {
				t.Fatal(err)
			}
			message := []byte("tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\n\ncommit message\n")
			signature, err := signGit(signer, message)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			signers, sigFile := filepath.Join(dir, "allowed_signers"), filepath.Join(dir, "message.sig")
			if err := os.WriteFile(signers, []byte("me@example.com "+AuthorizedKey(public)+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(sigFile, signature, 0600); err != nil {
				t.Fatal(err)
			}
			verify := func(namespace string) error {
				cmd := exec.Command("ssh-keygen", "-Y", "verify", "-f", signers, "-I", "me@example.com", "-n", namespace, "-s", sigFile)
				cmd.Stdin = strings.NewReader(string(message))
				out, err := cmd.CombinedOutput()
				if err != nil {
					return errors.New(string(out))
				}
				return nil
			}
			if err := verify("git"); err != nil {
				t.Fatalf("ssh-keygen rejects the signature: %v", err)
			}
			if err := verify("file"); err == nil {
				t.Fatal("the signature is valid outside the git namespace")
			}
		})
	}
}

func TestImportEncryptedKey(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	data := privateKeyPEM(t, key, "secret")
	store := secrets.Files{Dir: t.TempDir()}
	if _, err := ImportSSHKey(store, data, func() ([]byte, error) { return []byte("wrong"), nil }); err == nil || !strings.Contains(err.Error(), "incorrect passphrase") {
		t.Fatalf("wrong passphrase: %v", err)
	}
	if _, err := store.Get(secretSSH); !errors.Is(err, secrets.ErrNotFound) {
		t.Fatal("a key was stored despite the wrong passphrase")
	}
	public, err := ImportSSHKey(store, data, func() ([]byte, error) { return []byte("secret"), nil })
	if err != nil {
		t.Fatal(err)
	}
	stored, err := SSHPublicKey(store)
	if err != nil || AuthorizedKey(stored) != AuthorizedKey(public) {
		t.Fatalf("stored key = %v, %v", stored, err)
	}
}

// Git signs a commit through the example's gpg.ssh.program and the proxy's
// signing endpoint, and verifies it with the public key.
func TestGitSignsCommitsThroughProxy(t *testing.T) {
	requireCommands(t, "git", "curl", "ssh-keygen", "sh")
	script, err := filepath.Abs("../../examples/guides/commit-signing/bin/isodev-ssh-sign")
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, config.EgressProxy{})
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	public, err := ImportSSHKey(h.store, privateKeyPEM(t, key, ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, publicLine := h.controlRequest(http.MethodGet, "/ssh/public-key", "", "")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(publicLine) != AuthorizedKey(public) {
		t.Fatalf("public key endpoint: %d %q", resp.StatusCode, publicLine)
	}

	repo, home := t.TempDir(), t.TempDir()
	signers := filepath.Join(home, "allowed_signers")
	if err := os.WriteFile(signers, []byte("me@example.com "+AuthorizedKey(public)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(home, "gitconfig"),
			"ISODEV_EGRESS_PROXY_URL="+strings.Replace(h.proxy.URL, "://", "://isodev-test:"+h.token+"@", 1), "NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init", "--quiet")
	for k, v := range map[string]string{
		"user.name": "Me", "user.email": "me@example.com",
		"gpg.format": "ssh", "gpg.ssh.program": script, "gpg.ssh.allowedSignersFile": signers,
		"user.signingkey": "key::" + strings.TrimSpace(publicLine), "commit.gpgsign": "true",
	} {
		git("config", k, v)
	}
	git("commit", "--quiet", "--allow-empty", "-m", "signed through the proxy")
	if out := git("verify-commit", "HEAD"); !strings.Contains(out, "Good \"git\" signature for me@example.com") {
		t.Fatalf("verify-commit: %s", out)
	}
}
