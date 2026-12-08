package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jakubdyszkiewicz/isodev/internal/paths"
	"github.com/jakubdyszkiewicz/isodev/internal/testutil"
)

func TestLoad(t *testing.T) {
	dir := testutil.Config(t, `image: test:latest
privileged: true
runtime: sysbox-runc
cap_add: [NET_ADMIN]
devices: [/dev/net/tun]
command: [sleep, infinity]
environment:
  HELLO: world
volumes:
  - type: bind
    source: ~/credentials
    target: /run/secrets/credentials/
    read_only: true
lifecycle:
  on_create:
    scripts:
      - file: ./create.sh
      - file: ~/second.sh
  on_exec:
    forward_env_vars: [TOKEN]
git_worktree:
  common_dir: inline
`)
	if err := os.WriteFile(filepath.Join(paths.Home, "credentials"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, script := range []string{filepath.Join(dir, "create.sh"), filepath.Join(paths.Home, "second.sh")} {
		if err := os.WriteFile(script, []byte("true\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := []Mount{{Type: "bind", Source: filepath.Join(paths.Home, "credentials"), Target: "/run/secrets/credentials", ReadOnly: true}}
	if cfg.GitWorktree.CommonDir != GitWorktreeInline {
		t.Fatalf("git_worktree.common_dir = %q", cfg.GitWorktree.CommonDir)
	}
	if cfg.Image != "test:latest" || !cfg.Privileged || cfg.Runtime != "sysbox-runc" || !reflect.DeepEqual(cfg.CapAdd, []string{"NET_ADMIN"}) || !reflect.DeepEqual(cfg.Devices, []string{"/dev/net/tun"}) || cfg.Environment["HELLO"] != "world" || !reflect.DeepEqual(cfg.Volumes, want) {
		t.Fatalf("unexpected configuration: %+v", cfg)
	}
	wantScripts := []Script{{File: filepath.Join(dir, "create.sh")}, {File: filepath.Join(paths.Home, "second.sh")}}
	if !reflect.DeepEqual(cfg.Lifecycle.OnCreate.Scripts, wantScripts) || cfg.Lifecycle.OnStart.Scripts != nil || !reflect.DeepEqual(cfg.Lifecycle.OnExec.ForwardEnvVars, []string{"TOKEN"}) {
		t.Fatalf("unexpected hooks: %+v", cfg.Lifecycle)
	}
}

func TestLoadDefaults(t *testing.T) {
	for _, content := range []string{"", "# comments only\n"} {
		testutil.Config(t, content)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("%q: %v", content, err)
		}
		if cfg.Image != DefaultImage || !reflect.DeepEqual(cfg.Command, []string{"sleep", "infinity"}) {
			t.Fatalf("%q: unexpected defaults: %+v", content, cfg)
		}
	}
	testutil.Home(t)
	if cfg, err := Load(); err != nil || cfg.Image != DefaultImage {
		t.Fatalf("missing file: %+v, %v", cfg, err)
	}
}

func TestLoadRejectsInvalidInput(t *testing.T) {
	dir := testutil.Config(t, "")
	path := filepath.Join(dir, "config.yaml")
	for _, content := range []string{
		"unknown_field: true\n",
		"volumes:\n  - type: bind\n    source: ~/missing\n    target: /secret\n",
		"volumes:\n  - type: bind\n    source: ~/\n    target: relative\n",
		"lifecycle:\n  on_create:\n    scripts:\n      - file: ./missing\n",
		"lifecycle:\n  on_start:\n    scripts:\n      - {}\n",
		"lifecycle:\n  on_start:\n    scripts:\n      - file: ./x\n        run: true\n",
		"command: []\n",
		"environment:\n  A=B: c\n",
		"lifecycle:\n  on_exec:\n    forward_env_vars: ['']\n",
		"image: a\n---\nimage: b\n",
		"git_worktree:\n  common_dir: link\n",
		"volumes:\n  - type: volume\n    source: ../escape\n    target: /data\n",
		"volumes:\n  - type: volume\n    target: /data\n  - type: volume\n    target: /data/\n",
		"volumes:\n  - type: tmpfs\n    target: /data\n",
		"cap_add: ['']\n",
		"devices: [dev/net/tun]\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(); err == nil {
			t.Errorf("accepted invalid config: %s", content)
		}
	}
}

func TestBuildPathsAndValidation(t *testing.T) {
	dir := testutil.Config(t, "image: example:latest\nbuild:\n  context: ./image\n  dockerfile: Containerfile\n")
	imageDir := filepath.Join(dir, "image")
	if err := os.Mkdir(imageDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(imageDir, "Containerfile"), []byte("FROM ubuntu:24.04\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Build.Context != imageDir || cfg.Build.Dockerfile != filepath.Join(imageDir, "Containerfile") {
		t.Fatalf("unexpected paths: %+v", cfg.Build)
	}
	if err := cfg.ValidateBuild(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ISODEV_IMAGE", "override:latest")
	if cfg, err = Load(); err != nil || cfg.Image != "override:latest" {
		t.Fatalf("image override not used: %q, %v", cfg.Image, err)
	}
	t.Setenv("ISODEV_IMAGE", "")
	for _, content := range []string{"build:\n  context: ./image\n", "image: test:latest\nbuild:\n  context: ./missing\n", "image: test:latest\nbuild:\n  context: ./image\n  dockerfile: missing\n", "image: test:latest\nbuild: {}\n"} {
		if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load()
		if err == nil {
			err = cfg.ValidateBuild()
		}
		if err == nil {
			t.Errorf("accepted invalid build: %s", content)
		}
	}
}

func TestLoadRejectsLegacyLifecycle(t *testing.T) {
	for content, want := range map[string]string{
		"lifecycle:\n  on_start:\n    file: start.sh\n":    "lifecycle.on_start lists its scripts under scripts",
		"lifecycle:\n  on_create:\n    - file: start.sh\n": "lifecycle.on_create lists its scripts under scripts",
		"on_exec:\n  forward_env_vars: [TOKEN]\n":          "on_exec belongs under lifecycle",
		"git_worktree:\n  mode: replace\n":                 "common_dir: inline",
		"git_worktree:\n  mode: mount-common-dir\n":        "common_dir: mount",
		"git_worktree:\n  mode: none\n":                    "common_dir: off",
		"git_worktree:\n  mode: other\n":                   "renamed to git_worktree.common_dir",
	} {
		dir := testutil.Config(t, content)
		if err := os.WriteFile(filepath.Join(dir, "start.sh"), []byte("true\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: expected %q, got %v", content, want, err)
		}
	}
}

func TestLoadVolumes(t *testing.T) {
	testutil.Config(t, "volumes:\n  - type: volume\n    target: /var/lib/docker/\n  - type: volume\n    source: go-build\n    target: /root/.cache/go-build\n")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := []Mount{{Type: MountVolume, Target: "/var/lib/docker"}, {Type: MountVolume, Source: "go-build", Target: "/root/.cache/go-build"}}
	if !reflect.DeepEqual(cfg.Volumes, want) {
		t.Fatalf("volumes = %+v", cfg.Volumes)
	}
}

func TestLoadEgressProxy(t *testing.T) {
	// As on a host without a Docker bridge, whatever this machine has.
	bridge := dockerBridgeAddress
	defer func() { dockerBridgeAddress = bridge }()
	dockerBridgeAddress = func() string { return "" }
	testutil.Config(t, `egress_proxy:
  enabled: true
  oauth:
    - name: ai-gateway
      hosts: [ai-gateway.example.com]
      login:
        issuer: https://login.example.com/oauth2/v2.0
        client_id: xyz
        audience: api://asdf
        scope: scope1 scope2
        redirect_url: http://localhost:9876/callback
      modify_headers:
        set:
          - name: Authorization
            value: "Bearer {token}"
        remove: [X-Api-Key]
  api_keys:
    - name: opencode-go
      hosts: [opencode.ai]
      modify_headers:
        replace:
          - name: Authorization
            value: "Bearer {token}"
          - name: X-Api-Key
            value: "{token}"
  credential_helpers:
    - name: codeartifact
      command: [aws, codeartifact, get-authorization-token]
`)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	e := cfg.EgressProxy
	if !e.Enabled || e.Listen != DefaultEgressProxyListen || e.ContainerURL() != "http://host.docker.internal:9870" {
		t.Errorf("egress proxy = %+v, container URL %s", e, e.ContainerURL())
	}
	gateway, ok := e.OAuthService("ai-gateway")
	if m := gateway.ModifyHeaders; !ok || gateway.Login.ClientID != "xyz" || len(m.Set) != 1 || m.Set[0].Name != "Authorization" || len(m.Remove) != 1 {
		t.Errorf("oauth service = %+v", gateway)
	}
	key, ok := e.APIKey("opencode-go")
	if m := key.ModifyHeaders; !ok || len(m.Replace) != 2 || m.Replace[1].Name != "X-Api-Key" || len(m.Set) != 0 {
		t.Errorf("api key = %+v", key)
	}
	if helper, ok := e.CredentialHelper("codeartifact"); !ok || helper.Approval != ApprovalPrompt {
		t.Errorf("credential helper = %+v", helper)
	}
	if _, ok := e.APIKey("missing"); ok {
		t.Error("found an API key service that isn't configured")
	}

	testutil.Config(t, "image: test:latest\n")
	if cfg, err = Load(); err != nil || cfg.EgressProxy.Enabled || cfg.EgressProxy.Listen != DefaultEgressProxyListen {
		t.Errorf("without the section: %+v, %v", cfg.EgressProxy, err)
	}
}

// On a Linux host with a Docker bridge, the proxy listens there by default,
// because containers can't reach the host's loopback.
func TestLoadEgressProxyListensOnDockerBridge(t *testing.T) {
	old := dockerBridgeAddress
	defer func() { dockerBridgeAddress = old }()
	dockerBridgeAddress = func() string { return "172.17.0.1" }

	testutil.Config(t, "egress_proxy:\n  enabled: true\n")
	cfg, err := Load()
	if err != nil || cfg.EgressProxy.Listen != "172.17.0.1:9870" || cfg.EgressProxy.ContainerURL() != "http://host.docker.internal:9870" {
		t.Errorf("listen = %q, %v", cfg.EgressProxy.Listen, err)
	}
	testutil.Config(t, "egress_proxy:\n  listen: 127.0.0.1:9000\n")
	if cfg, err = Load(); err != nil || cfg.EgressProxy.Listen != "127.0.0.1:9000" {
		t.Errorf("an explicit listen was replaced: %q, %v", cfg.EgressProxy.Listen, err)
	}
	// Without a bridge, such as on macOS, the default is the loopback.
	dockerBridgeAddress = func() string { return "" }
	testutil.Config(t, "egress_proxy:\n  enabled: true\n")
	if cfg, err = Load(); err != nil || cfg.EgressProxy.Listen != DefaultEgressProxyListen {
		t.Errorf("listen without a bridge = %q, %v", cfg.EgressProxy.Listen, err)
	}
}

func TestLoadRejectsInvalidEgressProxy(t *testing.T) {
	const headers = "      modify_headers: {set: [{name: Authorization, value: \"Bearer {token}\"}]}\n"
	// oauth builds one service, with the given replacements for its lines.
	oauth := func(name string, changes map[string]string) string {
		lines := map[string]string{
			"hosts":          "      hosts: [gateway.example.com]\n",
			"login":          "      login: {issuer: \"https://login.example.com\", client_id: xyz, redirect_url: \"http://localhost:9876/callback\"}\n",
			"modify_headers": headers,
		}
		out := "    - name: " + name + "\n"
		for _, k := range []string{"hosts", "login", "modify_headers"} {
			if v, ok := changes[k]; ok {
				if v != "" {
					out += "      " + v + "\n"
				}
				continue
			}
			out += lines[k]
		}
		return out + changes["extra"]
	}
	one := func(changes map[string]string) string { return "egress_proxy:\n  oauth:\n" + oauth("svc", changes) }
	login := func(fields string) map[string]string { return map[string]string{"login": "login: {" + fields + "}"} }
	modify := func(rules string) map[string]string {
		return map[string]string{"modify_headers": "modify_headers: " + rules}
	}
	apiKey := func(body string) string { return "egress_proxy:\n  api_keys:\n    - name: x\n" + body }
	helper := func(body string) string { return "egress_proxy:\n  credential_helpers:\n    - " + body }
	for name, tc := range map[string]struct{ config, want string }{
		"listen name":    {"egress_proxy:\n  listen: localhost:9870\n", "listen"},
		"host gateway":   {"egress_proxy:\n  host_gateway: 172.17.0.1\n", "host_gateway"},
		"listen no port": {"egress_proxy:\n  listen: 127.0.0.1\n", "listen"},

		"old map form":     {"egress_proxy:\n  oauth:\n    svc:\n      hosts: [gateway.example.com]\n", "cannot unmarshal"},
		"no name":          {"egress_proxy:\n  oauth:\n    - hosts: [gateway.example.com]\n", "oauth[0].name is required"},
		"bad name":         {"egress_proxy:\n  oauth:\n" + oauth("My_Service", nil), "invalid name"},
		"duplicate name":   {"egress_proxy:\n  oauth:\n" + oauth("svc", nil) + oauth("svc", map[string]string{"hosts": "hosts: [other.example.com]"}), `"svc" is used twice`},
		"no hosts":         {one(map[string]string{"hosts": "hosts: []"}), "at least one host"},
		"host with scheme": {one(map[string]string{"hosts": "hosts: [https://gateway.example.com]"}), "host name"},
		"wildcard host":    {one(map[string]string{"hosts": `hosts: ["*.example.com"]`}), "host name"},
		"built-in host":    {one(map[string]string{"hosts": "hosts: [api.github.com]"}), "built-in github service"},
		"duplicate host":   {"egress_proxy:\n  oauth:\n" + oauth("svc", nil) + oauth("other", nil), "already belongs to oauth.svc"},
		"http issuer":      {one(login(`issuer: "http://login.example.com", client_id: xyz, redirect_url: "http://localhost:9876/callback"`)), "https URL"},
		"no client":        {one(login(`issuer: "https://login.example.com", redirect_url: "http://localhost:9876/callback"`)), "login.client_id is required"},
		"remote redirect":  {one(login(`issuer: "https://login.example.com", client_id: xyz, redirect_url: "http://example.com:9876/callback"`)), "login.redirect_url"},
		"redirect no port": {one(login(`issuer: "https://login.example.com", client_id: xyz, redirect_url: "http://localhost/callback"`)), "login.redirect_url"},
		"client secret":    {one(login(`issuer: "https://login.example.com", client_id: xyz, client_secret: nope`)), "client_secret"},
		"flat login":       {one(map[string]string{"login": "issuer: https://login.example.com"}), "issuer"},
		"old inject":       {one(map[string]string{"modify_headers": "inject: {header: Authorization}"}), "inject"},
		"no headers":       {one(modify("{remove: [X-Api-Key]}")), "at least one header under set or replace"},
		"value no token":   {one(modify("{set: [{name: Authorization, value: Bearer}]}")), "{token}"},
		"old header key":   {one(modify(`{set: [{header: Authorization, value: "{token}"}]}`)), "header"},
		"bad header":       {one(modify(`{set: [{name: "X Bad", value: "{token}"}]}`)), "invalid header name"},
		"header twice":     {one(modify(`{set: [{name: Authorization, value: "{token}"}], replace: [{name: authorization, value: "{token}"}]}`)), "already listed under set"},
		"set and remove":   {one(modify(`{set: [{name: X-Api-Key, value: "{token}"}], remove: [X-Api-Key]}`)), "already listed under set"},

		"api key no hosts":   {apiKey(headers), "at least one host"},
		"api key no headers": {apiKey("      hosts: [api.example.com]\n"), "at least one header under set or replace"},
		"api key built-in":   {apiKey("      hosts: [api.anthropic.com]\n" + headers), "built-in claude service"},
		"api key openai":     {apiKey("      hosts: [api.openai.com]\n" + headers), "built-in codex service"},
		"api key oauth host": {"egress_proxy:\n  oauth:\n" + oauth("svc", nil) + "  api_keys:\n    - name: x\n      hosts: [gateway.example.com]\n" + headers, "already belongs to oauth.svc"},
		"api key twice":      {apiKey("      hosts: [api.example.com]\n      modify_headers: {replace: [{name: X-Api-Key, value: \"{token}\"}, {name: x-api-key, value: \"{token}\"}]}\n"), "already listed under replace"},
		"api key no value":   {apiKey("      hosts: [api.example.com]\n      modify_headers: {replace: [{name: Authorization}]}\n"), "{token}"},
		"api key same name":  {apiKey("      hosts: [a.example.com]\n"+headers) + "    - name: x\n      hosts: [b.example.com]\n" + headers, `"x" is used twice`},

		"helper no name":    {helper("command: [aws]\n"), "credential_helpers[0].name is required"},
		"helper no command": {helper("name: x\n"), "command is required"},
		"helper approval":   {helper("name: x\n      command: [aws]\n      approval: never\n"), "unknown mode"},
		"helper cache":      {helper("name: x\n      command: [aws]\n      cache: soon\n"), "duration"},
		"helper name":       {helper("name: Bad_Name\n      command: [aws]\n"), "invalid name"},
		"helper twice":      {helper("name: x\n      command: [aws]\n    - name: x\n      command: [aws]\n"), `"x" is used twice`},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Config(t, tc.config)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to mention %q\n%s", err, tc.want, tc.config)
			}
		})
	}
}
