// Package config loads and validates the global isodev configuration in
// ~/.config/isodev/config.yaml.
package config

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/jakubdyszkiewicz/isodev/internal/paths"
)

//go:generate go run ./schemagen -schema ../../docs/static/config.schema.json -docs ../../docs/content/docs/configuration.md

// Defaults for unset fields. The generated schema and reference read them from here.
const (
	DefaultImage      = "ubuntu:24.04"
	DefaultDockerfile = "Dockerfile"
)

// DefaultCommand is the container command used when command is not set.
func DefaultCommand() []string { return []string{"sleep", "infinity"} }

// The doc comments on the fields below are the user-facing reference for
// config.yaml: `go generate ./...` turns them into the documentation site's
// configuration page and JSON Schema under docs/. Keep them accurate and written for users.

// Config describes how isodev creates and runs workspace containers.
type Config struct {
	// Image for new containers. The `ISODEV_IMAGE` environment variable overrides it. Required when `build` is set, because it names the built image.
	Image string `yaml:"image" json:"image"`
	// Build the image before creating each new container, with `docker build --tag IMAGE --file DOCKERFILE CONTEXT`. Docker reuses cached layers and build output goes to stderr. A failed build prevents creation. Existing containers are not rebuilt.
	Build *Build `yaml:"build" json:"build"`
	// Command arguments passed to the image. The container must keep running so that lifecycle scripts and agent commands can run in it. Containers run with `--init`.
	Command []string `yaml:"command" json:"command"`
	// Run containers with `--privileged`, for example for Docker-in-Docker. Privileged containers have broad access to the host.
	Privileged bool `yaml:"privileged" json:"privileged"`
	// OCI runtime for new containers, passed to `docker run --runtime`. The runtime must be registered with the Docker daemon. For example, `sysbox-runc` from [Sysbox](https://github.com/nestybox/sysbox) runs Docker-in-Docker without `privileged`. When unset, Docker uses its default runtime.
	Runtime string `yaml:"runtime" json:"runtime"`
	// Linux capabilities added to new containers, each passed to `docker run --cap-add`, such as `NET_ADMIN`. Use them instead of `privileged` when a container needs only specific privileges. Each capability gives the container more access to the host.
	CapAdd []string `yaml:"cap_add" json:"cap_add"`
	// Host devices added to new containers, each passed to `docker run --device`, in the Compose short form `HOST_PATH[:CONTAINER_PATH[:PERMISSIONS]]`, such as `/dev/net/tun`. On macOS, the paths are in Docker's Linux VM.
	Devices []string `yaml:"devices" json:"devices"`
	// Fixed environment variables set when a container is created. Values are strings; variable interpolation is not supported.
	Environment map[string]string `yaml:"environment" json:"environment"`
	// Mounts added to each new container, in the Compose long form: host directories and files, and Docker volumes. Isodev adds the workspace mount itself. Mounted sources are visible to the container even when read-only.
	Volumes []Mount `yaml:"volumes" json:"volumes"`
	// What Isodev does when it creates or starts a container, and when it runs a command in one.
	Lifecycle Lifecycle `yaml:"lifecycle" json:"lifecycle"`
	// How Isodev handles a workspace that is a linked Git worktree. A worktree's `.git` file points into the main repository's Git directory, which the container doesn't have unless Isodev provides it.
	GitWorktree GitWorktree `yaml:"git_worktree" json:"git_worktree"`
	// The optional egress proxy, a host process started with `isodev egress-proxy serve` that adds credentials to requests from containers, so the containers don't hold them. See [Egress proxy](../egress-proxy).
	EgressProxy EgressProxy `yaml:"egress_proxy" json:"egress_proxy"`
}

// DefaultEgressProxyListen is the address the egress proxy listens on when
// egress_proxy.listen is not set, except on Linux hosts with a Docker bridge;
// see defaultListen.
const DefaultEgressProxyListen = "127.0.0.1:9870"

// dockerBridgeAddress returns the IPv4 address of the Docker bridge on a
// Linux host, or "" if there is none. Tests replace it.
var dockerBridgeAddress = func() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	iface, err := net.InterfaceByName("docker0")
	if err != nil {
		return ""
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return ""
	}
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok && ipnet.IP.To4() != nil {
			return ipnet.IP.String()
		}
	}
	return ""
}

