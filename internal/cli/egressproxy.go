package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"
	"golang.org/x/term"

	"github.com/jakubdyszkiewicz/isodev/internal/config"
	"github.com/jakubdyszkiewicz/isodev/internal/container"
	"github.com/jakubdyszkiewicz/isodev/internal/egressproxy"
	"github.com/jakubdyszkiewicz/isodev/internal/secrets"
)

func newEgressProxyCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "egress-proxy", Short: "Add credentials to requests from containers, on the host", Long: egressProxyLong}
	cmd.AddCommand(newEgressServeCommand())
	cmd.AddCommand(newEgressInstallCommands()...)
	cmd.AddCommand(
		newGitHubCommand(), newClaudeCommand(), newCodexCommand(), newAPIKeyCommand(),
		newOAuthCommand(), newSSHCommand(), newCredentialHelperCommand(), newCACommand(), newAuthCommand(),
	)
	return cmd
}

func newEgressServeCommand() *cobra.Command {
	return &cobra.Command{Use: "serve", Short: "Run the egress proxy", Long: egressServeLong, Args: cobra.NoArgs, Annotations: streams, RunE: action(func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		store := secrets.Open()
		logger := log.New(cmd.ErrOrStderr(), "", log.LstdFlags)
		ca, err := egressproxy.EnsureCA(store, cfg.EgressProxy)
		if err != nil {
			return err
		}
		if missing := ca.Uncovered(cfg.EgressProxy); len(missing) > 0 {
			logger.Printf("WARNING: the CA doesn't cover %s; requests to them fail until you run `isodev egress-proxy ca rotate`", strings.Join(missing, ", "))
		}
		server := egressproxy.New(cfg.EgressProxy, store)
		server.Logf = logger.Printf
		server.Workspace = func(name string) string {
			cwd, _ := container.WorkspaceOf(name)
			return cwd
		}
		for _, helper := range cfg.EgressProxy.CredentialHelpers {
			if helper.Approval == config.ApprovalPrompt && runtime.GOOS != "darwin" {
				logger.Printf("WARNING: credential helper %s needs approval in a dialog, which only macOS has; its requests are refused until you set approval: always", helper.Name)
			}
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if host, _, _ := net.SplitHostPort(cfg.EgressProxy.Listen); runtime.GOOS == "linux" && net.ParseIP(host).IsLoopback() {
			logger.Printf("WARNING: listening on %s, which containers usually can't reach on Linux; set egress_proxy.listen to the address of the Docker bridge, usually 172.17.0.1:9870", cfg.EgressProxy.Listen)
		}
		logger.Printf("isodev egress proxy listening on %s; containers use %s; secrets are in %s", cfg.EgressProxy.Listen, cfg.EgressProxy.ContainerURL(), store.Location())
		return server.ListenAndServe(ctx)
	}, nil)}
}

func newEgressInstallCommands() []*cobra.Command {
	daemon := func() (egressproxy.Daemon, error) {
		exe, err := os.Executable()
		if err != nil {
			return egressproxy.Daemon{}, err
		}
		return egressproxy.NewDaemon(exe)
	}
	install := &cobra.Command{Use: "install", Short: "Start the egress proxy when you log in", Long: egressInstallLong, Args: cobra.NoArgs, RunE: action(func(cmd *cobra.Command, args []string) error {
		d, err := daemon()
		if err != nil {
			return err
		}
		if _, err := config.Load(); err != nil {
			return err // The service would only fail the same way.
		}
		if err := d.Install(); err != nil {
			return err
		}
		return output(cmd, map[string]any{"installed": true, "path": d.File, "log": d.Log}, func() {
			printStatus(cmd.OutOrStdout(), "Egress proxy", "service", "Installed in "+d.File)
			fmt.Fprintf(cmd.OutOrStdout(), "Logs: %s\n", d.Log)
		})
	}, func(cmd *cobra.Command, args []string) error {
		d, err := daemon()
		if err != nil {
			return err
		}
		d.PreviewInstall(cmd.OutOrStdout())
		return nil
	})}
	uninstall := &cobra.Command{Use: "uninstall", Short: "Stop the egress proxy and no longer start it when you log in", Long: egressUninstallLong, Args: cobra.NoArgs, RunE: action(func(cmd *cobra.Command, args []string) error {
		d, err := daemon()
		if err != nil {
			return err
		}
		removed, err := d.Uninstall()
		if err != nil {
			return err
		}
		return output(cmd, map[string]any{"removed": removed, "path": d.File}, func() {
			if removed {
				printStatus(cmd.OutOrStdout(), "Egress proxy", "service", "Removed")
			} else {
				warn(cmd, "The egress proxy service is not installed")
			}
		})
	}, func(cmd *cobra.Command, args []string) error {
		d, err := daemon()
		if err != nil {
			return err
		}
		d.PreviewUninstall(cmd.OutOrStdout())
		return nil
	})}
	return []*cobra.Command{install, uninstall}
}

