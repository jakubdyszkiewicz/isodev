package container

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/jakubdyszkiewicz/isodev/internal/config"
	"github.com/jakubdyszkiewicz/isodev/internal/egressproxy"
	"github.com/jakubdyszkiewicz/isodev/internal/secrets"
	"github.com/jakubdyszkiewicz/isodev/internal/shell"
)

// Where containers find the egress proxy's CA with egress_proxy.trust_ca.
// NODE_EXTRA_CA_CERTS adds the certificate to the list that Node.js and Bun
// carry, and SSL_CERT_FILE replaces the list of the tools that read it, so it
// points at the system's certificates plus the proxy's.
const (
	egressCACert   = "/usr/local/share/isodev/egress-proxy-ca.crt"
	egressCABundle = "/usr/local/share/isodev/ca-certificates.crt"
)

// trustEgressCAScript reads the CA certificate from stdin, adds it to the
// system's trust store with whichever tool the image has, and writes the
// bundle for SSL_CERT_FILE. It runs on every start, so a rotated CA replaces
// the old one. The trust store tools warn about harmless things, so their
// output only shows when they fail, from a second run.
const trustEgressCAScript = `set -e
dir=/usr/local/share/isodev
mkdir -p "$dir"
cat > "$dir/egress-proxy-ca.crt.new"
mv "$dir/egress-proxy-ca.crt.new" "$dir/egress-proxy-ca.crt"
if command -v update-ca-certificates >/dev/null 2>&1; then
  mkdir -p /usr/local/share/ca-certificates
  cp "$dir/egress-proxy-ca.crt" /usr/local/share/ca-certificates/isodev-egress-proxy.crt
  update-ca-certificates >/dev/null 2>&1 || update-ca-certificates >/dev/null
elif command -v update-ca-trust >/dev/null 2>&1; then
  cp "$dir/egress-proxy-ca.crt" /etc/pki/ca-trust/source/anchors/isodev-egress-proxy.crt
  update-ca-trust extract >/dev/null 2>&1 || update-ca-trust extract
else
  echo "The image has neither update-ca-certificates nor update-ca-trust, so only programs that read SSL_CERT_FILE or NODE_EXTRA_CA_CERTS trust the egress proxy." >&2
fi
system=
for f in /etc/ssl/certs/ca-certificates.crt /etc/pki/tls/certs/ca-bundle.crt /etc/ssl/cert.pem; do
  if [ -f "$f" ]; then system=$f; break; fi
done
{ if [ -n "$system" ]; then cat "$system"; echo; fi; cat "$dir/egress-proxy-ca.crt"; } > "$dir/ca-certificates.crt.new"
mv "$dir/ca-certificates.crt.new" "$dir/ca-certificates.crt"
`

// trustsEgressCA reports whether Isodev sets up trust in the proxy's CA.
func trustsEgressCA(cfg config.Config) bool {
	return cfg.EgressProxy.Enabled && cfg.EgressProxy.TrustsCA()
}

// egressCAEnv lists the variables that point tools at the proxy's CA.
func egressCAEnv() []envVar {
	return []envVar{
		{[]string{"NODE_EXTRA_CA_CERTS"}, egressCACert},
		{[]string{"SSL_CERT_FILE"}, egressCABundle},
	}
}

// trustEgressCAArgs runs the script as root, which writing to the system's
// trust store needs, whoever the image's user is.
func trustEgressCAArgs(r Record) []string {
	return []string{"exec", "-i", "--user", "0", r.Container, "sh", "-c", trustEgressCAScript}
}

// trustEgressCA makes the container trust the proxy's CA, creating the CA if
// there is none yet, so the proxy doesn't have to be running.
func trustEgressCA(r Record, cfg config.Config) error {
	if !trustsEgressCA(cfg) {
		return nil
	}
	ca, err := egressproxy.EnsureCA(secrets.Open(), cfg.EgressProxy)
	if err != nil {
		return fmt.Errorf("egress proxy CA: %w", err)
	}
	if missing := ca.Uncovered(cfg.EgressProxy); len(missing) > 0 {
		fmt.Fprintf(os.Stderr, "warning: the egress proxy's CA doesn't cover %s, so requests to them fail; replace it with: isodev egress-proxy ca rotate\n", strings.Join(missing, ", "))
	}
	return runTrustEgressCA(r, bytes.NewReader(ca.CertPEM))
}

func runTrustEgressCA(r Record, cert io.Reader) error {
	cmd := exec.Command("docker", trustEgressCAArgs(r)...)
	cmd.Stdin = cert
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("trust the egress proxy's CA in the container: %w; if the image sets up trust itself, set egress_proxy.trust_ca: false", err)
	}
	return nil
}

// previewTrustEgressCA describes trustEgressCA for --dry-run.
func previewTrustEgressCA(w io.Writer, r Record, cfg config.Config) {
	if !trustsEgressCA(cfg) {
		return
	}
	fmt.Fprintln(w, "# Trust the egress proxy's CA: write its certificate to "+egressCACert+", add it to the system's trust store, and write "+egressCABundle)
	shell.Print(w, append([]string{"docker"}, trustEgressCAArgs(r)...)...)
	fmt.Fprintln(w, "# The CA certificate is supplied on stdin")
}