// defaultListen is where the proxy listens when listen is not set: the
// address where containers find the host. With Docker Desktop and OrbStack
// that is the host's loopback, which they forward host.docker.internal to.
// With Docker Engine on Linux, containers can't reach the host's loopback,
// and host.docker.internal is the Docker bridge.
func defaultListen() string {
	if bridge := dockerBridgeAddress(); bridge != "" {
		_, port, _ := net.SplitHostPort(DefaultEgressProxyListen)
		return net.JoinHostPort(bridge, port)
	}
	return DefaultEgressProxyListen
}

// EgressProxyHost is the name containers reach the host's egress proxy by.
const EgressProxyHost = "host.docker.internal"

// EgressProxyServiceHosts lists the hosts of the proxy's built-in services.
// OAuth services can't claim them.
func EgressProxyServiceHosts() map[string][]string {
	return map[string][]string{
		"github": {"github.com", "gist.github.com", "api.github.com", "uploads.github.com"},
		"claude": {"api.anthropic.com"},
		"codex":  {"chatgpt.com", "auth.openai.com", "api.openai.com"},
	}
}

// EgressProxy configures the egress proxy and whether containers use it.
type EgressProxy struct {
	// Send HTTPS requests from new containers through the egress proxy: Isodev sets `HTTPS_PROXY`, `NO_PROXY` and `ISODEV_EGRESS_PROXY_URL` in the container and makes `host.docker.internal` resolve to the host. The URLs carry a token that identifies the container to the proxy, which refuses requests without one. With `trust_ca`, the container also trusts the proxy's CA, which can only issue certificates for the hosts of the proxy's services. Variables you set in `environment` win. The proxy must be running.
	Enabled bool `yaml:"enabled" json:"enabled"`
	// Make containers trust the egress proxy's CA, so that the proxy can add credentials to their requests. Each time Isodev creates or starts a container, before its scripts, it writes the CA certificate to `/usr/local/share/isodev/egress-proxy-ca.crt` and adds it to the system's trust store with `update-ca-certificates` or `update-ca-trust`, if the image has either. New containers get `NODE_EXTRA_CA_CERTS`, pointing at the certificate, and `SSL_CERT_FILE`, pointing at `/usr/local/share/isodev/ca-certificates.crt`: the system's certificates and the proxy's. Set it to `false` if your image sets up trust itself.
	TrustCA *bool `yaml:"trust_ca,omitempty" json:"trust_ca,omitempty"`
	// Address the proxy listens on, as an IP address and a port. Containers connect to its port on `host.docker.internal`. The default is where that name leads: `127.0.0.1:9870` with Docker Desktop and OrbStack on macOS, which forward it to the host's loopback, and port 9870 on the address of the `docker0` bridge, usually `172.17.0.1`, with Docker Engine on Linux. `isodev config show` prints the address in use. The proxy only serves containers that Isodev created, which authenticate with a token; still, don't listen on an address that other machines reach.
	Listen string `yaml:"listen" json:"listen"`
	// OAuth services. For each, `isodev egress-proxy oauth login NAME` signs you in with the authorization code flow and PKCE, and the proxy adds the access token to requests to the service's hosts, refreshing it when it expires.
	OAuth []OAuthService `yaml:"oauth" json:"oauth"`
	// API keys for other services. Store each key with `isodev egress-proxy api-key set NAME`; `modify_headers` says how the proxy puts it into requests, so a container only needs a placeholder. GitHub, Claude and Codex have commands of their own and can't be listed here.
	APIKeys []APIKey `yaml:"api_keys" json:"api_keys"`
	// Credential helpers: host commands whose output a container can ask the proxy for, for a credential that must be in the container itself because the proxy can't add it to requests. Unlike the proxy's other credentials, a released one can be read and copied by everything in the container, so make the command print something short-lived and narrow.
	CredentialHelpers []CredentialHelper `yaml:"credential_helpers" json:"credential_helpers"`
}

// APIKey is a service whose requests carry a stored key.
type APIKey struct {
	// Name of the service, used in commands. It must be unique in the list. Use lowercase letters, digits and `-`.
	Name string `yaml:"name" json:"name" jsonschema:"required"`
	// Hosts whose HTTPS requests get the key, such as `opencode.ai`. Each host belongs to one service. After changing hosts, replace the CA with `isodev egress-proxy ca rotate`.
	Hosts []string `yaml:"hosts" json:"hosts" jsonschema:"required"`
	// How the key gets into requests to the hosts.
	ModifyHeaders ModifyHeaders `yaml:"modify_headers" json:"modify_headers" jsonschema:"required"`
}