// readSecret reads a secret from standard input. On a terminal it prompts and
// doesn't echo; otherwise it reads everything, for pipes and redirects.
func readSecret(cmd *cobra.Command, prompt string) ([]byte, error) {
	in := cmd.InOrStdin()
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(cmd.ErrOrStderr(), prompt)
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(cmd.ErrOrStderr())
		return b, err
	}
	return io.ReadAll(io.LimitReader(in, 1<<20))
}

// deleteSecret removes a secret and reports whether it existed.
func deleteSecret(cmd *cobra.Command, name, what string) error {
	store := secrets.Open()
	err := store.Delete(name)
	if err != nil && !errors.Is(err, secrets.ErrNotFound) {
		return err
	}
	deleted := err == nil
	return output(cmd, map[string]any{"deleted": deleted}, func() {
		if deleted {
			printStatus(cmd.OutOrStdout(), what, "", "Deleted from "+store.Location())
		} else {
			warn(cmd, "No %s is stored", lowerFirst(what))
		}
	})
}

// reportStatus prints the result of checking a credential and fails if the
// service refused it, so scripts can test the exit status.
func reportStatus(cmd *cobra.Command, what string, st egressproxy.Status) error {
	err := output(cmd, st, func() {
		state := "Valid"
		if !st.Valid {
			state = "Refused"
		}
		printStatus(cmd.OutOrStdout(), what, "", state+": "+st.Detail)
		if st.Expires != "" {
			fmt.Fprintf(cmd.OutOrStdout(), "Expires: %s\n", st.Expires)
		}
	})
	if err == nil && !st.Valid {
		err = fmt.Errorf("the %s was refused", lowerFirst(what))
	}
	return err
}

func statusContext(cmd *cobra.Command) (context.Context, context.CancelFunc) {
	return context.WithTimeout(cmd.Context(), time.Minute)
}

// credential is one stored credential of a service, as the `set` and
// `delete` commands name it.
type credential struct {
	// kind is the subcommand, such as "api-key".
	kind string
	// what names it in messages, such as "Claude API key".
	what string
	// secret is its name in the secret store.
	secret string
	// source says where to get it, for the help of `set`.
	source string
}

func lowerFirst(s string) string { return strings.ToLower(s[:1]) + s[1:] }

// storeToken reads one token from standard input and stores it.
func storeToken(cmd *cobra.Command, what, secret string) error {
	raw, err := readSecret(cmd, "Paste the "+what+": ")
	if err != nil {
		return err
	}
	token := strings.TrimSpace(string(raw))
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return fmt.Errorf("expected one %s on standard input", what)
	}
	store := secrets.Open()
	if err := store.Set(secret, []byte(token)); err != nil {
		return err
	}
	return output(cmd, map[string]any{"stored": true}, func() {
		printStatus(cmd.OutOrStdout(), what, "", "Stored in "+store.Location())
	})
}

