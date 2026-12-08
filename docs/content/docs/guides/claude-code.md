---
title: Claude Code
weight: 1
---

Run [Claude Code](https://claude.com/claude-code) in the container. It needs your Claude login.

## Set up

There are three ways to give Claude Code your login:

| | Mount your login | Forward a token | Use the egress proxy |
| --- | --- | --- | --- |
| **Hosts** | Linux; macOS keeps the login in the Keychain | Linux and macOS | Linux and macOS |
| **The login in the container** | In a mounted file, readable by everything in the container | In the environment of commands that Isodev runs, readable by them | Never there: the proxy on the host adds it to requests |
| **Settings and transcripts** | Shared with the host | Private to each container; you can still [share transcripts](#share-transcripts) | Private to each container; you can still [share transcripts](#share-transcripts) |
| **Needs** | A mount | A token exported on the host | The [egress proxy](../../egress-proxy/setup) running on the host |

{{< tabs >}}
{{< tab name="Mount your login" >}}
Share the host's `~/.claude` with the container: your login, settings and transcripts.

Run `claude` once on the host first, so that `~/.claude` exists. Then use the files in [`examples/guides/claude-code`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/claude-code):

{{< example-file path="guides/claude-code/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/claude-code/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

On Linux, `claude` stores its login in `~/.claude/.credentials.json`, which the mount provides. Token refreshes are shared through the same file.

On macOS, Claude Code keeps the login in the Keychain, so the mount provides settings and transcripts but no login. Add one of the other two ways for the login.

### Trade-offs

- **Anything in the container can read your login,** including the agent and the tools it runs, and use it elsewhere until it expires.
- **The container can modify your Claude configuration.** It can read all host transcripts and memory, and write settings, hooks, skills and plugins that host Claude sessions will load.
- **`~/.claude.json` is not shared.** Claude Code replaces that file by renaming it, which breaks single-file bind mounts, so each container keeps its own.
- **Plugin paths may break.** `~/.claude/plugins` records absolute host paths, which only resolve in the container if your host home is also `/root`.
{{< /tab >}}
{{< tab name="Forward a token" >}}
Export a token on the host, and Isodev passes it to the commands it runs in the container.

Use the files in [`examples/guides/claude-code-forward-token`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/claude-code-forward-token):

{{< example-file path="guides/claude-code-forward-token/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/claude-code-forward-token/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

Create a subscription token, or use an API key from the Claude Console, and export it where you run Isodev, such as in your shell profile:

```sh
claude setup-token                              # On the host; prints a subscription token
export CLAUDE_CODE_OAUTH_TOKEN=...              # Or: export ANTHROPIC_API_KEY=...
```

Variables in `forward_env_vars` are passed to the commands and shells that Isodev starts in the container: `isodev exec`, `isodev enter`, and Paseo and Zed agents. For Paseo, the variable must be set in the environment that the Paseo daemon starts with.

### Trade-off

Anything that the agent runs can read the token from its environment, and use it elsewhere until it expires. `claude setup-token` prints a long-lived token.
{{< /tab >}}
{{< tab name="Use the egress proxy" >}}
Keep the login on the host. Claude Code in the container sends a placeholder, and the [egress proxy](../../egress-proxy) replaces it with the real credential in requests to `api.anthropic.com`.

Start the proxy as described in [Set up](../../egress-proxy/setup#start-the-proxy). Then use the files in [`examples/guides/claude-code-egress-proxy`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/claude-code-egress-proxy):

{{< example-file path="guides/claude-code-egress-proxy/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/claude-code-egress-proxy/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

Store a subscription token, an API key, or both:

```sh
claude setup-token                              # On the host; prints a subscription token
isodev egress-proxy claude set oauth-token      # Paste it at the prompt
isodev egress-proxy claude set api-key          # Or an API key from the Claude Console
isodev egress-proxy claude status               # Which of them are stored
isodev egress-proxy claude delete oauth-token
```

The placeholder you give Claude Code in the container decides which one a request uses:

| In the container | Claude Code sends | The proxy replaces it with |
| --- | --- | --- |
| `CLAUDE_CODE_OAUTH_TOKEN` | `Authorization` | the subscription token |
| `ANTHROPIC_API_KEY` | `X-Api-Key` | the API key |

The example sets `CLAUDE_CODE_OAUTH_TOKEN`. Set only one of the two: with both, Claude Code picks one itself.

The credentials are only ever sent by Claude Code: the proxy replaces them in Claude Code's own requests, and Isodev never calls the Claude API with them. That is why `claude status` only says what is stored. To see whether a credential works, run `isodev exec claude`.

### Trade-off

The container can use the login, but can't read it. An agent can still spend your subscription or API credit while the container runs, but it can't copy the credential out and use it elsewhere or later. See the proxy's [trade-offs](../../egress-proxy/security#trade-offs).
{{< /tab >}}
{{< /tabs >}}

## Use it

```sh
isodev up --recreate
isodev exec claude
```

## ADE integrations

### Paseo

With [Paseo](../../integrations/paseo), install the provider and choose **Claude (Isodev)**:

```sh
isodev int paseo install-provider --type=claude
paseo reload --json
```

Paseo restores and rewinds conversations from the transcripts on the host; with **Forward a token** or **Use the egress proxy**, [share them](#share-transcripts).

## Share transcripts

With **Forward a token** or **Use the egress proxy**, each container keeps its own `~/.claude`, which is removed with the container. [ADEs](#ade-integrations), such as Paseo, read Claude transcripts from the host's `~/.claude/projects` to restore and rewind conversations. For those to work, share that directory alone:

```yaml
volumes:
  - type: bind
    source: ~/.claude/projects
    target: /root/.claude/projects
```

Run `claude` once on the host first, so that the directory exists. Settings, memory, plugins and the login stay separate.

### Trade-off

The directory holds the transcripts of all your projects, so the container can read and change every one of them, not only those of its own workspace.

## Skip permission prompts

Containers run as `root`, and Claude Code refuses `--dangerously-skip-permissions` as root unless `IS_SANDBOX` is set. To use the flag, add the variable to your configuration:

```yaml
environment:
  IS_SANDBOX: "1"
```

{{< callout type="warning" >}}
Without permission prompts, the agent runs every command it decides to, with everything the container can reach: the workspace, the mounted directories, the credentials and the network. A container isn't a sandbox for untrusted code; see [Security](../../security).
{{< /callout >}}
