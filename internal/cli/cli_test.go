package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/jakubdyszkiewicz/isodev/internal/config"
	"github.com/jakubdyszkiewicz/isodev/internal/container"
	"github.com/jakubdyszkiewicz/isodev/internal/fsutil"
	"github.com/jakubdyszkiewicz/isodev/internal/paths"
	"github.com/jakubdyszkiewicz/isodev/internal/testutil"
)

// writeRecord stores a workspace record as if the container had been created.
func writeRecord(t *testing.T, r container.Record) {
	t.Helper()
	path := filepath.Join(paths.StateDir(), "workspaces", container.Name(r.Cwd)+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := fsutil.WriteJSON(path, r); err != nil {
		t.Fatal(err)
	}
}

func TestDryRunExecForwardsArguments(t *testing.T) {
	testutil.Home(t)
	workspace := t.TempDir()
	writeRecord(t, container.Record{Cwd: workspace, Container: "worker"})
	var out bytes.Buffer
	cmd := NewRootCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--dry-run", "exec", "--workspace", workspace, "printf", "%s", "hello world", "--version"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "worker setsid") || !strings.Contains(out.String(), "printf %s 'hello world' --version") {
		t.Fatalf("unexpected preview: %s", out.String())
	}
}

func TestDryRunShowsImageBuild(t *testing.T) {
	dir := testutil.Config(t, "image: example:latest\nbuild:\n  context: ./image\n")
	imageDir := filepath.Join(dir, "image")
	if err := os.Mkdir(imageDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(imageDir, "Dockerfile"), []byte("FROM ubuntu:24.04\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	cmd := NewRootCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--dry-run", "up", "--workspace", t.TempDir()})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "docker build --tag example:latest --file ") {
		t.Fatalf("missing build preview: %s", out.String())
	}
}

func TestDryRunRejectsEmptyWorkdir(t *testing.T) {
	cmd := NewRootCommand()
	cmd.SetArgs([]string{"--dry-run", "up", "--workspace", ""})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected empty workdir error")
	}
}

func TestDryRunUpDefaultsToCurrentDirectory(t *testing.T) {
	testutil.Config(t, "image: ubuntu:24.04\n")
	var out bytes.Buffer
	cmd := NewRootCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--dry-run", "up"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "docker run") {
		t.Fatalf("unexpected preview: %s", out.String())
	}
}

func TestDryRunPaseoSetupWithoutBranch(t *testing.T) {
	testutil.Config(t, "image: ubuntu:24.04\ngit_worktree:\n  common_dir: inline\n")
	repo, work := newWorktree(t)
	t.Setenv("PASEO_WORKTREE_PATH", work)
	t.Setenv("PASEO_SOURCE_CHECKOUT_PATH", repo)
	t.Setenv("PASEO_BRANCH_NAME", "")
	var out bytes.Buffer
	cmd := NewRootCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--dry-run", "int", "paseo", "setup"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "<current-branch>") {
		t.Fatalf("missing inferred branch: %s", out.String())
	}
}

func TestIntegrationAliasesDryRun(t *testing.T) {
	for _, args := range [][]string{
		{"--dry-run", "integration", "git-worktree", "inline", "--worktree-path", "/worktree", "--source-path", "/source"},
		{"--dry-run", "int", "git-worktree", "inline", "--worktree-path", "/worktree", "--source-path", "/source"},
	} {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(out.String(), "git clone") {
			t.Fatalf("%v: %s", args, out.String())
		}
	}
}

func TestIntegrationShownAndOldPathsRejected(t *testing.T) {
	var out bytes.Buffer
	cmd := NewRootCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--help"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "integration") {
		t.Fatalf("missing integration: %s", out.String())
	}
	if strings.Contains(out.String(), "  git-worktree ") || strings.Contains(out.String(), "  paseo ") {
		t.Fatalf("top-level integration commands visible: %s", out.String())
	}
}

func TestOldCommandPathsRejected(t *testing.T) {
	for _, name := range []string{"paseo", "git-worktree"} {
		cmd := NewRootCommand()
		cmd.SetArgs([]string{name, "unknown"})
		if err := cmd.Execute(); err == nil {
			t.Errorf("old command %s should fail", name)
		}
	}
}

func TestDownEmptyWorkdirRejected(t *testing.T) {
	for _, args := range [][]string{{"down", "--workspace", ""}, {"--dry-run", "down", "--workspace", ""}} {
		cmd := NewRootCommand()
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil {
			t.Errorf("expected error for %v", args)
		}
	}
}

func TestDryRunRecreateBuildsBeforeRemoval(t *testing.T) {
	dir := testutil.Config(t, "image: example:latest\nbuild:\n  context: ./image\n")
	imageDir := filepath.Join(dir, "image")
	if err := os.Mkdir(imageDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(imageDir, "Dockerfile"), []byte("FROM ubuntu:24.04\n"), 0600); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	writeRecord(t, container.Record{Cwd: workspace, Container: "existing", Network: "existing-net", WorkspaceFolder: workspace, MatchWorkspacePath: true})
	var out bytes.Buffer
	cmd := NewRootCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--dry-run", "up", "--recreate", "--workspace", workspace})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	build, remove, create := strings.Index(text, "docker build"), strings.Index(text, "docker stop existing"), strings.Index(text, "docker run")
	if build < 0 || remove < build || create < remove || !strings.Contains(text, "--workdir "+workspace) {
		t.Fatalf("unexpected recreate preview: %s", text)
	}
	if _, err := container.Lookup(workspace); err != nil {
		t.Fatalf("preview removed record: %v", err)
	}
}