const setInputLong = "On a terminal, paste it at the prompt, where it isn't shown; otherwise pipe it in. Don't pass it as an argument: arguments are visible to other processes and end up in shell history."

// newSetCommand returns `SERVICE set KIND` for the service's credentials
// that are entered as one token.
func newSetCommand(service string, creds ...credential) *cobra.Command {
	cmd := &cobra.Command{Use: "set", Short: "Store a credential read from standard input"}
	for _, c := range creds {
		path := "isodev egress-proxy " + service + " set " + c.kind
		cmd.AddCommand(&cobra.Command{Use: c.kind, Short: "Store the " + c.what + " read from standard input", Args: cobra.NoArgs,
			Long:    paragraphs("Read the "+c.what+" from standard input and store it, replacing an earlier one. "+c.source, setInputLong),
			Example: "  " + path + "\n  pbpaste | " + path,
			RunE:    action(func(cmd *cobra.Command, args []string) error { return storeToken(cmd, c.what, c.secret) }, nil)})
	}
	return cmd
}

// newDeleteCommand returns `SERVICE delete KIND` for the service's credentials.
func newDeleteCommand(creds ...credential) *cobra.Command {
	cmd := &cobra.Command{Use: "delete", Short: "Delete a stored credential"}
	for _, c := range creds {
		cmd.AddCommand(&cobra.Command{Use: c.kind, Short: "Delete the stored " + c.what, Args: cobra.NoArgs, RunE: action(func(cmd *cobra.Command, args []string) error {
			return deleteSecret(cmd, c.secret, c.what)
		}, nil)})
	}
	return cmd
}

// stored reports which of the credentials are in the store.
func stored(store secrets.Store, creds ...credential) (map[string]bool, error) {
	out := map[string]bool{}
	for _, c := range creds {
		_, err := store.Get(c.secret)
		if err != nil && !errors.Is(err, secrets.ErrNotFound) {
			return nil, err
		}
		out[c.kind] = err == nil
	}
	return out, nil
}

func newGitHubCommand() *cobra.Command {
	token := credential{kind: "token", what: "GitHub token", secret: egressproxy.SecretGitHubToken,
		source: "Use a fine-grained personal access token limited to the repositories and permissions the containers need."}
	status := &cobra.Command{Use: "status", Short: "Check the stored GitHub token with GitHub", Args: cobra.NoArgs,
		Long: "Send a request to GitHub with the stored token, directly and not through the proxy, and report who it belongs to. The command fails if no token is stored or the token is refused.",
		RunE: action(func(cmd *cobra.Command, args []string) error {
			value, err := secrets.Open().Get(token.secret)
			if errors.Is(err, secrets.ErrNotFound) {
				return errors.New("no GitHub token is stored; store one with: isodev egress-proxy github set token")
			}
			if err != nil {
				return err
			}
			ctx, cancel := statusContext(cmd)
			defer cancel()
			st, err := egressproxy.CheckGitHub(ctx, string(value))
			if err != nil {
				return err
			}
			return reportStatus(cmd, token.what, st)
		}, nil)}
	cmd := &cobra.Command{Use: "github", Short: "The GitHub token for `gh` and Git over HTTPS", Long: egressGitHubLong}
	cmd.AddCommand(newSetCommand("github", token), newDeleteCommand(token), status)
	return cmd
}

