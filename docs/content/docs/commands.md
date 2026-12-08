---
title: Commands
weight: 4
---

Every command and flag, generated from the same definitions as `isodev --help`. For step-by-step setups, see [Getting started](../getting-started) and the [integration guides](../integrations).

<!-- BEGIN GENERATED REFERENCE: edit the command definitions and help texts in internal/cli and run `go generate ./...` -->

## `isodev`

Isodev gives each Git worktree its own Docker container, so you can run development environments and coding agents side by side on the same repository. Workspace files stay on the host; everything else in the container is private to it.

Workspace commands act on the current directory unless `--workspace` selects another one.

With `-o json`, lists print a JSON array that includes each `workspace`, and other commands print a JSON object. Commands that stream output, such as `exec` and `enter`, don't support JSON.

`--dry-run` previews the external commands and file changes a command would make, without running them. Values that are only known during execution are shown as placeholders. Put it before the subcommand, for example `isodev --dry-run up`.

Documentation: https://isodev.dyszkiewicz.me/docs/

```text
isodev [flags]
```

**Global flags:**

- `--dry-run`: preview actions without making changes
- `-h, --help`: help for isodev
- `-o, --output string`: output format (text or json) (default `text`)
- `-v, --version`: version for isodev

## `isodev up`

Create the workspace's container, or start it if it is stopped. The workspace is mounted at `/workspaces/<directory-name>`; the Paseo and Zed integrations mount it at its host path instead.

Creating a container builds the configured image, then runs the `on_start` and `on_create` scripts. Starting a stopped container reruns the `on_start` scripts. A container that is already running is left as it is.

With `--recreate`, replace the container with one that uses the current configuration. Workspace files and private volumes stay, but the rest of the container's private filesystem is removed; add `--renew-volumes` to empty the private volumes too. The image is built before the old container is removed, so a failed build leaves it in place; if the new container's scripts fail, the old container cannot be recovered. Without an existing container, `--recreate` creates one.

If the workspace is a linked Git worktree, a new container follows `git_worktree.common_dir`: `mount` also mounts the main repository's Git directory and the workspace at their host paths, and `inline` replaces the worktree's link with an independent repository first. A replaced worktree is restored first if `common_dir` is set to something else. If it isn't set, `up` warns on stderr and Git won't work in the container.

```text
isodev up [flags]
```

**Aliases:** `start`

**Flags:**

- `--recreate`: replace the container and its private filesystem
- `--renew-volumes`: with --recreate, empty the container's private volumes
- `--workspace string`: workspace directory (default `.`)

## `isodev stop`

Stop the workspace's container and keep its private filesystem. `isodev up` starts it again and reruns the `on_start` scripts.

```text
isodev stop [flags]
```

**Flags:**

- `--workspace string`: workspace directory (default `.`)

## `isodev down`

Stop and remove the workspace's container, its network, its private filesystem and its private volumes. Workspace files and shared volumes stay.

If the workspace is a Git worktree whose link was replaced, restore it, as `isodev int git-worktree restore` does. This happens even if the workspace has no container.

```text
isodev down [flags]
```

**Aliases:** `rm`

**Flags:**

- `--workspace string`: workspace directory (default `.`)

## `isodev exec`

Run a command in the workspace's container, attached to this terminal's input and output. Put `--workspace` before the command; everything after the command is passed to it unchanged. Isodev exits with the command's exit status, as `docker exec` does.

Environment variables listed in `lifecycle.on_exec.forward_env_vars` are forwarded. The command runs in its own process group, so interrupting `isodev` also stops its child processes.

```text
isodev exec COMMAND [ARG...] [flags]
```

**Flags:**

- `--workspace string`: workspace directory (before COMMAND) (default `.`)

**Examples:**

```sh
isodev exec go test ./...
isodev exec --workspace ~/src/other sh -c 'echo $HOME'
```

## `isodev enter`

Open an interactive shell in the workspace's container: Fish if it is installed, otherwise Bash or `sh`.

Environment variables listed in `lifecycle.on_exec.forward_env_vars` are forwarded, with the values they have when the shell opens.

```text
isodev enter [flags]
```

**Flags:**

- `--workspace string`: workspace directory (default `.`)

## `isodev ls`

List every Isodev container, running or stopped, with its workspace, status and name.

```text
isodev ls
```

## `isodev ps`