// ModifyHeaders says how a credential gets into a request. In each value,
// `{token}` stands for the credential.
type ModifyHeaders struct {
	// Headers set on every request to the hosts, whether or not the request has them. Use it when the client can't send the header the service wants. Every request to the hosts then carries the credential, also one that asked for none, so use it only for hosts that serve nothing else.
	Set []HeaderValue `yaml:"set" json:"set"`
	// Headers replaced only in requests that already have them, whatever their value. The client then chooses how it authenticates, and a request without a credential stays that way. List several when a service takes the credential in different headers, such as `Authorization` for one API and `X-Api-Key` for another.
	Replace []HeaderValue `yaml:"replace" json:"replace"`
	// Headers removed from every request, such as a placeholder `X-Api-Key` that the client insists on sending next to a header from `set`.
	Remove []string `yaml:"remove" json:"remove"`
}

// HeaderValue is a header and the value it gets.
type HeaderValue struct {
	// Header name, such as `Authorization` or `X-Api-Key`.
	Name string `yaml:"name" json:"name" jsonschema:"required"`
	// Header value, where `{token}` is replaced with the credential, such as `Bearer {token}`, or `{token}` for the credential alone.
	Value string `yaml:"value" json:"value" jsonschema:"required"`
}

// validate checks the rules. Errors name fields relative to field.
func (m ModifyHeaders) validate(field string) error {
	if len(m.Set) == 0 && len(m.Replace) == 0 {
		return fmt.Errorf("%s: list at least one header under set or replace", field)
	}
	seen := map[string]string{}
	claim := func(header, list string) error {
		if !headerToken.MatchString(header) {
			return fmt.Errorf("%s.%s: invalid header name %q", field, list, header)
		}
		canonical := strings.ToLower(header)
		if other, taken := seen[canonical]; taken {
			return fmt.Errorf("%s.%s: header %s is already listed under %s", field, list, header, other)
		}
		seen[canonical] = list
		return nil
	}
	for _, l := range []struct {
		name    string
		headers []HeaderValue
	}{{"set", m.Set}, {"replace", m.Replace}} {
		for i, h := range l.headers {
			if err := claim(h.Name, l.name); err != nil {
				return err
			}
			if !strings.Contains(h.Value, "{token}") || strings.ContainsAny(h.Value, "\r\n\x00") {
				return fmt.Errorf("%s.%s[%d].value: %q must contain {token}", field, l.name, i, h.Value)
			}
		}
	}
	for _, h := range m.Remove {
		if err := claim(h, "remove"); err != nil {
			return err
		}
	}
	return nil
}

// Approval modes of a credential helper.
const (
	ApprovalPrompt = "prompt"
	ApprovalAlways = "always"
)

// CredentialHelper is a host command whose output containers can request.
type CredentialHelper struct {
	// Name of the helper, which containers ask for it by, used in commands. It must be unique in the list. Use lowercase letters, digits and `-`.
	Name string `yaml:"name" json:"name" jsonschema:"required"`
	// Command and arguments that print the credential on standard output. It runs on the host as the proxy's user, without a shell, and containers can't add to or change its arguments. Use an absolute path, or set `PATH` in `environment`: as a service, the proxy has a minimal `PATH`.
	Command []string `yaml:"command" json:"command" jsonschema:"required"`
	// Environment variables for the command, added to the proxy's own, such as `AWS_PROFILE`.
	Environment map[string]string `yaml:"environment" json:"environment"`
	// `prompt` asks you on the host each time a container requests the credential, with a dialog that offers Deny, Allow Once and Always Allow; Always Allow lasts for that workspace until the proxy restarts. `always` releases it to every Isodev container without asking. Prompts need macOS; on Linux, requests to a `prompt` helper are refused, so set `always`.
	Approval string `yaml:"approval" json:"approval" jsonschema:"enum=prompt,enum=always"`
	// How long the proxy reuses the command's output instead of running it again, as a duration such as `10m`. Approval is still checked for each request. Keep it shorter than the credential's lifetime. When unset, the command runs for every request.
	Cache string `yaml:"cache" json:"cache"`
}

// CacheDuration is Cache as a duration.
func (h CredentialHelper) CacheDuration() time.Duration {
	d, _ := time.ParseDuration(h.Cache)
	return d
}