func newClaudeCommand() *cobra.Command {
	creds := []credential{
		{kind: "oauth-token", what: "Claude OAuth token", secret: egressproxy.SecretClaudeOAuthToken,
			source: "Get it from `claude setup-token` on the host; it uses your Claude subscription. In containers, set `CLAUDE_CODE_OAUTH_TOKEN` to any placeholder value."},
		{kind: "api-key", what: "Claude API key", secret: egressproxy.SecretClaudeAPIKey,
			source: "Create it in the Claude Console. In containers, set `ANTHROPIC_API_KEY` to any placeholder value."},
	}
	status := &cobra.Command{Use: "status", Short: "Show which Claude credentials are stored", Long: egressClaudeStatusLong, Args: cobra.NoArgs,
		RunE: action(func(cmd *cobra.Command, args []string) error {
			store := secrets.Open()
			have, err := stored(store, creds...)
			if err != nil {
				return err
			}
			if err := output(cmd, map[string]any{"oauth_token": have["oauth-token"], "api_key": have["api-key"]}, func() {
				for _, c := range creds {
					state := "Not stored"
					if have[c.kind] {
						state = "Stored in " + store.Location() + "; not checked with Claude"
					}
					printStatus(cmd.OutOrStdout(), c.what, "", state)
				}
			}); err != nil {
				return err
			}
			if !have["oauth-token"] && !have["api-key"] {
				return errors.New("no Claude credential is stored; store one with: isodev egress-proxy claude set oauth-token")
			}
			return nil
		}, nil)}
	cmd := &cobra.Command{Use: "claude", Short: "The Claude OAuth token or API key for Claude Code", Long: egressClaudeLong}
	cmd.AddCommand(newSetCommand("claude", creds...), newDeleteCommand(creds...), status)
	return cmd
}

func newCodexCommand() *cobra.Command {
	login := credential{kind: "oauth-login", what: "Codex login", secret: egressproxy.SecretCodexOAuthLogin}
	key := credential{kind: "api-key", what: "OpenAI API key", secret: egressproxy.SecretCodexAPIKey,
		source: "Create it on the OpenAI platform. In containers, set `OPENAI_API_KEY` to any placeholder value."}
	oauthLogin := &cobra.Command{Use: "oauth-login", Short: "Log in to ChatGPT and store the login", Long: egressCodexLoginLong, Args: cobra.NoArgs, RunE: action(func(cmd *cobra.Command, args []string) error {
		store := secrets.Open()
		opts := egressproxy.LoginOptions{Out: cmd.ErrOrStderr(), OpenBrowser: egressproxy.OpenBrowser}
		if noBrowser, _ := cmd.Flags().GetBool("no-browser"); noBrowser {
			opts.OpenBrowser = nil
		}
		auth, err := egressproxy.CodexLogin(cmd.Context(), store, opts)
		if err != nil {
			return err
		}
		email, plan := auth.Describe()
		return output(cmd, map[string]any{"logged_in": true, "email": email, "plan": plan}, func() {
			printStatus(cmd.OutOrStdout(), login.what, email, "Stored in "+store.Location())
		})
	}, nil)}
	oauthLogin.Flags().Bool("no-browser", false, "only print the login URL instead of also opening it in a browser")
	status := &cobra.Command{Use: "status", Short: "Show the stored Codex credentials and check the login with ChatGPT", Long: egressCodexStatusLong, Args: cobra.NoArgs,
		RunE: action(func(cmd *cobra.Command, args []string) error {
			store := secrets.Open()
			have, err := stored(store, login, key)
			if err != nil {
				return err
			}
			result := map[string]any{"api_key": have["api-key"], "oauth_login": nil}
			var st *egressproxy.Status
			if have["oauth-login"] {
				data, err := store.Get(login.secret)
				if err != nil {
					return err
				}
				auth, err := egressproxy.ParseCodexAuth(data)
				if err != nil {
					return err
				}
				ctx, cancel := statusContext(cmd)
				defer cancel()
				checked, err := egressproxy.CheckCodex(ctx, auth)
				if err != nil {
					return err
				}
				st = &checked
				result["oauth_login"] = checked
			}
			if err := output(cmd, result, func() {
				w := cmd.OutOrStdout()
				switch {
				case st == nil:
					printStatus(w, login.what, "", "Not stored")
				case st.Valid:
					printStatus(w, login.what, "", "Valid: "+st.Detail)
				default:
					printStatus(w, login.what, "", "Refused: "+st.Detail)
				}
				if st != nil && st.Expires != "" {
					fmt.Fprintf(w, "Access token expires: %s\n", st.Expires)
				}
				state := "Not stored"
				if have["api-key"] {
					state = "Stored in " + store.Location() + "; not checked with OpenAI"
				}
				printStatus(w, key.what, "", state)
			}); err != nil {
				return err
			}
			switch {
			case st != nil && !st.Valid:
				return errors.New("the Codex login was refused; log in again with: isodev egress-proxy codex oauth-login")
			case st == nil && !have["api-key"]:
				return errors.New("no Codex credential is stored; log in with: isodev egress-proxy codex oauth-login")
			}
			return nil
		}, nil)}
	cmd := &cobra.Command{Use: "codex", Short: "The ChatGPT login or OpenAI API key for Codex", Long: egressCodexLong}
	cmd.AddCommand(oauthLogin, newSetCommand("codex", key), newDeleteCommand(login, key), status)
	return cmd
}

