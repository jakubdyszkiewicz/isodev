---
title: OpenCode
weight: 3
---

Run [OpenCode](https://opencode.ai) in the container. It needs credentials for your model providers.

## Set up

There are three ways to give OpenCode credentials:

| | Copy your credentials | Forward API keys | Use the egress proxy |
| --- | --- | --- | --- |
| **Providers** | Every provider you log in to with `opencode auth login` | Providers that read an API key from the environment | Providers that take an API key |
| **Credentials in the container** | In a copied file, readable by everything in the container | In the environment of commands that Isodev runs, readable by them | Never there: the proxy on the host adds them to requests |
| **Needs** | `opencode auth login` on the host | Keys exported on the host | The [egress proxy](../../egress-proxy/setup) running on the host |

{{< tabs >}}
{{< tab name="Copy your credentials" >}}
Give each container a copy of the credentials from `opencode auth login` on the host.

Run `opencode auth login` on the host first. Then use the files in [`examples/guides/opencode`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/opencode):

{{< example-file path="guides/opencode/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/opencode/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

{{< example-file path="guides/opencode/hooks/copy-opencode-auth.sh" lang="sh" name="~/.config/isodev/hooks/copy-opencode-auth.sh" >}}

Each container gets a copy of the credentials, so its sessions and data stay private to it. After logging in again on the host, run `isodev up --recreate` to copy the new credentials.

### Trade-off

Anything in the container can read the credentials, including the agent and the tools it runs, and use them elsewhere.
{{< /tab >}}
{{< tab name="Forward API keys" >}}
Export API keys on the host, and Isodev passes them to the commands it runs in the container.

Use the files in [`examples/guides/opencode-forward-keys`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/opencode-forward-keys), and list the variables of the providers you use:

{{< example-file path="guides/opencode-forward-keys/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/opencode-forward-keys/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

Export the keys where you run Isodev, such as in your shell profile:

```sh
export ANTHROPIC_API_KEY=...
```

Variables in `forward_env_vars` are passed to the commands and shells that Isodev starts in the container: `isodev exec`, `isodev enter`, and Paseo and Zed agents. Unset variables are skipped. For Paseo, the variables must be set in the environment that the Paseo daemon starts with.

### Trade-off

Anything that the agent runs can read the keys from its environment, and use them elsewhere until you revoke them.
{{< /tab >}}
{{< tab name="Use the egress proxy" >}}
Keep the API keys on the host. OpenCode in the container sends placeholders, and the [egress proxy](../../egress-proxy) replaces them with the real keys.

Start the proxy as described in [Set up](../../egress-proxy/setup#start-the-proxy). Then use the files in [`examples/guides/opencode-egress-proxy`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/opencode-egress-proxy). They set up [OpenCode Go](https://opencode.ai/docs/go/), which takes its key as a bearer token for some models and in `X-Api-Key` for others:

{{< example-file path="guides/opencode-egress-proxy/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/opencode-egress-proxy/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

Store the key:

```sh
isodev egress-proxy ca rotate               # The CA must cover opencode.ai
isodev egress-proxy api-key set opencode-go
isodev egress-proxy api-key status
```

`ca rotate` is needed once, if the proxy created its CA before `opencode.ai` was in the configuration; see [The CA](../../egress-proxy/security#the-ca).

### Other providers

Anthropic and OpenAI API keys use the proxy's built-in services. Store the key, and add its placeholder to `environment`:

| Provider | Store the key with | Placeholder |
| --- | --- | --- |
| Anthropic | `isodev egress-proxy claude set api-key` | `ANTHROPIC_API_KEY` |
| OpenAI | `isodev egress-proxy codex set api-key` | `OPENAI_API_KEY` |

```yaml
environment:
  ANTHROPIC_API_KEY: isodev-egress-proxy
  OPENAI_API_KEY: isodev-egress-proxy
```

For any other provider that takes an API key, add an entry to `egress_proxy.api_keys` with its hosts and headers, as for OpenCode Go above, and set the variable that OpenCode reads its key from to a placeholder. See [API keys and OAuth](../../egress-proxy/api-keys-and-oauth).

Logins that OpenCode keeps in its own `auth.json`, rather than API keys, aren't handled by the proxy; use **Copy your credentials** for those.

### Trade-off

The container can use the keys, but can't read them. An agent can still spend your API credit while the container runs, but it can't copy a key out and use it elsewhere or later. See the proxy's [trade-offs](../../egress-proxy/security#trade-offs).
{{< /tab >}}
{{< /tabs >}}

## Use it

```sh
isodev up --recreate
isodev exec opencode
```

## ADE integrations

### Paseo

With [Paseo](../../integrations/paseo), install the provider and choose **OpenCode ACP (Isodev)**:

```sh
isodev int paseo install-provider --type=opencode-acp
paseo reload --json
```

### Zed

With [Zed](../../integrations/zed#acp-agents), run `isodev int zed install-provider --type=opencode-acp`.
