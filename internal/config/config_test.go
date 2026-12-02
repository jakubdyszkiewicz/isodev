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
  mode: replace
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
	if cfg.GitWorktree.Mode != GitWorktreeReplace {
		t.Fatalf("git_worktree.mode = %q", cfg.GitWorktree.Mode)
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
		"git_worktree:\n  mode: link\n",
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
	testutil.Config(t, `egress_proxy:
  enabled: true
  oauth:
    ai-gateway:
      hosts: [ai-gateway.example.com]
      issuer: https://login.example.com/oauth2/v2.0
      client_id: xyz
      audience: api://asdf
      scope: scope1 scope2
      redirect_url: http://localhost:9876/callback
      inject:
        remove: [X-Api-Key]
`)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	e := cfg.EgressProxy
	if !e.Enabled || e.Listen != DefaultEgressProxyListen || e.ContainerURL() != "http://host.docker.internal:9870" {
		t.Errorf("egress proxy = %+v, container URL %s", e, e.ContainerURL())
	}
	if inject := e.OAuth["ai-gateway"].Inject; inject.Header != "Authorization" || inject.Format != "Bearer {token}" {
		t.Errorf("inject defaults = %+v", inject)
	}

	testutil.Config(t, "egress_proxy:\n  api_keys:\n    opencode-go:\n      hosts: [opencode.ai]\n      replace:\n        - header: Authorization\n          format: Bearer {token}\n        - header: X-Api-Key\n")
	if cfg, err = Load(); err != nil {
		t.Fatal(err)
	}
	if replace := cfg.EgressProxy.APIKeys["opencode-go"].Replace; len(replace) != 2 || replace[0].Format != "Bearer {token}" || replace[1].Format != "{token}" {
		t.Errorf("api key replace = %+v", replace)
	}

	testutil.Config(t, "image: test:latest\n")
	if cfg, err = Load(); err != nil || cfg.EgressProxy.Enabled || cfg.EgressProxy.Listen != DefaultEgressProxyListen {
		t.Errorf("without the section: %+v, %v", cfg.EgressProxy, err)
	}
}

func TestLoadRejectsInvalidEgressProxy(t *testing.T) {
	service := func(lines ...string) string {
		fields := map[string]string{"hosts": "[gateway.example.com]", "issuer": "https://login.example.com", "client_id": "xyz", "redirect_url": "http://localhost:9876/callback"}
		order := []string{"hosts", "issuer", "client_id", "redirect_url"}
		for _, line := range lines {
			k, v, _ := strings.Cut(line, ": ")
			if _, known := fields[k]; !known {
				order = append(order, k)
			}
			fields[k] = v
		}
		out := "egress_proxy:\n  oauth:\n    svc:\n"
		for _, k := range order {
			out += "      " + k + ": " + fields[k] + "\n"
		}
		return out
	}
	for name, tc := range map[string]struct{ config, want string }{
		"listen name":      {"egress_proxy:\n  listen: localhost:9870\n", "listen"},
		"host gateway":     {"egress_proxy:\n  host_gateway: docker0\n", "host_gateway"},
		"listen no port":   {"egress_proxy:\n  listen: 127.0.0.1\n", "listen"},
		"service name":     {strings.Replace(service(), "svc:", "My_Service:", 1), "invalid service name"},
		"no hosts":         {service("hosts: []"), "at least one host"},
		"host with scheme": {service("hosts: [https://gateway.example.com]"), "host name"},
		"wildcard host":    {service(`hosts: ["*.example.com"]`), "host name"},
		"built-in host":    {service("hosts: [api.github.com]"), "built-in github service"},
		"http issuer":      {service("issuer: http://login.example.com"), "https URL"},
		"no client":        {service(`client_id: ""`), "client_id is required"},
		"remote redirect":  {service("redirect_url: http://example.com:9876/callback"), "redirect_url"},
		"redirect no port": {service("redirect_url: http://localhost/callback"), "redirect_url"},
		"format no token":  {service("inject: {format: Bearer}"), "{token}"},
		"bad header":       {service(`inject: {header: "X Bad"}`), "invalid header name"},
		"unknown field":    {service("client_secret: nope"), "client_secret"},
		"duplicate host":   {service() + "    other:\n      hosts: [gateway.example.com]\n      issuer: https://login.example.com\n      client_id: xyz\n      redirect_url: http://localhost:9877/callback\n", "already belongs to oauth.other"},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Config(t, tc.config)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}