// apiKey returns the credential of the api_keys service called name.
func apiKey(name string) (credential, error) {
	cfg, err := config.Load()
	if err != nil {
		return credential{}, err
	}
	if _, ok := cfg.EgressProxy.APIKey(name); !ok {
		return credential{}, fmt.Errorf("no service %q in egress_proxy.api_keys", name)
	}
	return credential{kind: name, what: "API key for " + name, secret: egressproxy.APIKeySecret(name)}, nil
}

func newAPIKeyCommand() *cobra.Command {
	set := &cobra.Command{Use: "set NAME", Short: "Store the API key of a service read from standard input", Args: cobra.ExactArgs(1),
		Long:    paragraphs("Read the API key of the service `NAME` from `egress_proxy.api_keys` from standard input and store it, replacing an earlier one.", setInputLong),
		Example: "  isodev egress-proxy api-key set opencode-go",
		RunE: action(func(cmd *cobra.Command, args []string) error {
			c, err := apiKey(args[0])
			if err != nil {
				return err
			}
			return storeToken(cmd, c.what, c.secret)
		}, nil)}
	del := &cobra.Command{Use: "delete NAME", Short: "Delete the stored API key of a service", Args: cobra.ExactArgs(1), RunE: action(func(cmd *cobra.Command, args []string) error {
		// A service removed from the configuration can still be cleaned up.
		return deleteSecret(cmd, egressproxy.APIKeySecret(args[0]), "API key for "+args[0])
	}, nil)}
	status := &cobra.Command{Use: "status", Short: "Show which API keys are stored", Args: cobra.NoArgs,
		Long: "List the services in `egress_proxy.api_keys` and whether a key is stored for each. The keys aren't sent anywhere.",
		RunE: action(func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			store := secrets.Open()
			names := make([]string, 0, len(cfg.EgressProxy.APIKeys))
			for _, k := range cfg.EgressProxy.APIKeys {
				names = append(names, k.Name)
			}
			type entry struct {
				Service string `json:"service"`
				Stored  bool   `json:"stored"`
			}
			entries := []entry{}
			for _, name := range names {
				_, err := store.Get(egressproxy.APIKeySecret(name))
				if err != nil && !errors.Is(err, secrets.ErrNotFound) {
					return err
				}
				entries = append(entries, entry{name, err == nil})
			}
			return output(cmd, entries, func() {
				if len(entries) == 0 {
					fmt.Fprintln(cmd.OutOrStdout(), "No services are configured in egress_proxy.api_keys.")
				}
				for _, e := range entries {
					state := "Not stored"
					if e.Stored {
						state = "Stored"
					}
					printStatus(cmd.OutOrStdout(), "API key", e.Service, state)
				}
			})
		}, nil)}
	cmd := &cobra.Command{Use: "api-key", Short: "API keys of the services in `egress_proxy.api_keys`", Long: egressAPIKeyLong}
	cmd.AddCommand(set, del, status)
	return cmd
}