List running Isodev containers with their workspace, status and name.

```text
isodev ps
```

## `isodev config`

Inspect the configuration

**Commands:**

- [`show`](#isodev-config-show): Show the effective configuration

### `isodev config show`

Print the configuration from `~/.config/isodev/config.yaml` after applying defaults, resolving paths and applying the `ISODEV_IMAGE` override. The output includes environment values.

Every field is described in the configuration reference: https://isodev.dyszkiewicz.me/docs/configuration/

```text
isodev config show
```

## `isodev integration`

Optional integrations with Git worktrees, Paseo and Zed. The container commands work without them.

**Aliases:** `int`

**Commands:**

- [`git-worktree`](#isodev-integration-git-worktree): Replace a worktree's link with an independent repository, and restore it
- [`paseo`](#isodev-integration-paseo): Paseo worktree hooks and agent providers
- [`zed`](#isodev-integration-zed): Zed worktree task and ACP agents

### `isodev integration git-worktree`

A linked worktree's `.git` file points into the main repository's Git directory, which a container that only mounts the worktree doesn't have. With `git_worktree.common_dir: inline`, `isodev up` and the Paseo and Zed setup replace the link with an independent repository, and `isodev down` and the teardowns restore it. These commands do the same by hand.

**Commands:**

- [`inline`](#isodev-integration-git-worktree-inline): Replace a worktree's link with an independent repository inline
- [`restore`](#isodev-integration-git-worktree-restore): Restore a replaced worktree's link

### `isodev integration git-worktree inline`

Replace a linked Git worktree's `.git` file with an independent repository, inline in the worktree, as `git_worktree.common_dir: inline` does. The workspace files, current branch and commit stay in place. New commits are stored in the worktree's own repository, and the main checkout gets a remote, `isodev-NAME`, to fetch them from. `NAME` is the worktree's name in the main repository, the directory under `.git/worktrees/`.

The worktree must be on a branch and have no staged or unstaged tracked changes. Untracked files are kept. The main checkout's cached `origin/*` refs and the branch's upstream are copied without contacting the remote; run `git fetch origin` to refresh them. The original worktree registration stays in place so the link can be restored.

```text
isodev integration git-worktree inline [flags]
```

**Flags:**

- `--source-path string`: main checkout the worktree belongs to (default: found from the worktree)
- `--worktree-path string`: path to the worktree (required)

**Examples:**

```sh
isodev int git-worktree inline --worktree-path /path/to/worktree
```

### `isodev integration git-worktree restore`

Restore a replaced worktree's link. The workspace files stay in place, and the independent repository is saved in a new directory in `.isodev-git-archive/` in the workspace.

First, the worktree's branches are fetched into `isodev-NAME/BRANCH` refs in the main checkout, and its HEAD into `isodev-NAME/HEAD`. If the worktree is still on its original branch, or still detached, and its new commits extend the original commit, the restored worktree is fast-forwarded to them and keeps its staged changes. Otherwise the branch stays where it was and a warning says so; the commits are still in those refs. The `isodev-NAME` remote is then removed, and its refs stay.

The original worktree registration must still exist, and so must Isodev's record of the replacement in `~/.local/state/isodev/worktrees/`. `.isodev-git-archive` is added to the repository's `info/exclude`.

```text
isodev integration git-worktree restore [flags]
```

**Flags:**

- `--worktree-path string`: path to the worktree (required)

**Examples:**

```sh
isodev int git-worktree restore --worktree-path /path/to/worktree
```

### `isodev integration paseo`

Worktree hooks and agent providers for Paseo (https://paseo.sh). Add the `setup` and `teardown` hooks to a project's `paseo.json`, and install a provider for each agent you use. The `isodev` binary must be on Paseo's `PATH`.

**Commands:**

- [`setup`](#isodev-integration-paseo-setup): Start a Paseo worktree's container
- [`teardown`](#isodev-integration-paseo-teardown): Remove a Paseo worktree's container and restore the worktree
- [`exec`](#isodev-integration-paseo-exec): Run an agent in a Paseo workspace's container
- [`install-provider`](#isodev-integration-paseo-install-provider): Install a Paseo agent provider
- [`enter`](#isodev-integration-paseo-enter): Open a shell in the current workspace's container

### `isodev integration paseo setup`

Paseo worktree setup hook; add it to `paseo.json` as `worktree.setup`.

Start the container of the worktree in `PASEO_WORKTREE_PATH`, with the workspace mounted at the same path as on the host, as `isodev up` does. `git_worktree.common_dir` must be set; with `inline`, the worktree is replaced from `PASEO_SOURCE_CHECKOUT_PATH` (or `PASEO_ROOT_PATH`).

```text
isodev integration paseo setup
```

### `isodev integration paseo teardown`

Paseo worktree teardown hook; add it to `paseo.json` as `worktree.teardown`.

Remove the container of the worktree in `PASEO_WORKTREE_PATH` and, if its link was replaced, restore it so Paseo can archive the worktree, as `isodev down` does. The worktree is fast-forwarded to its new commits when possible, and they are fetched into `isodev-NAME/*` refs in the main checkout; see `isodev int git-worktree restore`.

```text
isodev integration paseo teardown
```

### `isodev integration paseo exec`

Run an agent for an Isodev provider. Paseo runs this command; you don't run it yourself.

The command runs in the container of the workspace in `PASEO_AGENT_CWD`, waiting for the setup hook to finish if needed. If `PASEO_AGENT_CWD` does not exist, the command fails. Without `PASEO_AGENT_CWD`, Paseo is probing the provider, and a separate probe container is used; it mounts only the probe workspace, so the `cwd` of ACP session requests is replaced with that workspace. `PASEO_AGENT_ID` and `PASEO_AGENT_CWD` are forwarded along with `lifecycle.on_exec.forward_env_vars`.

```text
isodev integration paseo exec COMMAND [ARG...]
```

### `isodev integration paseo install-provider`

Add or update an Isodev provider in `~/.paseo/config.json`, backing up the file first. Run `paseo reload` afterwards and choose the provider in Paseo.

Providers run the agent in the workspace's container, with Paseo agent tools disabled. The container image must include the agent and its credentials.

```text
isodev integration paseo install-provider [flags]
```

**Flags:**

- `--type string`: provider type (codex, claude, or opencode-acp)

**Examples:**

```sh
isodev int paseo install-provider --type=claude
isodev int paseo install-provider --type=codex
isodev int paseo install-provider --type=opencode-acp
```

### `isodev integration paseo enter`

Open a shell in the container of the workspace that contains the current directory, for example from a Paseo workspace terminal. Environment variables listed in `lifecycle.on_exec.forward_env_vars` are forwarded.

```text
isodev integration paseo enter
```

### `isodev integration zed`

A worktree setup task and ACP agents for Zed (https://zed.dev).

**Commands:**

- [`setup`](#isodev-integration-zed-setup): Prepare a Zed worktree and its container
- [`teardown`](#isodev-integration-zed-teardown): Remove a Zed worktree's container and restore the worktree
- [`acp`](#isodev-integration-zed-acp): Run an ACP agent in the workspace's container
- [`install-provider`](#isodev-integration-zed-install-provider): Install a Zed ACP agent
- [`install-task`](#isodev-integration-zed-install-task): Install the Zed worktree setup task

### `isodev integration zed setup`

Start a Zed worktree's container with the workspace at the same path as on the host, as `isodev up` does. `git_worktree.common_dir` must be set; with `inline`, the worktree is replaced from the main checkout, preserving a detached HEAD.

Run it from the task that `isodev int zed install-task` installs; without flags it reads Zed's task variables.

```text
isodev integration zed setup [flags]
```

**Flags:**

- `--source string`: main checkout path (or ZED_MAIN_GIT_WORKTREE)
- `--workspace string`: worktree path (or ZED_WORKTREE_ROOT)

### `isodev integration zed teardown`

Remove the container and, if the worktree's link was replaced, restore it, as `isodev down` does. Run this before Zed archives or deletes the worktree.

The worktree is fast-forwarded to its new commits when possible, and they are fetched into `isodev-NAME/*` refs in the main checkout; see `isodev int git-worktree restore`.

```text
isodev integration zed teardown [flags]
```

**Flags:**

- `--workspace string`: worktree path (or ZED_WORKTREE_ROOT)

### `isodev integration zed acp`

Bridge Zed to OpenCode or Codex ACP in the running container of the workspace that contains `--workspace`. Zed runs this command; configure it with `isodev int zed install-provider`.

The container must mount the workspace at its host path, as `isodev int zed setup` does. Sessions outside the workspace are rejected, and Zed's host-side terminal and file capabilities are disabled.

```text
isodev integration zed acp [flags]
```

**Flags:**

- `--agent string`: ACP agent (opencode or codex) (default `opencode`)
- `--workspace string`: workspace directory containing the running container (default `.`)

### `isodev integration zed install-provider`

Add or update an Isodev ACP agent server in Zed's `settings.json` on this machine, preserving comments and other settings and backing up the file.

For SSH projects, the Zed application and the remote server have separate settings; use `--path` to choose the file Zed reads.

```text
isodev integration zed install-provider [flags]
```

**Flags:**

- `--path string`: Zed settings file (default: this machine's global settings)
- `--type string`: provider type (opencode-acp or codex)

### `isodev integration zed install-task`

Add or update the manually triggered "Prepare isodev worktree" task in Zed's global `tasks.json` on this machine, preserving comments and other tasks and backing up the file. Run it from Zed's **Task: Spawn** after opening a worktree.

```text
isodev integration zed install-task [flags]
```

**Flags:**

- `--path string`: Zed tasks file (default: this machine's global tasks)

## `isodev egress-proxy`

The egress proxy runs on the host and adds credentials to HTTPS requests from containers, so that containers hold no credentials: a GitHub token, Claude and Codex subscriptions or API keys, API keys of other services from `egress_proxy.api_keys`, and logins of OAuth services from `egress_proxy.oauth`. It also signs Git commits with an SSH key. Connections to all other hosts pass through it unread.

Credentials are stored in the macOS Keychain, in items that only Isodev reads without macOS asking you, or on Linux in files only you can read in `~/.config/isodev/secrets/`. Enter them with the `set`, `oauth-login`, `import-key` and `login` commands.

Run the proxy with `serve`, or `install` it to start when you log in, and set `egress_proxy.enabled: true` so that new containers use it. Setup guide: https://isodev.dyszkiewicz.me/docs/egress-proxy/setup/

**Commands:**

- [`serve`](#isodev-egress-proxy-serve): Run the egress proxy
- [`install`](#isodev-egress-proxy-install): Start the egress proxy when you log in
- [`uninstall`](#isodev-egress-proxy-uninstall): Stop the egress proxy and no longer start it when you log in
- [`github`](#isodev-egress-proxy-github): The GitHub token for `gh` and Git over HTTPS
- [`claude`](#isodev-egress-proxy-claude): The Claude OAuth token or API key for Claude Code
- [`codex`](#isodev-egress-proxy-codex): The ChatGPT login or OpenAI API key for Codex
- [`api-key`](#isodev-egress-proxy-api-key): API keys of the services in `egress_proxy.api_keys`
- [`oauth`](#isodev-egress-proxy-oauth): Logins of the OAuth services in `egress_proxy.oauth`
- [`ssh`](#isodev-egress-proxy-ssh): The SSH key that signs Git commits
- [`credential-helper`](#isodev-egress-proxy-credential-helper): Host commands whose output containers can request
- [`ca`](#isodev-egress-proxy-ca): The certificate authority that containers trust
- [`auth`](#isodev-egress-proxy-auth): The tokens that containers authenticate to the proxy with

### `isodev egress-proxy serve`

Run the egress proxy in the foreground, listening on `egress_proxy.listen`. It logs each request that it adds credentials to, without headers or query strings, to stderr.

Containers send HTTPS connections to it as their proxy. A connection to a host with a stored credential is decrypted with a certificate from the proxy's CA, gets the credential, and is forwarded over a new, verified TLS connection. Other connections are tunnelled unread, except to the host's own loopback and link-local addresses, which are refused. Credentials stored, replaced or deleted while it runs take effect within seconds.

The first run creates the CA. Requests to its own address serve `/ca.crt`, `/ssh/public-key`, `/ssh/sign`, `/codex/auth.json` and `/credential-helpers/NAME` for scripts in containers. Every request, proxied or not, must carry a container's token; see `isodev egress-proxy auth`.

```text
isodev egress-proxy serve
```

### `isodev egress-proxy install`

Install the egress proxy as a service of your user that starts when you log in and restarts if it stops, and start it now: a launchd agent in `~/Library/LaunchAgents` on macOS, logging to `~/Library/Logs/isodev/egress-proxy.log`, or a systemd user unit on Linux.

The service runs this `isodev` binary from its current path, so run `install` again if the binary moves. Running it again also restarts the proxy.

```text
isodev egress-proxy install
```

### `isodev egress-proxy uninstall`

Stop the egress proxy service and remove its definition. Stored credentials stay; delete them with the `delete`, `delete-key` and `logout` commands.

```text
isodev egress-proxy uninstall
```

### `isodev egress-proxy github`

The proxy adds the token to every request to `github.com`, `gist.github.com`, `api.github.com` and `uploads.github.com`, replacing any `Authorization` header from the container. `gh` and Git over HTTPS then work in containers without a token.

`gh` refuses to run without a token of its own, so set `GH_TOKEN` in the container to any placeholder value.

**Commands:**

- [`set`](#isodev-egress-proxy-github-set): Store a credential read from standard input
- [`delete`](#isodev-egress-proxy-github-delete): Delete a stored credential
- [`status`](#isodev-egress-proxy-github-status): Check the stored GitHub token with GitHub

### `isodev egress-proxy github set`

Store a credential read from standard input

**Commands:**

- [`token`](#isodev-egress-proxy-github-set-token): Store the GitHub token read from standard input

### `isodev egress-proxy github set token`

Read the GitHub token from standard input and store it, replacing an earlier one. Use a fine-grained personal access token limited to the repositories and permissions the containers need.

On a terminal, paste it at the prompt, where it isn't shown; otherwise pipe it in. Don't pass it as an argument: arguments are visible to other processes and end up in shell history.

```text
isodev egress-proxy github set token
```

**Examples:**

```sh
isodev egress-proxy github set token
pbpaste | isodev egress-proxy github set token
```

### `isodev egress-proxy github delete`

Delete a stored credential

**Commands:**

- [`token`](#isodev-egress-proxy-github-delete-token): Delete the stored GitHub token

### `isodev egress-proxy github delete token`

Delete the stored GitHub token

```text
isodev egress-proxy github delete token
```

### `isodev egress-proxy github status`

Send a request to GitHub with the stored token, directly and not through the proxy, and report who it belongs to. The command fails if no token is stored or the token is refused.

```text
isodev egress-proxy github status
```

### `isodev egress-proxy claude`

The proxy holds two kinds of Claude credential, and you can store either or both: the OAuth token from `claude setup-token`, which uses your Claude subscription, and an API key.

Claude Code decides which one a request uses. With `CLAUDE_CODE_OAUTH_TOKEN` set in the container, it sends an `Authorization` header, which the proxy replaces with the OAuth token. With `ANTHROPIC_API_KEY` set, it sends `X-Api-Key`, which the proxy replaces with the API key. Set the one you want to any placeholder value. Requests to `api.anthropic.com` without either header are forwarded as they are.

Isodev itself never calls the Claude API with these credentials. Only Claude Code's own requests carry them.

**Commands:**

- [`set`](#isodev-egress-proxy-claude-set): Store a credential read from standard input
- [`delete`](#isodev-egress-proxy-claude-delete): Delete a stored credential
- [`status`](#isodev-egress-proxy-claude-status): Show which Claude credentials are stored

### `isodev egress-proxy claude set`

Store a credential read from standard input

**Commands:**

- [`oauth-token`](#isodev-egress-proxy-claude-set-oauth-token): Store the Claude OAuth token read from standard input
- [`api-key`](#isodev-egress-proxy-claude-set-api-key): Store the Claude API key read from standard input

### `isodev egress-proxy claude set oauth-token`

Read the Claude OAuth token from standard input and store it, replacing an earlier one. Get it from `claude setup-token` on the host; it uses your Claude subscription. In containers, set `CLAUDE_CODE_OAUTH_TOKEN` to any placeholder value.

On a terminal, paste it at the prompt, where it isn't shown; otherwise pipe it in. Don't pass it as an argument: arguments are visible to other processes and end up in shell history.

```text
isodev egress-proxy claude set oauth-token
```

**Examples:**

```sh
isodev egress-proxy claude set oauth-token
pbpaste | isodev egress-proxy claude set oauth-token
```

### `isodev egress-proxy claude set api-key`

Read the Claude API key from standard input and store it, replacing an earlier one. Create it in the Claude Console. In containers, set `ANTHROPIC_API_KEY` to any placeholder value.

On a terminal, paste it at the prompt, where it isn't shown; otherwise pipe it in. Don't pass it as an argument: arguments are visible to other processes and end up in shell history.

```text
isodev egress-proxy claude set api-key
```

**Examples:**

```sh
isodev egress-proxy claude set api-key
pbpaste | isodev egress-proxy claude set api-key
```

### `isodev egress-proxy claude delete`

Delete a stored credential

**Commands:**

- [`oauth-token`](#isodev-egress-proxy-claude-delete-oauth-token): Delete the stored Claude OAuth token
- [`api-key`](#isodev-egress-proxy-claude-delete-api-key): Delete the stored Claude API key

### `isodev egress-proxy claude delete oauth-token`

Delete the stored Claude OAuth token

```text
isodev egress-proxy claude delete oauth-token
```

### `isodev egress-proxy claude delete api-key`

Delete the stored Claude API key

```text
isodev egress-proxy claude delete api-key
```

### `isodev egress-proxy claude status`

Report which Claude credentials are stored, and fail if none is. They aren't sent anywhere: Isodev never contacts Claude with them, so this can't tell whether they are still valid. To find out, run Claude Code in a container.

```text
isodev egress-proxy claude status
```

### `isodev egress-proxy codex`

The proxy holds two kinds of Codex credential, and you can store either or both: a ChatGPT subscription login, from `oauth-login`, and an OpenAI API key.

A ChatGPT login is not one token but a set: an access token, an ID token, and a refresh token that changes every time it is used. The proxy refreshes it, and adds the access token and account to requests to `chatgpt.com`. Containers get an `auth.json` with the same account but tokens that authenticate nothing, from the proxy's `/codex/auth.json` endpoint. When Codex in a container refreshes them, the proxy answers the request itself.

With `OPENAI_API_KEY` set in the container to any placeholder value, Codex sends it to `api.openai.com` in an `Authorization` header, which the proxy replaces with the stored API key.

**Commands:**

- [`oauth-login`](#isodev-egress-proxy-codex-oauth-login): Log in to ChatGPT and store the login
- [`set`](#isodev-egress-proxy-codex-set): Store a credential read from standard input
- [`delete`](#isodev-egress-proxy-codex-delete): Delete a stored credential
- [`status`](#isodev-egress-proxy-codex-status): Show the stored Codex credentials and check the login with ChatGPT

### `isodev egress-proxy codex oauth-login`

Log in to ChatGPT the way `codex login` does, and store the login, replacing an earlier one. Isodev prints the login URL, opens it in your browser, and listens on `localhost:1455`, the address registered for Codex, until ChatGPT redirects back. It waits up to five minutes. Nothing is written to `~/.codex`, so this login is separate from Codex's own on the host. That matters: a refresh token works once, so a login shared with Codex on the host would be logged out as soon as either side refreshed it.

Codex on the host uses the same port to log in, so don't run both at once. When Isodev runs on another machine, forward the port first, for example with `ssh -L 1455:localhost:1455 HOST`, and open the printed URL in your local browser.

```text
isodev egress-proxy codex oauth-login [flags]
```

**Flags:**

- `--no-browser`: only print the login URL instead of also opening it in a browser

### `isodev egress-proxy codex set`

Store a credential read from standard input

**Commands:**

- [`api-key`](#isodev-egress-proxy-codex-set-api-key): Store the OpenAI API key read from standard input

### `isodev egress-proxy codex set api-key`

Read the OpenAI API key from standard input and store it, replacing an earlier one. Create it on the OpenAI platform. In containers, set `OPENAI_API_KEY` to any placeholder value.

On a terminal, paste it at the prompt, where it isn't shown; otherwise pipe it in. Don't pass it as an argument: arguments are visible to other processes and end up in shell history.

```text
isodev egress-proxy codex set api-key
```

**Examples:**

```sh
isodev egress-proxy codex set api-key
pbpaste | isodev egress-proxy codex set api-key
```

### `isodev egress-proxy codex delete`

Delete a stored credential

**Commands:**

- [`oauth-login`](#isodev-egress-proxy-codex-delete-oauth-login): Delete the stored Codex login
- [`api-key`](#isodev-egress-proxy-codex-delete-api-key): Delete the stored OpenAI API key

### `isodev egress-proxy codex delete oauth-login`

Delete the stored Codex login

```text
isodev egress-proxy codex delete oauth-login
```

### `isodev egress-proxy codex delete api-key`

Delete the stored OpenAI API key

```text
isodev egress-proxy codex delete api-key
```

### `isodev egress-proxy codex status`

Show the account of the stored ChatGPT login and when its access token expires, and ask ChatGPT whether it accepts the token, directly and not through the proxy. An expired access token isn't checked: the running proxy refreshes it on the next request. For the API key, report only whether one is stored. The command fails if nothing is stored or the login is refused.

```text
isodev egress-proxy codex status
```

### `isodev egress-proxy api-key`

For a service that takes an API key, list its hosts in `egress_proxy.api_keys`, say under `modify_headers` which headers carry the key, and store the key with `set`. Containers then only need a placeholder.

With `modify_headers.replace`, the proxy replaces the key in whichever of the listed headers a request carries, and forwards requests without them as they are, so a request that sends no credential doesn't get one. GitHub, Claude and Codex have commands of their own.

**Commands:**

- [`set`](#isodev-egress-proxy-api-key-set): Store the API key of a service read from standard input
- [`delete`](#isodev-egress-proxy-api-key-delete): Delete the stored API key of a service
- [`status`](#isodev-egress-proxy-api-key-status): Show which API keys are stored

### `isodev egress-proxy api-key set`

Read the API key of the service `NAME` from `egress_proxy.api_keys` from standard input and store it, replacing an earlier one.

On a terminal, paste it at the prompt, where it isn't shown; otherwise pipe it in. Don't pass it as an argument: arguments are visible to other processes and end up in shell history.

```text
isodev egress-proxy api-key set NAME
```

**Examples:**

```sh
isodev egress-proxy api-key set opencode-go
```

### `isodev egress-proxy api-key delete`

Delete the stored API key of a service

```text
isodev egress-proxy api-key delete NAME
```

### `isodev egress-proxy api-key status`

List the services in `egress_proxy.api_keys` and whether a key is stored for each. The keys aren't sent anywhere.

```text
isodev egress-proxy api-key status
```

### `isodev egress-proxy oauth`

Each service in `egress_proxy.oauth` has a name, the hosts whose requests get its access token, and under `login` an issuer and a client. Log in once; the proxy then refreshes the access token with the refresh token.

**Commands:**

- [`login`](#isodev-egress-proxy-oauth-login): Log in to an OAuth service
- [`logout`](#isodev-egress-proxy-oauth-logout): Delete the stored login of an OAuth service
- [`status`](#isodev-egress-proxy-oauth-status): Show which OAuth services are logged in

### `isodev egress-proxy oauth login`

Log in to the service `NAME` from `egress_proxy.oauth` with the authorization code flow and PKCE. Isodev prints the login URL, opens it in your browser, and listens on the service's `login.redirect_url` until the issuer redirects back, then stores the tokens. It waits up to five minutes.

When Isodev runs on another machine, forward the redirect port to it first, for example with `ssh -L 9876:localhost:9876 HOST`, and open the printed URL in your local browser.

```text
isodev egress-proxy oauth login NAME [flags]
```

**Flags:**

- `--no-browser`: only print the login URL instead of also opening it in a browser

### `isodev egress-proxy oauth logout`

Delete the stored login of an OAuth service

```text
isodev egress-proxy oauth logout NAME
```

### `isodev egress-proxy oauth status`

List the services in `egress_proxy.oauth` with the state of their stored login. The tokens aren't sent anywhere.

```text
isodev egress-proxy oauth status
```

### `isodev egress-proxy ssh`

The proxy signs Git commits and tags with an SSH key that containers never see. It only makes signatures in the `git` namespace of the SSH signature format, which can't be used to log in to a server or to push.

In a container, set `gpg.format` to `ssh` and `gpg.ssh.program` to a script that posts the data to the proxy's `/ssh/sign` endpoint; the setup guide has one.

**Commands:**

- [`import-key`](#isodev-egress-proxy-ssh-import-key): Store a private SSH key for signing
- [`delete-key`](#isodev-egress-proxy-ssh-delete-key): Delete the stored SSH signing key
- [`status`](#isodev-egress-proxy-ssh-status): Show the public key of the stored SSH signing key

### `isodev egress-proxy ssh import-key`

Read the private key at `PATH`, in OpenSSH or PEM format, and store it for signing, replacing an earlier one. Ed25519, ECDSA and RSA keys are supported. If the key has a passphrase, you are asked for it, and the key is stored without one, protected by the Keychain or file permissions instead. The file at `PATH` is left as it is. Use a key that is only for signing.

```text
isodev egress-proxy ssh import-key PATH
```

**Examples:**

```sh
isodev egress-proxy ssh import-key ~/.ssh/id_ed25519_signing
```

### `isodev egress-proxy ssh delete-key`

Delete the stored SSH signing key

```text
isodev egress-proxy ssh delete-key
```

### `isodev egress-proxy ssh status`

Print the public key of the stored signing key, in the format of a `.pub` file. Add it to GitHub as a signing key so that signed commits show as verified.

```text
isodev egress-proxy ssh status
```

### `isodev egress-proxy credential-helper`

Some credentials can't stay on the host: a token that a build inside the container needs, for example, where the proxy and its CA don't reach. A credential helper in `egress_proxy.credential_helpers` is a host command that prints such a credential. A container asks the proxy for it by name, with `POST $ISODEV_EGRESS_PROXY_URL/credential-helpers/NAME`, and gets the command's output.

By default, each request opens a dialog on the host that names the helper and the workspace, with Deny, Allow Once and Always Allow. Always Allow applies to that workspace and helper until the proxy restarts. After Deny, or two minutes without an answer, requests are refused for a minute without another dialog. With `approval: always` there is no dialog, which is the only mode on Linux.

A released credential can be read and copied by everything in the container, so make the command print one that is short-lived and limited.

**Commands:**

- [`check`](#isodev-egress-proxy-credential-helper-check): Run a credential helper's command on the host

### `isodev egress-proxy credential-helper check`

Run the command of the helper `NAME` from `egress_proxy.credential_helpers` as the proxy would, and report whether it works, without printing the credential. Use it to test a helper's command and environment. The proxy runs as a service with a minimal `PATH`, so a command that works here by name may still need an absolute path.

```text
isodev egress-proxy credential-helper check NAME
```

### `isodev egress-proxy ca`

To add credentials, the proxy decrypts HTTPS requests to the hosts it has credentials for, and presents certificates signed by its own certificate authority (CA). Containers must trust the CA certificate.

The CA is limited by name constraints to the hosts of the built-in services and of the services in `egress_proxy.oauth` and `egress_proxy.api_keys`, and their subdomains, so it can't sign certificates for any other site, even if its key leaks. The private key is stored with the other secrets and never written anywhere else.

**Commands:**

- [`rotate`](#isodev-egress-proxy-ca-rotate): Replace the CA with a new one
- [`export`](#isodev-egress-proxy-ca-export): Write the CA certificate

### `isodev egress-proxy ca rotate`

Create a new CA and replace the stored one. Do this after adding hosts to `egress_proxy.oauth` or `egress_proxy.api_keys`, because the CA only covers the hosts configured when it was created, or when the key may have leaked.

A running proxy switches to the new CA within seconds. Containers that trust the old certificate then reject the proxy's connections until they trust the new one.

```text
isodev egress-proxy ca rotate
```

### `isodev egress-proxy ca export`

Write the CA certificate in PEM format, creating the CA first if there is none. The certificate is public. Containers can also download it from the running proxy at `$ISODEV_EGRESS_PROXY_URL/ca.crt`.

```text
isodev egress-proxy ca export [flags]
```

**Flags:**

- `--path string`: file to write (default: standard output)

**Examples:**

```sh
isodev egress-proxy ca export
isodev egress-proxy ca export --path ca.crt
```

### `isodev egress-proxy auth`

The proxy only serves containers that Isodev created. When `egress_proxy.enabled` is set, `isodev up` gives each new container a token of its own, in the proxy URLs in its environment, and the proxy refuses every request without a valid one. Its log names the container behind each request.

A token is derived from the container's name and a key that is stored with the other secrets, so there is nothing to manage per container. Tokens can be read by anything that can inspect the container, such as programs on the host with access to Docker.

**Commands:**

- [`rotate`](#isodev-egress-proxy-auth-rotate): Revoke the tokens of all containers

### `isodev egress-proxy auth rotate`

Replace the key that container tokens are derived from. Within seconds, a running proxy refuses the tokens of all existing containers and closes the connections they have open. Use it after a container's environment leaked, for example. Recreate the containers to give them new tokens.

```text
isodev egress-proxy auth rotate
```

<!-- END GENERATED REFERENCE -->