func TestConfigShow(t *testing.T) {
	dir := testutil.Config(t, "privileged: true\nenvironment:\n  HELLO: world\n")
	path := filepath.Join(dir, "config.yaml")
	for _, tc := range []struct {
		name    string
		args    []string
		missing bool
		image   string
	}{
		{name: "defaults", args: []string{"config", "show"}, missing: true},
		{name: "partial JSON and image override", args: []string{"config", "show", "-o", "json"}, image: "custom:latest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.missing {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte("privileged: true\nenvironment:\n  HELLO: world\n"), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ISODEV_IMAGE", tc.image)
			cmd := NewRootCommand()
			var output bytes.Buffer
			cmd.SetOut(&output)
			cmd.SetArgs(tc.args)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			var got config.Config
			if err := yaml.Unmarshal(output.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			wantImage := config.DefaultImage
			if tc.image != "" {
				wantImage = tc.image
			}
			if got.Image != wantImage || !reflect.DeepEqual(got.Command, []string{"sleep", "infinity"}) || got.Privileged != !tc.missing {
				t.Fatalf("unexpected configuration: %+v", got)
			}
			if !tc.missing && got.Environment["HELLO"] != "world" {
				t.Fatalf("missing environment: %+v", got)
			}
		})
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{{"up", "--bogus"}, {"ls", "extra"}, {"-o", "yaml", "ls"}} {
		cmd := NewRootCommand()
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		err := cmd.Execute()
		var usage usageError
		if !errors.As(err, &usage) || !strings.HasSuffix(err.Error(), "--help'.") {
			t.Errorf("%v: expected a usage error pointing to --help, got %v", args, err)
		}
	}
}