func newCACommand() *cobra.Command {
	describe := func(ca *egressproxy.CA) map[string]any {
		return map[string]any{"fingerprint": ca.Fingerprint(), "hosts": ca.Cert.PermittedDNSDomains, "expires": ca.Cert.NotAfter.UTC().Format(time.RFC3339)}
	}
	rotate := &cobra.Command{Use: "rotate", Short: "Replace the CA with a new one", Long: egressCARotateLong, Args: cobra.NoArgs, RunE: action(func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		ca, err := egressproxy.RotateCA(secrets.Open(), cfg.EgressProxy)
		if err != nil {
			return err
		}
		return output(cmd, describe(ca), func() {
			w := cmd.OutOrStdout()
			printStatus(w, "CA", "", "Replaced")
			fmt.Fprintf(w, "SHA-256 fingerprint: %s\nLimited to: %s\nExpires: %s\n", ca.Fingerprint(), strings.Join(ca.Cert.PermittedDNSDomains, ", "), ca.Cert.NotAfter.UTC().Format(time.RFC3339))
			fmt.Fprintln(w, "Containers must trust the new certificate: restart them, or recreate them with `isodev up --recreate`.")
		})
	}, nil)}
	export := &cobra.Command{Use: "export", Short: "Write the CA certificate", Long: egressCAExportLong, Args: cobra.NoArgs,
		Example: "  isodev egress-proxy ca export\n  isodev egress-proxy ca export --path ca.crt",
		RunE: action(func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			ca, err := egressproxy.EnsureCA(secrets.Open(), cfg.EgressProxy)
			if err != nil {
				return err
			}
			path, _ := cmd.Flags().GetString("path")
			if path == "" {
				if jsonOutput(cmd) {
					info := describe(ca)
					info["certificate"] = string(ca.CertPEM)
					return output(cmd, info, nil)
				}
				_, err := cmd.OutOrStdout().Write(ca.CertPEM)
				return err
			}
			if err := os.WriteFile(path, ca.CertPEM, 0644); err != nil { //nolint:gosec // A public certificate.
				return err
			}
			info := describe(ca)
			info["path"] = path
			return output(cmd, info, func() { printStatus(cmd.OutOrStdout(), "CA certificate", "", "Written to "+path) })
		}, nil)}
	export.Flags().String("path", "", "file to write (default: standard output)")
	cmd := &cobra.Command{Use: "ca", Short: "The certificate authority that containers trust", Long: egressCALong}
	cmd.AddCommand(rotate, export)
	return cmd
}

func newCredentialHelperCommand() *cobra.Command {
	check := &cobra.Command{Use: "check NAME", Short: "Run a credential helper's command on the host", Long: egressHelperCheckLong, Args: cobra.ExactArgs(1), RunE: action(func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		helper, ok := cfg.EgressProxy.CredentialHelper(args[0])
		if !ok {
			return fmt.Errorf("no credential helper %q in egress_proxy.credential_helpers", args[0])
		}
		out, err := egressproxy.RunCredentialHelper(cmd.Context(), helper)
		if err != nil {
			return err
		}
		return output(cmd, map[string]any{"ok": true, "bytes": len(out), "approval": helper.Approval}, func() {
			printStatus(cmd.OutOrStdout(), "Credential helper", args[0], fmt.Sprintf("Works: the command printed %d bytes", len(out)))
		})
	}, nil)}
	cmd := &cobra.Command{Use: "credential-helper", Short: "Host commands whose output containers can request", Long: egressHelperLong}
	cmd.AddCommand(check)
	return cmd
}

