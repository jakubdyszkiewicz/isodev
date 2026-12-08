---
title: Codex
weight: 2
---

Run [Codex](https://github.com/openai/codex) in the container. It needs your ChatGPT login or an OpenAI API key.

## Set up

There are three ways to give Codex a credential:

| | Mount your login | Forward an API key | Use the egress proxy |
| --- | --- | --- | --- |
| **Credential** | The login from `codex login` | An OpenAI API key | A ChatGPT login or an OpenAI API key |
| **The credential in the container** | In a mounted file, readable by everything in the container | In the environment of commands that Isodev runs, readable by them | Never there: the proxy on the host adds it to requests |
| **Configuration and sessions** | Shared with the host | Private to each container | Private to each container |
| **Needs** | A mount | A key exported on the host | The [egress proxy](../../egress-proxy/setup) running on the host |

{{< tabs >}}
{{< tab name="Mount your login" >}}
Share the host's `~/.codex` with the container: your login, configuration and sessions.

Run `codex login` on the host first; it stores the login in `~/.codex/auth.json`. Then use the files in [`examples/guides/codex`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/codex):

{{< example-file path="guides/codex/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/codex/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

Because the whole `~/.codex` directory is shared, token refreshes in a container also update the host.

### Trade-offs

- **Anything in the container can read your login,** including the agent and the tools it runs. The refresh token in `auth.json` keeps working elsewhere until it is used or revoked.
- **The container can modify your Codex configuration.** It can read and change everything in `~/.codex`, including sessions and `config.toml`. Mount a separate directory with only a copy of `auth.json` if you need stronger separation; token refreshes then stay in the container.
{{< /tab >}}
{{< tab name="Forward an API key" >}}
Export an OpenAI API key on the host, and Isodev passes it to the commands it runs in the container.

Use the files in [`examples/guides/codex-forward-key`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/codex-forward-key):

{{< example-file path="guides/codex-forward-key/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/codex-forward-key/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

Create a key on the OpenAI platform, and export it where you run Isodev, such as in your shell profile:

```sh
export OPENAI_API_KEY=...
```

Variables in `forward_env_vars` are passed to the commands and shells that Isodev starts in the container: `isodev exec`, `isodev enter`, and Paseo and Zed agents. For Paseo, the variable must be set in the environment that the Paseo daemon starts with.

### Trade-off

Anything that the agent runs can read the key from its environment, and use it elsewhere until you revoke it.
{{< /tab >}}
{{< tab name="Use the egress proxy" >}}
Keep the login on the host. The [egress proxy](../../egress-proxy) holds a ChatGPT login of its own, refreshes it, and adds it to Codex's requests to `chatgpt.com`.

Start the proxy as described in [Set up](../../egress-proxy/setup#start-the-proxy). Then use the files in [`examples/guides/codex-egress-proxy`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/codex-egress-proxy):

{{< example-file path="guides/codex-egress-proxy/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/codex-egress-proxy/hooks/create-codex-auth.sh" lang="sh" name="~/.config/isodev/hooks/create-codex-auth.sh" >}}

{{< example-file path="guides/codex-egress-proxy/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

Log in:

```sh
isodev egress-proxy codex oauth-login           # Opens the ChatGPT login in your browser
isodev egress-proxy codex status
```

`oauth-login` signs in the way `codex login` does and stores the result with the proxy's other credentials; nothing is written to `~/.codex`. It listens on `localhost:1455` until ChatGPT redirects back, which is the port Codex itself uses, so don't log in with both at once.

A ChatGPT login is not one token but a set: an access token, an ID token, and a refresh token that changes every time it is used. That is why the proxy has a login of its own. If it shared one with Codex on the host, whichever refreshed second would be logged out.

The `on_create` script downloads an `auth.json` for the container that names the same account but whose tokens have no signature, so they authenticate nothing. The proxy replaces them in requests, and when Codex in the container refreshes them, the proxy answers instead of OpenAI.

{{< callout type="warning" >}}
Don't combine this with the `~/.codex` mount from **Mount your login**. The script would write its `auth.json` to the host's `~/.codex`, replacing your host login with one that authenticates nothing.
{{< /callout >}}

### With an API key

Store the key, and set `OPENAI_API_KEY` in the container to a placeholder. Codex sends it to `api.openai.com`, and the proxy replaces it with the stored key:

```sh
isodev egress-proxy codex set api-key           # An API key from the OpenAI platform
```

```yaml
environment:
  OPENAI_API_KEY: isodev-egress-proxy
```

`isodev egress-proxy codex delete oauth-login` or `delete api-key` removes a stored credential.

### Trade-off

The container can use the login, but can't read it. An agent can still spend your subscription or API credit while the container runs, but it can't copy the credential out and use it elsewhere or later. See the proxy's [trade-offs](../../egress-proxy/security#trade-offs).
{{< /tab >}}
{{< /tabs >}}

## Use it

```sh
isodev up --recreate
isodev exec codex
```

## ADE integrations

### Paseo

With [Paseo](../../integrations/paseo), install the provider and choose **Codex (Isodev)**. The provider runs Codex with approvals disabled and full access inside the container.

```sh
isodev int paseo install-provider --type=codex
paseo reload --json
```

### Zed

With [Zed](../../integrations/zed#acp-agents), run `isodev int zed install-provider --type=codex`. Zed uses the `codex-acp` adapter from the last step of the Dockerfile.