// ContainerURL is the proxy's URL as containers reach it, without credentials.
func (e EgressProxy) ContainerURL() string { return e.containerURL(nil) }

// ContainerURLFor is the proxy's URL for the container called name, with the
// token that authenticates it.
func (e EgressProxy) ContainerURLFor(name, token string) string {
	return e.containerURL(url.UserPassword(name, token))
}

func (e EgressProxy) containerURL(user *url.Userinfo) string {
	_, port, _ := net.SplitHostPort(e.Listen)
	return (&url.URL{Scheme: "http", User: user, Host: net.JoinHostPort(EgressProxyHost, port)}).String()
}

// TrustsCA reports whether containers trust the proxy's CA. It defaults to
// true.
func (e EgressProxy) TrustsCA() bool { return e.TrustCA == nil || *e.TrustCA }

// OAuthService returns the OAuth service called name.
func (e EgressProxy) OAuthService(name string) (OAuthService, bool) {
	for _, s := range e.OAuth {
		if s.Name == name {
			return s, true
		}
	}
	return OAuthService{}, false
}

// APIKey returns the api_keys service called name.
func (e EgressProxy) APIKey(name string) (APIKey, bool) {
	for _, k := range e.APIKeys {
		if k.Name == name {
			return k, true
		}
	}
	return APIKey{}, false
}

// CredentialHelper returns the credential helper called name.
func (e EgressProxy) CredentialHelper(name string) (CredentialHelper, bool) {
	for _, h := range e.CredentialHelpers {
		if h.Name == name {
			return h, true
		}
	}
	return CredentialHelper{}, false
}

// OAuthService is a service whose requests get an OAuth access token.
type OAuthService struct {
	// Name of the service, used in commands. It must be unique in the list. Use lowercase letters, digits and `-`.
	Name string `yaml:"name" json:"name" jsonschema:"required"`
	// Hosts whose HTTPS requests get the token, such as `ai-gateway.example.com`. Each host belongs to one service. After changing hosts, replace the CA with `isodev egress-proxy ca rotate`, because the CA is limited to the proxied hosts and their subdomains.
	Hosts []string `yaml:"hosts" json:"hosts" jsonschema:"required"`
	// How `isodev egress-proxy oauth login` signs you in to the service.
	Login OAuthLogin `yaml:"login" json:"login" jsonschema:"required"`
	// How the access token gets into requests to the hosts.
	ModifyHeaders ModifyHeaders `yaml:"modify_headers" json:"modify_headers" jsonschema:"required"`
}

// OAuthLogin is how a login to an OAuth service is made.
type OAuthLogin struct {
	// Issuer URL. Its endpoints are discovered from `/.well-known/openid-configuration`, or `/.well-known/oauth-authorization-server`.
	Issuer string `yaml:"issuer" json:"issuer" jsonschema:"required"`
	// Client ID of a public client: no client secret is used.
	ClientID string `yaml:"client_id" json:"client_id" jsonschema:"required"`
	// Audience requested for the access token, for issuers that take an `audience` parameter.
	Audience string `yaml:"audience" json:"audience"`
	// Space-separated scopes to request. Include the scope your issuer needs for refresh tokens, usually `offline_access`; without a refresh token you log in again when the access token expires.
	Scope string `yaml:"scope" json:"scope"`
	// Redirect URL registered with the issuer, such as `http://localhost:9876/callback`. It must be an `http` URL on `localhost` or `127.0.0.1` with a port: `oauth login` listens there until the login completes.
	RedirectURL string `yaml:"redirect_url" json:"redirect_url" jsonschema:"required"`
}

// Git worktree modes.
const (
	GitWorktreeOff    = "off"
	GitWorktreeMount  = "mount"
	GitWorktreeInline = "inline"
)

// GitWorktree configures how linked Git worktrees work in containers.
type GitWorktree struct {
	// What happens to the main repository's Git directory, which Git calls the common directory and which a linked worktree's `.git` file points to. `mount` mounts it read-write at its host path, and the workspace at its host path, so commits go straight into the main repository. `inline` replaces the worktree's `.git` file with an independent repository before the container is created, so the container has no access to the main repository, and `isodev down` restores the link. `off` leaves it alone, so Git doesn't work in the container. It applies when a container is created, so switch with `isodev up --recreate`; an inlined worktree is then restored first if the new value isn't `inline`. When unset in a worktree, `isodev up` warns and uses `off`, and Paseo and Zed setup fail.
	CommonDir string `yaml:"common_dir" json:"common_dir" jsonschema:"enum=mount,enum=inline,enum=off"`
}