func newAuthCommand() *cobra.Command {
	rotate := &cobra.Command{Use: "rotate", Short: "Revoke the tokens of all containers", Long: egressAuthRotateLong, Args: cobra.NoArgs, RunE: action(func(cmd *cobra.Command, args []string) error {
		if err := egressproxy.RotateAuthKey(secrets.Open()); err != nil {
			return err
		}
		return output(cmd, map[string]any{"rotated": true}, func() {
			printStatus(cmd.OutOrStdout(), "Container tokens", "", "Revoked")
			fmt.Fprintln(cmd.OutOrStdout(), "Give each container a new token by recreating it with `isodev up --recreate`.")
		})
	}, nil)}
	cmd := &cobra.Command{Use: "auth", Short: "The tokens that containers authenticate to the proxy with", Long: egressAuthLong}
	cmd.AddCommand(rotate)
	return cmd
}

func newSSHCommand() *cobra.Command {
	describe := func(key ssh.PublicKey) map[string]any {
		return map[string]any{"public_key": egressproxy.AuthorizedKey(key), "fingerprint": ssh.FingerprintSHA256(key)}
	}
	importKey := &cobra.Command{Use: "import-key PATH", Short: "Store a private SSH key for signing", Long: egressSSHImportLong, Args: cobra.ExactArgs(1),
		Example: "  isodev egress-proxy ssh import-key ~/.ssh/id_ed25519_signing",
		RunE: action(func(cmd *cobra.Command, args []string) error {
			data, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			store := secrets.Open()
			key, err := egressproxy.ImportSSHKey(store, data, func() ([]byte, error) {
				return readSecret(cmd, "Passphrase for "+args[0]+": ")
			})
			if err != nil {
				return err
			}
			return output(cmd, describe(key), func() {
				printStatus(cmd.OutOrStdout(), "SSH signing key", "", "Stored in "+store.Location())
				fmt.Fprintln(cmd.OutOrStdout(), egressproxy.AuthorizedKey(key))
			})
		}, nil)}
	del := &cobra.Command{Use: "delete-key", Short: "Delete the stored SSH signing key", Args: cobra.NoArgs, RunE: action(func(cmd *cobra.Command, args []string) error {
		return deleteSecret(cmd, "ssh", "SSH signing key")
	}, nil)}
	status := &cobra.Command{Use: "status", Short: "Show the public key of the stored SSH signing key", Args: cobra.NoArgs,
		Long: "Print the public key of the stored signing key, in the format of a `.pub` file. Add it to GitHub as a signing key so that signed commits show as verified.",
		RunE: action(func(cmd *cobra.Command, args []string) error {
			key, err := egressproxy.SSHPublicKey(secrets.Open())
			if errors.Is(err, secrets.ErrNotFound) {
				return errors.New("no SSH signing key is stored; import one with: isodev egress-proxy ssh import-key PATH")
			}
			if err != nil {
				return err
			}
			return output(cmd, describe(key), func() { fmt.Fprintln(cmd.OutOrStdout(), egressproxy.AuthorizedKey(key)) })
		}, nil)}
	cmd := &cobra.Command{Use: "ssh", Short: "The SSH key that signs Git commits", Long: egressSSHLong}
	cmd.AddCommand(importKey, del, status)
	return cmd
}

// oauthService returns the configured OAuth service called name.
func oauthService(name string) (config.OAuthService, error) {
	cfg, err := config.Load()
	if err != nil {
		return config.OAuthService{}, err
	}
	svc, ok := cfg.EgressProxy.OAuthService(name)
	if !ok {
		return svc, fmt.Errorf("no OAuth service %q in egress_proxy.oauth", name)
	}
	return svc, nil
}

type oauthStatus struct {
	Service      string `json:"service"`
	LoggedIn     bool   `json:"logged_in"`
	Expires      string `json:"expires,omitempty"`
	Expired      bool   `json:"expired"`
	RefreshToken bool   `json:"refresh_token"`
}

func (s oauthStatus) String() string {
	switch {
	case !s.LoggedIn:
		return "Not logged in"
	case s.Expired && s.RefreshToken:
		return "Logged in; the access token has expired and the proxy refreshes it on the next request"
	case s.Expired:
		return "Expired; log in again"
	case s.Expires == "":
		return "Logged in"
	case s.RefreshToken:
		return "Logged in; the access token expires " + s.Expires + " and is refreshed automatically"
	}
	return "Logged in until " + s.Expires + "; there is no refresh token"
}

