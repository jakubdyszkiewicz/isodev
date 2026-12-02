package egressproxy

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"

	"golang.org/x/crypto/ssh"

	"github.com/jakubdyszkiewicz/isodev/internal/secrets"
)

// The proxy signs Git commits and tags with an SSH key, in the SSHSIG format
// that `ssh-keygen -Y sign` produces. It builds the signed data itself with
// the namespace fixed to "git", so the key can't be used to log in to
// anything: SSH authentication signs a different structure.

const (
	sshsigNamespace = "git"
	sshsigMagic     = "SSHSIG"
	// maxSignSize bounds the commit or tag to sign.
	maxSignSize = 32 << 20
)

// ImportSSHKey stores the private key in keyPEM for signing and returns its
// public key. passphrase is called if the key is encrypted; the key is stored
// decrypted, protected by the secret store instead.
func ImportSSHKey(store secrets.Store, keyPEM []byte, passphrase func() ([]byte, error)) (ssh.PublicKey, error) {
	key, err := ssh.ParseRawPrivateKey(keyPEM)
	var missing *ssh.PassphraseMissingError
	if errors.As(err, &missing) {
		if passphrase == nil {
			return nil, errors.New("the key is protected by a passphrase")
		}
		pass, perr := passphrase()
		if perr != nil {
			return nil, perr
		}
		key, err = ssh.ParseRawPrivateKeyWithPassphrase(keyPEM, pass)
		if errors.Is(err, x509.IncorrectPasswordError) {
			return nil, errors.New("incorrect passphrase")
		}
	}
	if err != nil {
		return nil, fmt.Errorf("read the private key: %w", err)
	}
	if k, ok := key.(*ed25519.PrivateKey); ok {
		key = *k
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		return nil, fmt.Errorf("unsupported key: %w", err)
	}
	data := pem.EncodeToMemory(block)
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return nil, err
	}
	return signer.PublicKey(), store.Set(secretSSH, data)
}

// SSHPublicKey returns the public key of the stored signing key, or
// secrets.ErrNotFound.
func SSHPublicKey(store secrets.Store) (ssh.PublicKey, error) {
	data, err := store.Get(secretSSH)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return nil, fmt.Errorf("stored SSH key: %w", err)
	}
	return signer.PublicKey(), nil
}

// AuthorizedKey formats a public key as a line of an authorized_keys or
// allowed signers file, without a trailing newline.
func AuthorizedKey(key ssh.PublicKey) string {
	return string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(key)))
}

// signGit returns the armored SSHSIG signature of message in the git namespace.
func signGit(signer ssh.Signer, message []byte) ([]byte, error) {
	const hashAlgorithm = "sha512"
	digest := sha512.Sum512(message)
	signed := ssh.Marshal(struct {
		Namespace, Reserved, HashAlgorithm string
		Hash                               []byte
	}{sshsigNamespace, "", hashAlgorithm, digest[:]})
	signed = append([]byte(sshsigMagic), signed...)

	var sig *ssh.Signature
	var err error
	if signer.PublicKey().Type() == ssh.KeyAlgoRSA {
		// The default for RSA keys is SHA-1, which OpenSSH rejects.
		algorithmSigner, ok := signer.(ssh.AlgorithmSigner)
		if !ok {
			return nil, errors.New("the RSA key can't sign with SHA-512")
		}
		sig, err = algorithmSigner.SignWithAlgorithm(rand.Reader, signed, ssh.KeyAlgoRSASHA512)
	} else {
		sig, err = signer.Sign(rand.Reader, signed)
	}
	if err != nil {
		return nil, err
	}
	blob := ssh.Marshal(struct {
		Version                            uint32
		PublicKey                          []byte
		Namespace, Reserved, HashAlgorithm string
		Signature                          []byte
	}{1, signer.PublicKey().Marshal(), sshsigNamespace, "", hashAlgorithm, ssh.Marshal(sig)})
	blob = append([]byte(sshsigMagic), blob...)
	// OpenSSH wraps the base64 at 70 columns, which pem.Encode doesn't, but it
	// reads any line length.
	return pem.EncodeToMemory(&pem.Block{Type: "SSH SIGNATURE", Bytes: blob}), nil
}

// signer returns the stored signing key.
func (s *Server) signer() (ssh.Signer, error) {
	data, found, err := s.vault.get(secretSSH)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, credentialError{"no SSH signing key is stored; import one with: isodev egress-proxy ssh import-key PATH"}
	}
	return ssh.ParsePrivateKey(data)
}