// runCLI runs a command with stdin and returns its standard output.
func runCLI(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd := NewRootCommand()
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestEgressProxySecrets(t *testing.T) {
	testutil.Config(t, `egress_proxy:
  oauth:
    - name: gateway
      hosts: [gateway.example.com]
      login:
        issuer: https://login.example.com
        client_id: xyz
        redirect_url: http://localhost:9876/callback
      modify_headers:
        set:
          - name: Authorization
            value: "Bearer {token}"
  api_keys:
    - name: opencode-go
      hosts: [opencode.ai]
      modify_headers:
        replace:
          - name: Authorization
            value: "Bearer {token}"
          - name: X-Api-Key
            value: "{token}"
`)
	secretFile := func(name string) string { return filepath.Join(paths.SecretsDir(), name) }

	// Tokens come from standard input and are stored without the newline.
	if _, err := runCLI(t, "ghp_token\n", "egress-proxy", "github", "set", "token"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(secretFile("github-token")); err != nil || string(data) != "ghp_token" {
		t.Fatalf("stored token = %q, %v", data, err)
	}
	if info, _ := os.Stat(secretFile("github-token")); info.Mode().Perm() != 0600 {
		t.Errorf("token file mode = %o", info.Mode().Perm())
	}
	for _, input := range []string{"", "two tokens"} {
		if _, err := runCLI(t, input, "egress-proxy", "claude", "set", "oauth-token"); err == nil {
			t.Errorf("set accepted %q", input)
		}
	}
	if out, err := runCLI(t, "", "egress-proxy", "github", "delete", "token"); err != nil || !strings.Contains(out, "Deleted") {
		t.Fatalf("delete token: %q, %v", out, err)
	}
	if _, err := os.Stat(secretFile("github-token")); !os.IsNotExist(err) {
		t.Error("the token file still exists")
	}
	if _, err := runCLI(t, "", "egress-proxy", "github", "status"); err == nil || !strings.Contains(err.Error(), "github set token") {
		t.Errorf("status without a token: %v", err)
	}

	// Codex: an API key is stored and reported; nothing stored is an error.
	if _, err := runCLI(t, "", "egress-proxy", "codex", "status"); err == nil || !strings.Contains(err.Error(), "oauth-login") {
		t.Errorf("codex status with nothing stored: %v", err)
	}
	if _, err := runCLI(t, "sk-openai\n", "egress-proxy", "codex", "set", "api-key"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(secretFile("codex-api-key")); string(data) != "sk-openai" {
		t.Errorf("stored OpenAI key = %q", data)
	}
	if out, err := runCLI(t, "", "egress-proxy", "codex", "status"); err != nil || !strings.Contains(out, "Codex login  Not stored") || !strings.Contains(out, "OpenAI API key  Stored") {
		t.Errorf("codex status: %q, %v", out, err)
	}
	if _, err := runCLI(t, "", "egress-proxy", "codex", "delete", "api-key"); err != nil {
		t.Fatal(err)
	}

	// api_keys services are set by name, and only if configured.
	if _, err := runCLI(t, "key\n", "egress-proxy", "api-key", "set", "missing"); err == nil {
		t.Error("api-key set accepted an unknown service")
	}
	if out, err := runCLI(t, "", "egress-proxy", "api-key", "status"); err != nil || !strings.Contains(out, "opencode-go  Not stored") {
		t.Errorf("api-key status: %q, %v", out, err)
	}
	if _, err := runCLI(t, "go-key\n", "egress-proxy", "api-key", "set", "opencode-go"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(secretFile("api-key-opencode-go")); string(data) != "go-key" {
		t.Errorf("stored api key = %q", data)
	}
	if out, err := runCLI(t, "", "egress-proxy", "api-key", "status"); err != nil || !strings.Contains(out, "opencode-go  Stored") {
		t.Errorf("api-key status: %q, %v", out, err)
	}
	if _, err := runCLI(t, "", "egress-proxy", "api-key", "delete", "opencode-go"); err != nil {
		t.Fatal(err)
	}

	// The exported certificate is public and limited to the proxied hosts.
	out, err := runCLI(t, "", "egress-proxy", "ca", "export")
	if err != nil || !strings.HasPrefix(out, "-----BEGIN CERTIFICATE-----") || strings.Contains(out, "PRIVATE KEY") {
		t.Fatalf("ca export: %q, %v", out, err)
	}
	if again, _ := runCLI(t, "", "egress-proxy", "ca", "export"); again != out {
		t.Error("ca export created a second CA")
	}
	rotated, err := runCLI(t, "", "egress-proxy", "ca", "rotate")
	if err != nil || !strings.Contains(rotated, "gateway.example.com") || !strings.Contains(rotated, "api.github.com") {
		t.Fatalf("ca rotate: %q, %v", rotated, err)
	}
	if again, _ := runCLI(t, "", "egress-proxy", "ca", "export"); again == out {
		t.Error("ca rotate kept the CA")
	}

	out, err = runCLI(t, "", "egress-proxy", "oauth", "status")
	if err != nil || !strings.Contains(out, "gateway  Not logged in") {
		t.Fatalf("oauth status: %q, %v", out, err)
	}
	if _, err := runCLI(t, "", "egress-proxy", "oauth", "login", "missing"); err == nil {
		t.Error("login accepted an unknown service")
	}
}

func TestEgressProxySSHKey(t *testing.T) {
	testutil.Home(t)
	path := filepath.Join(t.TempDir(), "id_ed25519")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "test", "-f", path).CombinedOutput(); err != nil {
		t.Skipf("ssh-keygen: %v\n%s", err, out)
	}
	public, err := os.ReadFile(path + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join(strings.Fields(string(public))[:2], " ")
	if out, err := runCLI(t, "", "egress-proxy", "ssh", "import-key", path); err != nil || !strings.Contains(out, want) {
		t.Fatalf("import-key: %q, %v", out, err)
	}
	if out, err := runCLI(t, "", "egress-proxy", "ssh", "status"); err != nil || strings.TrimSpace(out) != want {
		t.Fatalf("status = %q, %v; want %q", out, err, want)
	}
	if _, err := runCLI(t, "", "egress-proxy", "ssh", "delete-key"); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t, "", "egress-proxy", "ssh", "status"); err == nil {
		t.Error("status succeeded after delete-key")
	}
}

func TestEgressProxyInstallPreview(t *testing.T) {
	testutil.Home(t)
	out, err := runCLI(t, "", "--dry-run", "egress-proxy", "install")
	if err != nil || !strings.Contains(out, "egress-proxy") || !strings.Contains(out, "serve") {
		t.Fatalf("install preview: %q, %v", out, err)
	}
	if entries, _ := os.ReadDir(paths.Home); len(entries) != 0 {
		t.Errorf("the preview wrote files: %v", entries)
	}
}

// The Claude token is never sent anywhere by isodev: status only reports
// that it is stored.
func TestEgressProxyClaudeStatusIsLocal(t *testing.T) {
	testutil.Home(t)
	if _, err := runCLI(t, "", "egress-proxy", "claude", "status"); err == nil {
		t.Fatal("status succeeded without a token")
	}
	if _, err := runCLI(t, "sk-ant-api-test\n", "egress-proxy", "claude", "set", "api-key"); err != nil {
		t.Fatal(err)
	}
	// With no network access to rely on, this only passes if nothing is sent.
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	out, err := runCLI(t, "", "egress-proxy", "claude", "status")
	if err != nil || !strings.Contains(out, "Claude OAuth token  Not stored") || !strings.Contains(out, "Claude API key  Stored") || !strings.Contains(out, "not checked") {
		t.Fatalf("status: %q, %v", out, err)
	}
	if _, err := runCLI(t, "", "egress-proxy", "claude", "delete", "api-key"); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t, "", "egress-proxy", "claude", "status"); err == nil {
		t.Fatal("status succeeded after the only credential was deleted")
	}
}