// Build configures building the image.
type Build struct {
	// Build context directory, which must exist. It is sent to Docker, so keep credentials and hook scripts outside it.
	Context string `yaml:"context" json:"context" jsonschema:"required"`
	// Dockerfile path, relative to the context.
	Dockerfile string `yaml:"dockerfile" json:"dockerfile"`
}

// Mount types.
const (
	MountBind   = "bind"
	MountVolume = "volume"
)

// Mount is a host path or Docker volume mounted into each new container.
type Mount struct {
	// `bind` mounts a host directory or file. `volume` mounts a Docker volume, which lives on Docker's own disk, so it works for data that needs a real Linux filesystem, such as an inner Docker daemon's `/var/lib/docker`, on macOS too.
	Type string `yaml:"type" json:"type" jsonschema:"required,enum=bind,enum=volume"`
	// For `bind`, the host path, which must exist; `~/` is the host user's home, and relative paths are relative to `~/.config/isodev`. For `volume`, the name of a Docker volume shared by all containers and kept when they are removed. Without a source, a `volume` is private to the container: it is kept by `isodev up --recreate`, emptied by `up --recreate --renew-volumes`, and removed by `isodev down`.
	Source string `yaml:"source" json:"source"`
	// Absolute path in the container. It must not overlap the workspace.
	Target string `yaml:"target" json:"target" jsonschema:"required"`
	// Mount read-only.
	ReadOnly bool `yaml:"read_only" json:"read_only"`
}

// Lifecycle configures the container lifecycle.
type Lifecycle struct {
	// Runs once in each new container, after `on_start`. If a script fails, the rest are skipped and the new container and its network are removed. Changes apply only to new containers.
	OnCreate Stage `yaml:"on_create" json:"on_create"`
	// Runs in each new container before `on_create`, and again whenever Isodev starts a stopped container with `up`, `start`, or Paseo or Zed setup, using the current configuration. If a script fails, the rest are skipped: a new container and its network are removed, and a started container is stopped again. Starting a container with `docker start` skips it.
	OnStart Stage `yaml:"on_start" json:"on_start"`
	// Applied each time Isodev runs a command or opens a shell in a container: `isodev exec`, `isodev enter`, and Paseo and Zed agent launches. Changes apply without recreating the container.
	OnExec Exec `yaml:"on_exec" json:"on_exec"`
}

// Stage is a lifecycle stage that runs scripts.
type Stage struct {
	// Scripts that run in order, each streamed to `sh` in the container with the workspace as the working directory.
	Scripts []Script `yaml:"scripts" json:"scripts"`
}

// Script is a host-side shell script streamed to `sh` in the container, with
// the workspace as the working directory.
type Script struct {
	// Script path. `~/` is the host user's home, and relative paths are relative to `~/.config/isodev`. The script runs with `sh`, with standard input from `/dev/null`; its shebang is ignored. `ISODEV_PROBE` is `1` in the Paseo probe container and `0` otherwise. Output goes to stderr.
	File string `yaml:"file" json:"file" jsonschema:"required"`
}

// Exec configures commands that isodev runs in containers.
type Exec struct {
	// Names of environment variables copied from the invoking process into each command and shell. Values are read on every invocation and passed by name, so they don't appear in process arguments. Unset variables are omitted; empty values are forwarded. Forward secrets only to containers and commands you trust.
	ForwardEnvVars []string `yaml:"forward_env_vars" json:"forward_env_vars"`
}

