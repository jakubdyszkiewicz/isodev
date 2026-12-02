// Package egressproxy implements the egress proxy: a host process that adds
// credentials to HTTPS requests from containers, and signs Git commits, so
// that the containers never hold the credentials.
package egressproxy

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jakubdyszkiewicz/isodev/internal/config"
	"github.com/jakubdyszkiewicz/isodev/internal/secrets"
)

// Names of the secrets in the store.
const (
	secretCA  = "ca"
	secretSSH = "ssh"

	// Names of secrets, not secrets.
	SecretGitHubToken      = "github-token"
	SecretClaudeOAuthToken = "claude-oauth-token" //nolint:gosec // A name.
	SecretClaudeAPIKey     = "claude-api-key"
	SecretCodexOAuthLogin  = "codex-oauth-login" //nolint:gosec // A name.
	SecretCodexAPIKey      = "codex-api-key"     //nolint:gosec // A name.

	secretGitHub = SecretGitHubToken
	secretClaude = SecretClaudeOAuthToken
	secretCodex  = SecretCodexOAuthLogin
)

func oauthSecret(name string) string { return "oauth-" + name }

// APIKeySecret is the name of the secret of the api_keys service name.
func APIKeySecret(name string) string { return "api-key-" + name }

const (
	caValidity   = 2 * 365 * 24 * time.Hour
	leafValidity = 7 * 24 * time.Hour
)

// CA is the certificate authority that signs the certificates the proxy
// presents to containers. Its name constraints limit it to the proxied hosts,
// so a leaked key can't impersonate any other site.
type CA struct {
	Cert    *x509.Certificate
	CertPEM []byte
	key     *ecdsa.PrivateKey

	mu     sync.Mutex
	leaves map[string]*tls.Certificate
}

// Hosts returns every host the proxy may add credentials for with cfg: the
// built-in services' and the OAuth services', sorted.
func Hosts(cfg config.EgressProxy) []string {
	var hosts []string
	for _, h := range config.EgressProxyServiceHosts() {
		hosts = append(hosts, h...)
	}
	for _, s := range cfg.OAuth {
		hosts = append(hosts, s.Hosts...)
	}
	for _, k := range cfg.APIKeys {
		hosts = append(hosts, k.Hosts...)
	}
	sort.Strings(hosts)
	return hosts
}

func serialNumber() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
}

// newCA creates a CA limited to hosts and returns it PEM-encoded: the
// certificate followed by the private key.
func newCA(hosts []string) ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := serialNumber()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Isodev egress proxy CA", Organization: []string{"Isodev"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(caValidity),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		// A DNS constraint also permits the host's subdomains. Without an IP
		// constraint, certificates for IP addresses would be unrestricted.
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         hosts,
		ExcludedIPRanges: []*net.IPNet{
			{IP: net.IPv4zero, Mask: net.CIDRMask(0, 32)},
			{IP: net.IPv6zero, Mask: net.CIDRMask(0, 128)},
		},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	_ = pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	_ = pem.Encode(&out, &pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return out.Bytes(), nil
}

func parseCA(data []byte) (*CA, error) {
	ca := &CA{leaves: map[string]*tls.Certificate{}}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			break
		}
		switch block.Type {
		case "CERTIFICATE":
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, fmt.Errorf("stored CA certificate: %w", err)
			}
			ca.Cert, ca.CertPEM = cert, pem.EncodeToMemory(block)
		case "PRIVATE KEY":
			key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if err != nil {
				return nil, fmt.Errorf("stored CA key: %w", err)
			}
			ecKey, ok := key.(*ecdsa.PrivateKey)
			if !ok {
				return nil, errors.New("stored CA key is not an ECDSA key")
			}
			ca.key = ecKey
		}
	}
	if ca.Cert == nil || ca.key == nil {
		return nil, errors.New("stored CA is incomplete; replace it with: isodev egress-proxy ca rotate")
	}
	return ca, nil
}

// LoadCA returns the stored CA, or secrets.ErrNotFound.
func LoadCA(store secrets.Store) (*CA, error) {
	data, err := store.Get(secretCA)
	if err != nil {
		return nil, err
	}
	return parseCA(data)
}

// RotateCA replaces the stored CA with a new one for cfg's hosts.
func RotateCA(store secrets.Store, cfg config.EgressProxy) (*CA, error) {
	data, err := newCA(Hosts(cfg))
	if err != nil {
		return nil, err
	}
	if err := store.Set(secretCA, data); err != nil {
		return nil, err
	}
	return parseCA(data)
}

// EnsureCA returns the stored CA, creating it first if there is none.
func EnsureCA(store secrets.Store, cfg config.EgressProxy) (*CA, error) {
	// One step, so that two commands that start together agree on the CA.
	data, err := secrets.Update(store, secretCA, func(_ []byte, found bool) ([]byte, bool, error) {
		if found {
			return nil, false, nil
		}
		data, err := newCA(Hosts(cfg))
		return data, true, err
	})
	if err != nil {
		return nil, err
	}
	return parseCA(data)
}

// Covers reports whether the CA's name constraints permit host.
func (ca *CA) Covers(host string) bool {
	for _, permitted := range ca.Cert.PermittedDNSDomains {
		if host == permitted || strings.HasSuffix(host, "."+permitted) {
			return true
		}
	}
	return false
}

// Uncovered returns the hosts of cfg that the CA can't sign for, which means
// the configuration gained hosts after the CA was created.
func (ca *CA) Uncovered(cfg config.EgressProxy) []string {
	var missing []string
	for _, h := range Hosts(cfg) {
		if !ca.Covers(h) {
			missing = append(missing, h)
		}
	}
	return missing
}

// Fingerprint is the SHA-256 fingerprint of the CA certificate.
func (ca *CA) Fingerprint() string {
	sum := sha256.Sum256(ca.Cert.Raw)
	return hex.EncodeToString(sum[:])
}

// leaf returns a certificate for host signed by the CA, reusing one that
// stays valid for at least a day.
func (ca *CA) leaf(host string) (*tls.Certificate, error) {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	if cert := ca.leaves[host]; cert != nil && time.Until(cert.Leaf.NotAfter) > 24*time.Hour {
		return cert, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := serialNumber()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	notAfter := now.Add(leafValidity)
	if notAfter.After(ca.Cert.NotAfter) {
		notAfter = ca.Cert.NotAfter
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.Cert, &key.PublicKey, ca.key)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	cert := &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
	ca.leaves[host] = cert
	return cert, nil
}
