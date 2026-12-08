package cli

import "strings"

// Help texts. They are shown by `isodev COMMAND --help` and generate the
// command reference on the documentation site (docs/content/docs/commands.md),
// so write them for users and use Markdown code spans for commands, flags and
// paths. Run `go generate ./...` after changing them.

// paragraphs joins help paragraphs with blank lines.
func paragraphs(p ...string) string { return strings.Join(p, "\n\n") }

const docsURL = "https://isodev.dyszkiewicz.me/docs/"

var (
	rootLong = paragraphs(
		"Isodev gives each Git worktree its own Docker container, so you can run development environments and coding agents side by side on the same repository. Workspace files stay on the host; everything else in the container is private to it.",
		"Workspace commands act on the current directory unless `--workspace` selects another one.",
		"With `-o json`, lists print a JSON array that includes each `workspace`, and other commands print a JSON object. Commands that stream output, such as `exec` and `enter`, don't support JSON.",
		"`--dry-run` previews the external commands and file changes a command would make, without running them. Values that are only known during execution are shown as placeholders. Put it before the subcommand, for example `isodev --dry-run up`.",
		"Documentation: "+docsURL,
	)

	configShowLong = paragraphs(
		"Print the configuration from `~/.config/isodev/config.yaml` after applying defaults, resolving paths and applying the `ISODEV_IMAGE` override. The output includes environment values.",
		"Every field is described in the configuration reference: "+docsURL+"configuration/",
	)

	upLong = paragraphs(
		"Create the workspace's container, or start it if it is stopped. The workspace is mounted at `/workspaces/<directory-name>`; the Paseo and Zed integrations mount it at its host path instead.",
		"Creating a container builds the configured image, then runs the `on_start` and `on_create` scripts. Starting a stopped container reruns the `on_start` scripts. A container that is already running is left as it is.",
		"With `--recreate`, replace the container with one that uses the current configuration. Workspace files and private volumes stay, but the rest of the container's private filesystem is removed; add `--renew-volumes` to empty the private volumes too. The image is built before the old container is removed, so a failed build leaves it in place; if the new container's scripts fail, the old container cannot be recovered. Without an existing container, `--recreate` creates one.",
		"If the workspace is a linked Git worktree, a new container follows `git_worktree.common_dir`: `mount` also mounts the main repository's Git directory and the workspace at their host paths, and `inline` replaces the worktree's link with an independent repository first. A replaced worktree is restored first if `common_dir` is set to something else. If it isn't set, `up` warns on stderr and Git won't work in the container.",
	)

	stopLong = "Stop the workspace's container and keep its private filesystem. `isodev up` starts it again and reruns the `on_start` scripts."

	downLong = paragraphs(
		"Stop and remove the workspace's container, its network, its private filesystem and its private volumes. Workspace files and shared volumes stay.",
		"If the workspace is a Git worktree whose link was replaced, restore it, as `isodev int git-worktree restore` does. This happens even if the workspace has no container.",
	)

	execLong = paragraphs(
		"Run a command in the workspace's container, attached to this terminal's input and output. Put `--workspace` before the command; everything after the command is passed to it unchanged. Isodev exits with the command's exit status, as `docker exec` does.",
		"Environment variables listed in `lifecycle.on_exec.forward_env_vars` are forwarded. The command runs in its own process group, so interrupting `isodev` also stops its child processes.",
	)
	execExample = "  isodev exec go test ./...\n  isodev exec --workspace ~/src/other sh -c 'echo $HOME'"

	enterLong = paragraphs(
		"Open an interactive shell in the workspace's container: Fish if it is installed, otherwise Bash or `sh`.",
		"Environment variables listed in `lifecycle.on_exec.forward_env_vars` are forwarded, with the values they have when the shell opens.",
	)

	lsLong = "List every Isodev container, running or stopped, with its workspace, status and name."
	psLong = "List running Isodev containers with their workspace, status and name."

	integrationLong = "Optional integrations with Git worktrees, Paseo and Zed. The container commands work without them."

	gitWorktreeLong = paragraphs(
		"A linked worktree's `.git` file points into the main repository's Git directory, which a container that only mounts the worktree doesn't have. With `git_worktree.common_dir: inline`, `isodev up` and the Paseo and Zed setup replace the link with an independent repository, and `isodev down` and the teardowns restore it. These commands do the same by hand.",
	)

	inlineLong = paragraphs(
		"Replace a linked Git worktree's `.git` file with an independent repository, inline in the worktree, as `git_worktree.common_dir: inline` does. The workspace files, current branch and commit stay in place. New commits are stored in the worktree's own repository, and the main checkout gets a remote, `isodev-NAME`, to fetch them from. `NAME` is the worktree's name in the main repository, the directory under `.git/worktrees/`.",
		"The worktree must be on a branch and have no staged or unstaged tracked changes. Untracked files are kept. The main checkout's cached `origin/*` refs and the branch's upstream are copied without contacting the remote; run `git fetch origin` to refresh them. The original worktree registration stays in place so the link can be restored.",
	)

	restoreLong = paragraphs(
		"Restore a replaced worktree's link. The workspace files stay in place, and the independent repository is saved in a new directory in `.isodev-git-archive/` in the workspace.",
		"First, the worktree's branches are fetched into `isodev-NAME/BRANCH` refs in the main checkout, and its HEAD into `isodev-NAME/HEAD`. If the worktree is still on its original branch, or still detached, and its new commits extend the original commit, the restored worktree is fast-forwarded to them and keeps its staged changes. Otherwise the branch stays where it was and a warning says so; the commits are still in those refs. The `isodev-NAME` remote is then removed, and its refs stay.",
		"The original worktree registration must still exist, and so must Isodev's record of the replacement in `~/.local/state/isodev/worktrees/`. `.isodev-git-archive` is added to the repository's `info/exclude`.",
	)

	paseoLong = "Worktree hooks and agent providers for Paseo (https://paseo.sh). Add the `setup` and `teardown` hooks to a project's `paseo.json`, and install a provider for each agent you use. The `isodev` binary must be on Paseo's `PATH`."

	paseoSetupLong = paragraphs(
		"Paseo worktree setup hook; add it to `paseo.json` as `worktree.setup`.",
		"Start the container of the worktree in `PASEO_WORKTREE_PATH`, with the workspace mounted at the same path as on the host, as `isodev up` does. `git_worktree.common_dir` must be set; with `inline`, the worktree is replaced from `PASEO_SOURCE_CHECKOUT_PATH` (or `PASEO_ROOT_PATH`).",
	)

	paseoTeardownLong = paragraphs(
		"Paseo worktree teardown hook; add it to `paseo.json` as `worktree.teardown`.",
		"Remove the container of the worktree in `PASEO_WORKTREE_PATH` and, if its link was replaced, restore it so Paseo can archive the worktree, as `isodev down` does. The worktree is fast-forwarded to its new commits when possible, and they are fetched into `isodev-NAME/*` refs in the main checkout; see `isodev int git-worktree restore`.",
	)

	paseoExecLong = paragraphs(
		"Run an agent for an Isodev provider. Paseo runs this command; you don't run it yourself.",
		"The command runs in the container of the workspace in `PASEO_AGENT_CWD`, waiting for the setup hook to finish if needed. If `PASEO_AGENT_CWD` does not exist, the command fails. Without `PASEO_AGENT_CWD`, Paseo is probing the provider, and a separate probe container is used; it mounts only the probe workspace, so the `cwd` of ACP session requests is replaced with that workspace. `PASEO_AGENT_ID` and `PASEO_AGENT_CWD` are forwarded along with `lifecycle.on_exec.forward_env_vars`.",
	)

	paseoInstallLong = paragraphs(
		"Add or update an Isodev provider in `~/.paseo/config.json`, backing up the file first. Run `paseo reload` afterwards and choose the provider in Paseo.",
		"Providers run the agent in the workspace's container, with Paseo agent tools disabled. The container image must include the agent and its credentials.",
	)
	paseoInstallExample = "  isodev int paseo install-provider --type=claude\n  isodev int paseo install-provider --type=codex\n  isodev int paseo install-provider --type=opencode-acp"

	paseoEnterLong = "Open a shell in the container of the workspace that contains the current directory, for example from a Paseo workspace terminal. Environment variables listed in `lifecycle.on_exec.forward_env_vars` are forwarded."

	zedLong = "A worktree setup task and ACP agents for Zed (https://zed.dev)."

	zedSetupLong = paragraphs(
		"Start a Zed worktree's container with the workspace at the same path as on the host, as `isodev up` does. `git_worktree.common_dir` must be set; with `inline`, the worktree is replaced from the main checkout, preserving a detached HEAD.",
		"Run it from the task that `isodev int zed install-task` installs; without flags it reads Zed's task variables.",
	)

	zedTeardownLong = paragraphs(
		"Remove the container and, if the worktree's link was replaced, restore it, as `isodev down` does. Run this before Zed archives or deletes the worktree.",
		"The worktree is fast-forwarded to its new commits when possible, and they are fetched into `isodev-NAME/*` refs in the main checkout; see `isodev int git-worktree restore`.",
	)

	zedACPLong = paragraphs(
		"Bridge Zed to OpenCode or Codex ACP in the running container of the workspace that contains `--workspace`. Zed runs this command; configure it with `isodev int zed install-provider`.",
		"The container must mount the workspace at its host path, as `isodev int zed setup` does. Sessions outside the workspace are rejected, and Zed's host-side terminal and file capabilities are disabled.",
	)

	zedInstallProviderLong = paragraphs(
		"Add or update an Isodev ACP agent server in Zed's `settings.json` on this machine, preserving comments and other settings and backing up the file.",
		"For SSH projects, the Zed application and the remote server have separate settings; use `--path` to choose the file Zed reads.",
	)

	zedInstallTaskLong = "Add or update the manually triggered \"Prepare isodev worktree\" task in Zed's global `tasks.json` on this machine, preserving comments and other tasks and backing up the file. Run it from Zed's **Task: Spawn** after opening a worktree."

	egressProxyLong = paragraphs(
		"The egress proxy runs on the host and adds credentials to HTTPS requests from containers, so that containers hold no credentials: a GitHub token, Claude and Codex subscriptions or API keys, API keys of other services from `egress_proxy.api_keys`, and logins of OAuth services from `egress_proxy.oauth`. It also signs Git commits with an SSH key. Connections to all other hosts pass through it unread.",
		"Credentials are stored in the macOS Keychain, in items that only Isodev reads without macOS asking you, or on Linux in files only you can read in `~/.config/isodev/secrets/`. Enter them with the `set`, `oauth-login`, `import-key` and `login` commands.",
		"Run the proxy with `serve`, or `install` it to start when you log in, and set `egress_proxy.enabled: true` so that new containers use it. Setup guide: "+docsURL+"egress-proxy/setup/",
	)

	egressServeLong = paragraphs(
		"Run the egress proxy in the foreground, listening on `egress_proxy.listen`. It logs each request that it adds credentials to, without headers or query strings, to stderr.",
		"Containers send HTTPS connections to it as their proxy. A connection to a host with a stored credential is decrypted with a certificate from the proxy's CA, gets the credential, and is forwarded over a new, verified TLS connection. Other connections are tunnelled unread, except to the host's own loopback and link-local addresses, which are refused. Credentials stored, replaced or deleted while it runs take effect within seconds.",
		"The first run creates the CA. Requests to its own address serve `/ca.crt`, `/ssh/public-key`, `/ssh/sign`, `/codex/auth.json` and `/credential-helpers/NAME` for scripts in containers. Every request, proxied or not, must carry a container's token; see `isodev egress-proxy auth`.",
	)

	egressInstallLong = paragraphs(
		"Install the egress proxy as a service of your user that starts when you log in and restarts if it stops, and start it now: a launchd agent in `~/Library/LaunchAgents` on macOS, logging to `~/Library/Logs/isodev/egress-proxy.log`, or a systemd user unit on Linux.",
		"The service runs this `isodev` binary from its current path, so run `install` again if the binary moves. Running it again also restarts the proxy.",
	)

	egressUninstallLong = "Stop the egress proxy service and remove its definition. Stored credentials stay; delete them with the `delete`, `delete-key` and `logout` commands."

	egressGitHubLong = paragraphs(
		"The proxy adds the token to every request to `github.com`, `gist.github.com`, `api.github.com` and `uploads.github.com`, replacing any `Authorization` header from the container. `gh` and Git over HTTPS then work in containers without a token.",
		"`gh` refuses to run without a token of its own, so set `GH_TOKEN` in the container to any placeholder value.",
	)

	egressClaudeLong = paragraphs(
		"The proxy holds two kinds of Claude credential, and you can store either or both: the OAuth token from `claude setup-token`, which uses your Claude subscription, and an API key.",
		"Claude Code decides which one a request uses. With `CLAUDE_CODE_OAUTH_TOKEN` set in the container, it sends an `Authorization` header, which the proxy replaces with the OAuth token. With `ANTHROPIC_API_KEY` set, it sends `X-Api-Key`, which the proxy replaces with the API key. Set the one you want to any placeholder value. Requests to `api.anthropic.com` without either header are forwarded as they are.",
		"Isodev itself never calls the Claude API with these credentials. Only Claude Code's own requests carry them.",
	)

	egressClaudeStatusLong = "Report which Claude credentials are stored, and fail if none is. They aren't sent anywhere: Isodev never contacts Claude with them, so this can't tell whether they are still valid. To find out, run Claude Code in a container."

	egressCodexLong = paragraphs(
		"The proxy holds two kinds of Codex credential, and you can store either or both: a ChatGPT subscription login, from `oauth-login`, and an OpenAI API key.",
		"A ChatGPT login is not one token but a set: an access token, an ID token, and a refresh token that changes every time it is used. The proxy refreshes it, and adds the access token and account to requests to `chatgpt.com`. Containers get an `auth.json` with the same account but tokens that authenticate nothing, from the proxy's `/codex/auth.json` endpoint. When Codex in a container refreshes them, the proxy answers the request itself.",
		"With `OPENAI_API_KEY` set in the container to any placeholder value, Codex sends it to `api.openai.com` in an `Authorization` header, which the proxy replaces with the stored API key.",
	)

	egressCodexLoginLong = paragraphs(
		"Log in to ChatGPT the way `codex login` does, and store the login, replacing an earlier one. Isodev prints the login URL, opens it in your browser, and listens on `localhost:1455`, the address registered for Codex, until ChatGPT redirects back. It waits up to five minutes. Nothing is written to `~/.codex`, so this login is separate from Codex's own on the host. That matters: a refresh token works once, so a login shared with Codex on the host would be logged out as soon as either side refreshed it.",
		"Codex on the host uses the same port to log in, so don't run both at once. When Isodev runs on another machine, forward the port first, for example with `ssh -L 1455:localhost:1455 HOST`, and open the printed URL in your local browser.",
	)

	egressCodexStatusLong = "Show the account of the stored ChatGPT login and when its access token expires, and ask ChatGPT whether it accepts the token, directly and not through the proxy. An expired access token isn't checked: the running proxy refreshes it on the next request. For the API key, report only whether one is stored. The command fails if nothing is stored or the login is refused."

	egressAPIKeyLong = paragraphs(
		"For a service that takes an API key, list its hosts in `egress_proxy.api_keys`, say under `modify_headers` which headers carry the key, and store the key with `set`. Containers then only need a placeholder.",
		"With `modify_headers.replace`, the proxy replaces the key in whichever of the listed headers a request carries, and forwards requests without them as they are, so a request that sends no credential doesn't get one. GitHub, Claude and Codex have commands of their own.",
	)

	egressCALong = paragraphs(
		"To add credentials, the proxy decrypts HTTPS requests to the hosts it has credentials for, and presents certificates signed by its own certificate authority (CA). Containers must trust the CA certificate.",
		"The CA is limited by name constraints to the hosts of the built-in services and of the services in `egress_proxy.oauth` and `egress_proxy.api_keys`, and their subdomains, so it can't sign certificates for any other site, even if its key leaks. The private key is stored with the other secrets and never written anywhere else.",
	)

	egressCARotateLong = paragraphs(
		"Create a new CA and replace the stored one. Do this after adding hosts to `egress_proxy.oauth` or `egress_proxy.api_keys`, because the CA only covers the hosts configured when it was created, or when the key may have leaked.",
		"A running proxy switches to the new CA within seconds. Containers that trust the old certificate then reject the proxy's connections until they trust the new one.",
	)

	egressCAExportLong = "Write the CA certificate in PEM format, creating the CA first if there is none. The certificate is public. Containers can also download it from the running proxy at `$ISODEV_EGRESS_PROXY_URL/ca.crt`."

	egressHelperLong = paragraphs(
		"Some credentials can't stay on the host: a token that a build inside the container needs, for example, where the proxy and its CA don't reach. A credential helper in `egress_proxy.credential_helpers` is a host command that prints such a credential. A container asks the proxy for it by name, with `POST $ISODEV_EGRESS_PROXY_URL/credential-helpers/NAME`, and gets the command's output.",
		"By default, each request opens a dialog on the host that names the helper and the workspace, with Deny, Allow Once and Always Allow. Always Allow applies to that workspace and helper until the proxy restarts. After Deny, or two minutes without an answer, requests are refused for a minute without another dialog. With `approval: always` there is no dialog, which is the only mode on Linux.",
		"A released credential can be read and copied by everything in the container, so make the command print one that is short-lived and limited.",
	)

	egressHelperCheckLong = "Run the command of the helper `NAME` from `egress_proxy.credential_helpers` as the proxy would, and report whether it works, without printing the credential. Use it to test a helper's command and environment. The proxy runs as a service with a minimal `PATH`, so a command that works here by name may still need an absolute path."

	egressAuthLong = paragraphs(
		"The proxy only serves containers that Isodev created. When `egress_proxy.enabled` is set, `isodev up` gives each new container a token of its own, in the proxy URLs in its environment, and the proxy refuses every request without a valid one. Its log names the container behind each request.",
		"A token is derived from the container's name and a key that is stored with the other secrets, so there is nothing to manage per container. Tokens can be read by anything that can inspect the container, such as programs on the host with access to Docker.",
	)

	egressAuthRotateLong = "Replace the key that container tokens are derived from. Within seconds, a running proxy refuses the tokens of all existing containers and closes the connections they have open. Use it after a container's environment leaked, for example. Recreate the containers to give them new tokens."

	egressSSHLong = paragraphs(
		"The proxy signs Git commits and tags with an SSH key that containers never see. It only makes signatures in the `git` namespace of the SSH signature format, which can't be used to log in to a server or to push.",
		"In a container, set `gpg.format` to `ssh` and `gpg.ssh.program` to a script that posts the data to the proxy's `/ssh/sign` endpoint; the setup guide has one.",
	)

	egressSSHImportLong = "Read the private key at `PATH`, in OpenSSH or PEM format, and store it for signing, replacing an earlier one. Ed25519, ECDSA and RSA keys are supported. If the key has a passphrase, you are asked for it, and the key is stored without one, protected by the Keychain or file permissions instead. The file at `PATH` is left as it is. Use a key that is only for signing."

	egressOAuthLong = "Each service in `egress_proxy.oauth` has a name, the hosts whose requests get its access token, and under `login` an issuer and a client. Log in once; the proxy then refreshes the access token with the refresh token."

	egressOAuthLoginLong = paragraphs(
		"Log in to the service `NAME` from `egress_proxy.oauth` with the authorization code flow and PKCE. Isodev prints the login URL, opens it in your browser, and listens on the service's `login.redirect_url` until the issuer redirects back, then stores the tokens. It waits up to five minutes.",
		"When Isodev runs on another machine, forward the redirect port to it first, for example with `ssh -L 9876:localhost:9876 HOST`, and open the printed URL in your local browser.",
	)
)