// Load reads the configuration file if present, applies defaults and the
// ISODEV_IMAGE override, resolves paths and validates the result.
func Load() (Config, error) {
	cfg := Config{Command: DefaultCommand()}
	path := paths.ConfigFile()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return cfg, err
	}
	if err == nil {
		if err := checkLegacy(data); err != nil {
			return cfg, fmt.Errorf("read %s: %w", path, err)
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(&cfg); err != nil && err != io.EOF {
			return cfg, fmt.Errorf("read %s: %w", path, err)
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			if err == nil {
				err = fmt.Errorf("multiple YAML documents are not supported")
			}
			return cfg, fmt.Errorf("read %s: %w", path, err)
		}
	}
	if image := os.Getenv("ISODEV_IMAGE"); image != "" {
		cfg.Image = image
	}
	if cfg.Image == "" && cfg.Build != nil {
		return cfg, fmt.Errorf("image is required when build is configured")
	}
	if cfg.Image == "" {
		cfg.Image = DefaultImage
	}
	if len(cfg.Command) == 0 || cfg.Command[0] == "" {
		return cfg, fmt.Errorf("command must not be empty")
	}
	for k := range cfg.Environment {
		if k == "" || strings.ContainsAny(k, "=\x00") {
			return cfg, fmt.Errorf("invalid environment variable name %q", k)
		}
	}
	for i, c := range cfg.CapAdd {
		if c == "" || strings.ContainsAny(c, " \x00") {
			return cfg, fmt.Errorf("cap_add[%d]: invalid capability %q", i, c)
		}
	}
	for i, d := range cfg.Devices {
		if !strings.HasPrefix(d, "/") || strings.ContainsRune(d, 0) {
			return cfg, fmt.Errorf("devices[%d]: %q must start with an absolute host path", i, d)
		}
	}
	for _, name := range cfg.Lifecycle.OnExec.ForwardEnvVars {
		if name == "" || strings.ContainsAny(name, "=\x00") {
			return cfg, fmt.Errorf("invalid lifecycle.on_exec environment variable name %q", name)
		}
	}
	switch cfg.GitWorktree.CommonDir {
	case "", GitWorktreeMount, GitWorktreeInline, GitWorktreeOff:
	default:
		return cfg, fmt.Errorf("git_worktree.common_dir: unknown value %q; use %s, %s or %s", cfg.GitWorktree.CommonDir, GitWorktreeInline, GitWorktreeMount, GitWorktreeOff)
	}
	if err := cfg.EgressProxy.validate(); err != nil {
		return cfg, fmt.Errorf("egress_proxy.%w", err)
	}
	base := filepath.Dir(path)
	if cfg.Build != nil {
		cfg.Build.Context, err = expandPath(cfg.Build.Context, base)
		if err != nil {
			return cfg, fmt.Errorf("build context: %w", err)
		}
		if cfg.Build.Dockerfile == "" {
			cfg.Build.Dockerfile = DefaultDockerfile
		}
		cfg.Build.Dockerfile, err = expandPath(cfg.Build.Dockerfile, cfg.Build.Context)
		if err != nil {
			return cfg, fmt.Errorf("build dockerfile: %w", err)
		}
	}
	for i := range cfg.Volumes {
		m := &cfg.Volumes[i]
		if m.Type != MountBind && m.Type != MountVolume {
			return cfg, fmt.Errorf("volumes[%d]: unsupported type %q; use %s or %s", i, m.Type, MountBind, MountVolume)
		}
		if !filepath.IsAbs(m.Target) || filepath.Clean(m.Target) == "/" {
			return cfg, fmt.Errorf("volumes[%d]: target must be an absolute non-root path", i)
		}
		m.Target = filepath.Clean(m.Target)
		for j := range cfg.Volumes[:i] {
			if filepath.Clean(cfg.Volumes[j].Target) == m.Target {
				return cfg, fmt.Errorf("volumes[%d]: target %s is already mounted by volumes[%d]", i, m.Target, j)
			}
		}
		if m.Type == MountVolume {
			if m.Source != "" && !volumeName.MatchString(m.Source) {
				return cfg, fmt.Errorf("volumes[%d]: invalid volume name %q; volume names use letters, digits, _, . and -", i, m.Source)
			}
			continue
		}
		m.Source, err = expandPath(m.Source, base)
		if err != nil {
			return cfg, fmt.Errorf("volumes[%d]: %w", i, err)
		}
		if _, err = os.Stat(m.Source); err != nil {
			return cfg, fmt.Errorf("volumes[%d] source %s: %w", i, m.Source, err)
		}
	}
	for _, list := range []struct {
		name    string
		scripts []Script
	}{{"on_start", cfg.Lifecycle.OnStart.Scripts}, {"on_create", cfg.Lifecycle.OnCreate.Scripts}} {
		name, scripts := list.name, list.scripts
		for i := range scripts {
			script := &scripts[i]
			if script.File == "" {
				return cfg, fmt.Errorf("lifecycle.%s.scripts[%d]: file is required", name, i)
			}
			script.File, err = expandPath(script.File, base)
			if err != nil {
				return cfg, fmt.Errorf("lifecycle.%s.scripts[%d]: %w", name, i, err)
			}
			if _, err = os.ReadFile(script.File); err != nil {
				return cfg, fmt.Errorf("lifecycle.%s.scripts[%d] %s: %w", name, i, script.File, err)
			}
		}
	}
	return cfg, nil
}

