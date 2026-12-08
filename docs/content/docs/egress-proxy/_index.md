---
title: Egress proxy
weight: 8
---

The egress proxy keeps credentials out of containers. It runs on the host, and containers send their HTTPS requests through it. For the services you set up, it adds the credential to each request on the way out, so an agent in a container can use your GitHub token, your Claude or Codex subscription and your signing key without being able to read them.

It is optional. Each guide that needs a credential shows both ways: mounting the credential into the container, or keeping it in the proxy.

| Credential | Guide |
| --- | --- |
| A GitHub token for `gh` and Git over HTTPS | [GitHub authentication](../guides/github) |
| A Claude subscription token or API key | [Claude Code](../guides/claude-code) |
| A ChatGPT subscription login or OpenAI API key | [Codex](../guides/codex) |
| API keys of model providers | [OpenCode](../guides/opencode) |
| An SSH key that signs Git commits | [Commit signing](../guides/commit-signing) |
| API keys and OAuth logins of any other service | [API keys and OAuth](api-keys-and-oauth) |

For the rare credential that has to be in the container itself, [credential helpers](credential-helpers) release one on request, after you approve it.

## How it works

Containers use the proxy as their HTTPS proxy, so every HTTPS connection goes to it first.

- **A host with a stored credential is intercepted.** The proxy decrypts the request with a certificate from its own certificate authority (CA), replaces the credential header, and forwards the request over a new TLS connection that it verifies as usual.
- **Every other host is tunnelled.** The proxy passes the encrypted bytes along and can't read them. Connections to the host's own loopback and link-local addresses are refused.

The proxy only serves containers that Isodev created: each one has a [token](security#container-tokens) of its own, and requests without one are refused.

## Where credentials are stored

Credentials are stored in the **macOS Keychain**, in items that only the `isodev` binary can read: any other program that asks for them makes macOS prompt you. Isodev doesn't use the `security` command, because items created with it are readable by everything that runs it. On **Linux**, they are files in `~/.config/isodev/secrets/` that only your user can read.

You enter each credential once, and the proxy reads it when a request needs it. A credential that you store, replace or delete takes effect within seconds, without a restart.

{{< cards >}}
  {{< card link="setup" title="Set up" subtitle="Run the proxy and point containers at it." >}}
  {{< card link="api-keys-and-oauth" title="API keys and OAuth" subtitle="Credentials for any service that takes a key or an OAuth token." >}}
  {{< card link="credential-helpers" title="Credential helpers" subtitle="Release a short-lived credential to a container, after you approve it." >}}
  {{< card link="security" title="Security" subtitle="Container tokens, the CA and the trade-offs." >}}
{{< /cards >}}