func newOAuthCommand() *cobra.Command {
	login := &cobra.Command{Use: "login NAME", Short: "Log in to an OAuth service", Long: egressOAuthLoginLong, Args: cobra.ExactArgs(1), RunE: action(func(cmd *cobra.Command, args []string) error {
		svc, err := oauthService(args[0])
		if err != nil {
			return err
		}
		store := secrets.Open()
		opts := egressproxy.LoginOptions{Out: cmd.ErrOrStderr(), OpenBrowser: egressproxy.OpenBrowser}
		if noBrowser, _ := cmd.Flags().GetBool("no-browser"); noBrowser {
			opts.OpenBrowser = nil
		}
		tok, err := egressproxy.Login(cmd.Context(), store, args[0], svc, opts)
		if err != nil {
			return err
		}
		return output(cmd, map[string]any{"logged_in": true, "refresh_token": tok.RefreshToken != ""}, func() {
			printStatus(cmd.OutOrStdout(), "OAuth login", args[0], "Stored in "+store.Location())
			if tok.RefreshToken == "" {
				warn(cmd, "The issuer sent no refresh token, so you'll log in again when the access token expires. Issuers usually need the offline_access scope for one.")
			}
		})
	}, nil)}
	login.Flags().Bool("no-browser", false, "only print the login URL instead of also opening it in a browser")
	logout := &cobra.Command{Use: "logout NAME", Short: "Delete the stored login of an OAuth service", Args: cobra.ExactArgs(1), RunE: action(func(cmd *cobra.Command, args []string) error {
		// A service removed from the configuration can still be logged out.
		store := secrets.Open()
		err := store.Delete("oauth-" + args[0])
		if err != nil && !errors.Is(err, secrets.ErrNotFound) {
			return err
		}
		return output(cmd, map[string]any{"deleted": err == nil}, func() {
			if err == nil {
				printStatus(cmd.OutOrStdout(), "OAuth login", args[0], "Deleted from "+store.Location())
			} else {
				warn(cmd, "Not logged in to %s", args[0])
			}
		})
	}, nil)}
	status := &cobra.Command{Use: "status", Short: "Show which OAuth services are logged in", Args: cobra.NoArgs,
		Long: "List the services in `egress_proxy.oauth` with the state of their stored login. The tokens aren't sent anywhere.",
		RunE: action(func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			store := secrets.Open()
			names := make([]string, 0, len(cfg.EgressProxy.OAuth))
			for _, s := range cfg.EgressProxy.OAuth {
				names = append(names, s.Name)
			}
			statuses := []oauthStatus{}
			for _, name := range names {
				st := oauthStatus{Service: name}
				tok, err := egressproxy.LoadToken(store, name)
				switch {
				case errors.Is(err, secrets.ErrNotFound):
				case err != nil:
					return fmt.Errorf("%s: %w", name, err)
				default:
					st.LoggedIn, st.RefreshToken, st.Expired = true, tok.RefreshToken != "", tok.Expired()
					if !tok.Expiry.IsZero() {
						st.Expires = tok.Expiry.UTC().Format(time.RFC3339)
					}
				}
				statuses = append(statuses, st)
			}
			return output(cmd, statuses, func() {
				if len(statuses) == 0 {
					fmt.Fprintln(cmd.OutOrStdout(), "No OAuth services are configured in egress_proxy.oauth.")
				}
				for _, st := range statuses {
					printStatus(cmd.OutOrStdout(), "OAuth login", st.Service, st.String())
				}
			})
		}, nil)}
	cmd := &cobra.Command{Use: "oauth", Short: "Logins of the OAuth services in `egress_proxy.oauth`", Long: egressOAuthLong}
	cmd.AddCommand(login, logout, status)
	return cmd
}