var (
	entryName   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	hostName    = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]([a-z0-9-]*[a-z0-9])?$`)
	headerToken = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
)

// validate applies defaults to the egress proxy configuration and checks it.
// Errors name fields relative to egress_proxy.
func (e *EgressProxy) validate() error {
	if e.Listen == "" {
		e.Listen = defaultListen()
	}
	if e.TrustCA == nil {
		trust := true
		e.TrustCA = &trust
	}
	host, port, err := net.SplitHostPort(e.Listen)
	if err != nil || host == "" || net.ParseIP(host) == nil {
		return fmt.Errorf("listen: %q must be an IP address and a port, such as %s", e.Listen, DefaultEgressProxyListen)
	}
	if n, err := net.LookupPort("tcp", port); err != nil || n == 0 {
		return fmt.Errorf("listen: invalid port %q", port)
	}
	owner := map[string]string{}
	for service, hosts := range EgressProxyServiceHosts() {
		for _, h := range hosts {
			owner[h] = "the built-in " + service + " service"
		}
	}
	// checkName validates the name of entry i of a list and returns the
	// prefix for errors about its fields.
	checkName := func(list string, i int, name string, seen map[string]bool) (string, error) {
		switch {
		case name == "":
			return "", fmt.Errorf("%s[%d].name is required", list, i)
		case !entryName.MatchString(name):
			return "", fmt.Errorf("%s[%d].name: invalid name %q; use lowercase letters, digits and -", list, i, name)
		case seen[name]:
			return "", fmt.Errorf("%s[%d].name: %q is used twice; names must be unique", list, i, name)
		}
		seen[name] = true
		return list + "." + name, nil
	}
	claimHosts := func(field string, hosts []string) error {
		if len(hosts) == 0 {
			return fmt.Errorf("%s.hosts: at least one host is required", field)
		}
		for _, h := range hosts {
			if !hostName.MatchString(h) {
				return fmt.Errorf("%s.hosts: %q must be a lowercase host name without a scheme, port or wildcard", field, h)
			}
			if other, taken := owner[h]; taken {
				return fmt.Errorf("%s.hosts: %s already belongs to %s", field, h, other)
			}
			owner[h] = field
		}
		return nil
	}
	seen := map[string]bool{}
	for i, s := range e.OAuth {
		field, err := checkName("oauth", i, s.Name, seen)
		if err != nil {
			return err
		}
		if err := claimHosts(field, s.Hosts); err != nil {
			return err
		}
		issuer, err := url.Parse(s.Login.Issuer)
		if err != nil || issuer.Host == "" || issuer.RawQuery != "" || issuer.Fragment != "" || (issuer.Scheme != "https" && (issuer.Scheme != "http" || !isLoopbackHost(issuer.Hostname()))) {
			return fmt.Errorf("%s.login.issuer: %q must be an https URL", field, s.Login.Issuer)
		}
		if s.Login.ClientID == "" {
			return fmt.Errorf("%s.login.client_id is required", field)
		}
		redirect, err := url.Parse(s.Login.RedirectURL)
		if err != nil || redirect.Scheme != "http" || !isLoopbackHost(redirect.Hostname()) || redirect.Port() == "" || redirect.RawQuery != "" || redirect.Fragment != "" {
			return fmt.Errorf("%s.login.redirect_url: %q must be an http URL on localhost or 127.0.0.1 with a port, such as http://localhost:9876/callback", field, s.Login.RedirectURL)
		}
		if err := s.ModifyHeaders.validate(field + ".modify_headers"); err != nil {
			return err
		}
	}
	seen = map[string]bool{}
	for i, k := range e.APIKeys {
		field, err := checkName("api_keys", i, k.Name, seen)
		if err != nil {
			return err
		}
		if err := claimHosts(field, k.Hosts); err != nil {
			return err
		}
		if err := k.ModifyHeaders.validate(field + ".modify_headers"); err != nil {
			return err
		}
	}
	seen = map[string]bool{}
	for i := range e.CredentialHelpers {
		h := &e.CredentialHelpers[i]
		field, err := checkName("credential_helpers", i, h.Name, seen)
		if err != nil {
			return err
		}
		if len(h.Command) == 0 || h.Command[0] == "" {
			return fmt.Errorf("%s.command is required", field)
		}
		for k := range h.Environment {
			if k == "" || strings.ContainsAny(k, "=\x00") {
				return fmt.Errorf("%s.environment: invalid variable name %q", field, k)
			}
		}
		switch h.Approval {
		case "":
			h.Approval = ApprovalPrompt
		case ApprovalPrompt, ApprovalAlways:
		default:
			return fmt.Errorf("%s.approval: unknown mode %q; use %s or %s", field, h.Approval, ApprovalPrompt, ApprovalAlways)
		}
		if h.Cache != "" {
			if d, err := time.ParseDuration(h.Cache); err != nil || d < 0 {
				return fmt.Errorf("%s.cache: %q must be a duration such as 10m", field, h.Cache)
			}
		}
	}
	return nil
}

func isLoopbackHost(host string) bool { return host == "localhost" || host == "127.0.0.1" }

// volumeName matches the Docker volume names that volumes[].source accepts.
var volumeName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// checkLegacy rejects earlier forms of settings, with an error that shows the
// current form: docker_storage, a single script or a list of scripts directly
// under on_create or on_start, and a top-level on_exec.
func checkLegacy(data []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil || len(doc.Content) == 0 {
		return nil // The decoder reports syntax errors.
	}
	root := doc.Content[0]
	if storage := mappingValue(root, "docker_storage"); storage != nil {
		return fmt.Errorf("line %d: docker_storage was replaced by a private volume; remove it and add:\n  volumes:\n    - type: volume\n      target: /var/lib/docker", storage.Line)
	}
	if exec := mappingValue(root, "on_exec"); exec != nil {
		return fmt.Errorf("line %d: on_exec belongs under lifecycle; write it as:\n  lifecycle:\n    on_exec:\n      forward_env_vars: [NAME]", exec.Line)
	}
	if mode := mappingValue(mappingValue(root, "git_worktree"), "mode"); mode != nil {
		renamed := map[string]string{"replace": GitWorktreeInline, "mount-common-dir": GitWorktreeMount, "none": GitWorktreeOff}
		if value, ok := renamed[mode.Value]; ok {
			return fmt.Errorf("line %d: git_worktree.mode was renamed; write it as:\n  git_worktree:\n    common_dir: %s", mode.Line, value)
		}
		return fmt.Errorf("line %d: git_worktree.mode was renamed to git_worktree.common_dir, with the values %s, %s and %s", mode.Line, GitWorktreeInline, GitWorktreeMount, GitWorktreeOff)
	}
	lifecycle := mappingValue(root, "lifecycle")
	for _, name := range []string{"on_start", "on_create"} {
		stage := mappingValue(lifecycle, name)
		if stage == nil || (stage.Kind == yaml.MappingNode && mappingValue(stage, "file") == nil) {
			continue
		}
		if stage.Kind == yaml.SequenceNode || stage.Kind == yaml.MappingNode {
			return fmt.Errorf("line %d: lifecycle.%s lists its scripts under scripts; write it as:\n  %s:\n    scripts:\n      - file: SCRIPT", stage.Line, name, name)
		}
	}
	return nil
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

// ValidateBuild checks that the configured build context and Dockerfile exist.
func (c Config) ValidateBuild() error {
	if c.Build == nil {
		return nil
	}
	info, err := os.Stat(c.Build.Context)
	if err != nil {
		return fmt.Errorf("build context %s: %w", c.Build.Context, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("build context %s is not a directory", c.Build.Context)
	}
	info, err = os.Stat(c.Build.Dockerfile)
	if err != nil {
		return fmt.Errorf("build dockerfile %s: %w", c.Build.Dockerfile, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("build dockerfile %s is not a regular file", c.Build.Dockerfile)
	}
	return nil
}

// expandPath resolves ~/ against the user's home and relative paths against base.
func expandPath(path, base string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("path cannot be empty")
	}
	switch {
	case path == "~":
		path = paths.Home
	case strings.HasPrefix(path, "~/"):
		path = filepath.Join(paths.Home, path[2:])
	case strings.HasPrefix(path, "~"):
		return "", fmt.Errorf("only ~/ paths are supported: %s", path)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	return filepath.Clean(path), nil
}
