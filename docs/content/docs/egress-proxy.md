---
title: Egress proxy
weight: 8
---

The egress proxy keeps credentials out of containers. It runs on the host, and containers send their HTTPS requests through it. For the services you set up, it adds the credential to each request on the way out, so an agent in a container can use your GitHub token, your Claude or Codex subscription and your signing key without being able to read them.

It is optional and handles:

- **GitHub:** a token for `gh` and Git over HTTPS.
- **Claude Code:** the subscription token from `claude setup-token`, or an API key.
- **Codex:** a ChatGPT subscription login, or an OpenAI API key.
- **Other API keys:** any service that takes a key in a header, such as OpenCode Go.
- **Git commit signing:** with an SSH key, and only signing.
- **OAuth services:** any service that takes an OAuth access token, such as an AI gateway.

For the rare credential that has to be in the container itself, [credential helpers](#credential-helpers) release one on request, after you approve it.

## How it works

Containers use the proxy as their HTTPS proxy, so every HTTPS connection goes to it first.

- **A host with a stored credential is intercepted.** The proxy decrypts the request with a certificate from its own certificate authority (CA), replaces the credential header, and forwards the request over a new TLS connection that it verifies as usual.
- **Every other host is tunnelled.** The proxy passes the encrypted bytes along and can't read them. Connections to the host's own loopback and link-local addresses are refused.

The proxy only serves containers that Isodev created: each one has a [token](#container-tokens) of its own, and requests without one are refused.

Credentials are stored in the **macOS Keychain**, in items that only the `isodev` binary can read: any other program that asks for them makes macOS prompt you. Isodev doesn't use the `security` command, because items created with it are readable by everything that runs it. On **Linux**, they are files in `~/.config/isodev/secrets/` that only your user can read.

You enter each credential once, and the proxy reads it when a request needs it. A credential that you store, replace or delete takes effect within seconds, without a restart.

## Set up

Use the files in [`examples/guides/egress-proxy`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/egress-proxy), or merge them into your configuration as described in [Combine guides](../guides#combine-guides). The signing script must be executable; copying the directory keeps its mode.

{{< example-file path="guides/egress-proxy/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/egress-proxy/hooks/trust-ca.sh" lang="sh" name="~/.config/isodev/hooks/trust-ca.sh" >}}

{{< example-file path="guides/egress-proxy/hooks/credentials.sh" lang="sh" name="~/.config/isodev/hooks/credentials.sh" >}}

{{< example-file path="guides/egress-proxy/bin/isodev-ssh-sign" lang="sh" name="~/.config/isodev/bin/isodev-ssh-sign" >}}

{{< example-file path="guides/egress-proxy/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

Then start the proxy, store the credentials you want, and recreate your containers:

```sh
isodev egress-proxy install    # Start the proxy now and every time you log in
isodev egress-proxy github set token
isodev up --recreate
isodev exec gh auth status
```

`isodev egress-proxy serve` runs the proxy in the foreground instead, and `isodev egress-proxy uninstall` removes the service. On macOS the service logs to `~/Library/Logs/isodev/egress-proxy.log`: one line for each request that got a credential, without headers or query strings.

With `egress_proxy.enabled: true`, Isodev sets `HTTPS_PROXY`, `NO_PROXY` and `ISODEV_EGRESS_PROXY_URL` in new containers. The URLs include the container's [token](#container-tokens). The rest is in the example's files: the `on_start` script makes the container trust the proxy's CA, and the `on_create` script sets up commit signing and Codex.

## Credentials

Commands that read a credential take it from standard input, never from an argument, so it doesn't end up in your shell history or in the process list. On a terminal they prompt without showing what you paste.

### GitHub

```sh
isodev egress-proxy github set token    # Paste the token at the prompt
isodev egress-proxy github status       # Ask GitHub who the token belongs to
isodev egress-proxy github delete token
```

Use a [fine-grained personal access token](https://github.com/settings/personal-access-tokens) limited to the repositories and permissions the containers need. The proxy adds it to every request to `github.com`, `gist.github.com`, `api.github.com` and `uploads.github.com`.

`gh` refuses to run without a token, so the example sets `GH_TOKEN` to a placeholder. Git needs no credential helper: use HTTPS remotes.

### Claude Code

The proxy holds a subscription token, an API key, or both:

```sh
claude setup-token                              # On the host; prints a subscription token
isodev egress-proxy claude set oauth-token
isodev egress-proxy claude set api-key          # Or an API key from the Claude Console
isodev egress-proxy claude status               # Which of them are stored
isodev egress-proxy claude delete oauth-token
```

Claude Code in the container decides which one a request uses, by the placeholder you give it:

| In the container | Claude Code sends | The proxy replaces it with |
| --- | --- | --- |
| `CLAUDE_CODE_OAUTH_TOKEN` | `Authorization` | the OAuth token |
| `ANTHROPIC_API_KEY` | `X-Api-Key` | the API key |

The example sets `CLAUDE_CODE_OAUTH_TOKEN`. Set only one of the two: with both, Claude Code picks one itself.

The credentials are only ever sent by Claude Code: the proxy replaces them in Claude Code's own requests to `api.anthropic.com`, and Isodev never calls the Claude API with them. That is why `claude status` only says what is stored. To see whether a credential works, run `isodev exec claude`.

### Codex

The proxy holds a ChatGPT subscription login, an OpenAI API key, or both:

```sh
isodev egress-proxy codex oauth-login           # Opens the ChatGPT login in your browser
isodev egress-proxy codex set api-key           # Or an API key from the OpenAI platform
isodev egress-proxy codex status
isodev egress-proxy codex delete oauth-login
```

**With a subscription,** `oauth-login` signs in the way `codex login` does and stores the result in the Keychain; nothing is written to `~/.codex`. It listens on `localhost:1455` until ChatGPT redirects back, which is the port Codex itself uses, so don't log in with both at once.

A ChatGPT login is not one token but a set: an access token, an ID token, and a refresh token that changes every time it is used. That is why the proxy has a login of its own. If it shared one with Codex on the host, whichever refreshed second would be logged out.

The proxy refreshes the login and adds it to requests to `chatgpt.com`. The `on_create` script downloads an `auth.json` for the container that names the same account but whose tokens have no signature, so they authenticate nothing. When Codex in the container refreshes them, the proxy answers instead of OpenAI.

**With an API key,** set `OPENAI_API_KEY` in the container to a placeholder. Codex sends it to `api.openai.com`, and the proxy replaces it with the stored key.

### Other API keys

For any other service that takes an API key, list its hosts and the headers that carry the key in `egress_proxy.api_keys`. This is [OpenCode Go](https://opencode.ai/docs/go/), which takes its key as a bearer token for some models and in `X-Api-Key` for others:

```yaml
egress_proxy:
  enabled: true
  api_keys:
    - name: opencode-go
      hosts: [opencode.ai]
      modify_headers:
        replace:
          - name: Authorization
            value: "Bearer {token}"
          - name: X-Api-Key
            value: "{token}"
environment:
  OPENCODE_API_KEY: isodev-egress-proxy   # A placeholder
```

```sh
isodev egress-proxy ca rotate               # The CA must cover the new host
isodev egress-proxy api-key set opencode-go
isodev egress-proxy api-key status
isodev up --recreate
```

[`modify_headers`](#modify_headers) says how the key gets into requests. With `replace`, as here, the client decides how it authenticates, and a request without a credential, such as loading a public page on the same host, doesn't get your key.

GitHub, Claude and Codex have their own commands, and their hosts can't be listed here.

### Commit signing

```sh
ssh-keygen -t ed25519 -f ~/.ssh/isodev_signing -C "isodev signing"
isodev egress-proxy ssh import-key ~/.ssh/isodev_signing
isodev egress-proxy ssh status          # Prints the public key
rm ~/.ssh/isodev_signing                # The key now lives in the Keychain
```

Add the public key to GitHub as a [signing key](https://github.com/settings/keys) so that commits show as verified.

In the container, Git calls `isodev-ssh-sign`, which sends the commit to the proxy and gets the signature back. The proxy only signs in the `git` namespace of the SSH signature format. Such a signature can't log in to a server or push, so use a key that is only for signing, not the one you authenticate with.

### OAuth services

For a service that takes an OAuth access token, describe it in `egress_proxy.oauth`:

```yaml
egress_proxy:
  enabled: true
  oauth:
    - name: ai-gateway
      hosts: [ai-gateway.example.com]
      login:
        issuer: https://login.example.com
        client_id: xyz
        audience: api://asdf
        scope: scope1 scope2 offline_access
        redirect_url: http://localhost:9876/callback
      modify_headers:
        set:
          - name: Authorization
            value: "Bearer {token}"
        remove: [X-Api-Key]
```

Then log in:

```sh
isodev egress-proxy ca rotate           # The CA must cover the new hosts
isodev egress-proxy oauth login ai-gateway
isodev egress-proxy oauth status
isodev up --recreate
```

`oauth login` uses the settings under `login`: the authorization code flow with PKCE, as a public client without a secret. It opens the issuer's login page in your browser and listens on `redirect_url` only until the issuer redirects back. The proxy then adds the access token to requests to the service's hosts and refreshes it when it expires. Without a refresh token, which issuers usually give for the `offline_access` scope, you log in again when the access token expires.

[`modify_headers`](#modify_headers) says how the token gets into requests: here, every request gets an `Authorization` header, and the placeholder `X-Api-Key` that the client insists on sending is dropped. Every field is in the [configuration reference](../configuration#egress_proxy).

### `modify_headers`

API keys and OAuth services put their credential into requests the same way, with three lists. In each value, `{token}` stands for the key or the access token.

| List | What it does | Use it when |
| --- | --- | --- |
| `replace` | Sets a header only in requests that already have it, whatever its value. | The client sends a placeholder in the right header. This is the usual case. |
| `set` | Sets a header on every request to the hosts. | The client can't send the header the service wants. |
| `remove` | Removes a header from every request. | The client insists on a header the service must not get, next to one from `set`. |

Prefer `replace`. With `set`, every request to the hosts carries the credential, also one that asked for none, so use it only for hosts that serve nothing but the API.

A header can appear in one list only, and a service needs at least one header under `replace` or `set`. Services are lists of entries with a unique `name`, which is what the commands take. If a rule applies to a request and no credential is stored, or the login has expired and can't be refreshed, the request fails with a message that says what to run.

## Credential helpers

Some credentials can't stay on the host. A `docker build` inside a container is the usual case: the build runs in its own environment, where the proxy settings and the CA don't reach without changing the Dockerfile, so a token for a package registry has to be passed in as a value.

A credential helper is a host command that prints such a credential. Containers ask the proxy for its output by name:

```yaml
egress_proxy:
  enabled: true
  credential_helpers:
    - name: codeartifact
      command: [/opt/homebrew/bin/aws, codeartifact, get-authorization-token,
                --domain, my-domain, --query, authorizationToken, --output, text,
                --duration-seconds, "900"]
      environment:
        AWS_PROFILE: dev
      cache: 10m
```

```sh
isodev egress-proxy credential-helper check codeartifact   # On the host: does the command work?
isodev exec isodev-credential codeartifact                 # In a container: ask for the token
```

When a container asks, a dialog on the Mac names the helper and the workspace and offers three answers:

- **Deny** refuses the request, and further requests from that workspace for a minute, without another dialog. So does leaving the dialog unanswered for two minutes.
- **Allow Once** releases the credential for this request.
- **Always Allow** also releases it for later requests from the same workspace, until the proxy restarts. Approvals are kept in memory only.

Requests that arrive while the dialog is open share its answer. With `approval: always` there is no dialog and every Isodev container gets the credential; that is the only mode on Linux, where requests to a helper without it are refused.

The command runs on the host without a shell, and a container can only name the helper: it can't add or change arguments. If the command fails, the container gets a plain error and the command's error output goes to the proxy's log. As a service, the proxy has a minimal `PATH` and none of your shell's variables, so use an absolute path and set what the command needs in `environment`.

{{< callout type="warning" >}}
A released credential is in the container. Everything there can read it, copy it and use it elsewhere until it expires, and the proxy can't take it back. Make the command print a credential that is short-lived and limited, as `--duration-seconds 900` does above, and use helpers only where the proxy can't add the credential to requests.
{{< /callout >}}

### In the container

The example mounts `isodev-credential`, which prints a helper's output and waits while you answer the dialog:

{{< example-file path="guides/egress-proxy/bin/isodev-credential" lang="sh" name="~/.config/isodev/bin/isodev-credential" >}}

Tools that call a specific program need a stand-in for it. This one answers `aws codeartifact get-authorization-token` from the helper above, so that build scripts that call `aws` work unchanged in a container without AWS credentials:

{{< example-file path="guides/egress-proxy/bin/aws-codeartifact" lang="sh" name="~/.config/isodev/bin/aws-codeartifact" >}}

Mount it as `aws`:

```yaml
volumes:
  - type: bind
    source: bin/aws-codeartifact
    target: /usr/local/bin/aws
    read_only: true
```

## Container tokens

The proxy only serves containers that Isodev created. `isodev up` gives each new container a token of its own, as the user name and password in its proxy URLs, and the proxy refuses every request without a valid one: proxied connections, and its own endpoints such as `/ssh/sign`. Other containers, other programs on the host and web pages in your browser get nothing from it. The proxy's log names the container behind each request.

A token is derived from the container's name and a key that is stored with the other secrets, so there is nothing to manage. A container can't derive another container's token. To revoke all tokens, for example after a container's environment leaked, replace the key. Within seconds the proxy refuses the old tokens and closes the connections that were opened with them:

```sh
isodev egress-proxy auth rotate
isodev up --recreate                    # In each workspace, for a new token
```

A container created before the proxy was enabled has no token; recreate it. If a tool doesn't accept a user name and password in `HTTPS_PROXY`, its requests fail with `407 Proxy Authentication Required`.

## The CA

The proxy creates its CA on first use. Its private key is stored with the other secrets, and the certificate is public: containers download it from the proxy, and `isodev egress-proxy ca export` prints it.

The CA is limited by X.509 name constraints to the hosts of the built-in services and of your OAuth services, and to their subdomains: a name constraint for `github.com` also covers `anything.github.com`. A client rejects a certificate from it for any other site. So a leaked key could be used to intercept a container's traffic to those hosts and their subdomains, and nothing else. Because the limit is part of the certificate:

- **After adding hosts to `egress_proxy.oauth`, run `isodev egress-proxy ca rotate`.** Until then, requests to the new hosts fail with a message that says so.
- **After rotating, containers must trust the new certificate.** The `on_start` script does that, so restart them with `isodev stop` and `isodev up`, or recreate them.

Tools that carry their own certificate list don't read the system's. The example points them at it with `SSL_CERT_FILE` and `NODE_EXTRA_CA_CERTS`.

## Linux

With Docker Engine on Linux, containers can't reach the host's `127.0.0.1`. They reach the host at the address of the Docker bridge, `docker0`, usually `172.17.0.1`, and that is where the proxy listens by default on Linux: `isodev config show` prints the address under `egress_proxy.listen`. Nothing needs configuring unless your setup differs, in which case set it yourself:

```yaml
egress_proxy:
  enabled: true
  listen: 172.17.0.1:9870
```

If a firewall filters traffic from containers to the host, allow the port.

Isodev makes `host.docker.internal` resolve to the host with Docker's `host-gateway`, which is that same bridge address. If `isodev up` fails with `invalid IP` for it, the Docker daemon doesn't know its gateway address; set [`host-gateway-ip`](https://docs.docker.com/reference/cli/dockerd/) in the daemon's configuration.

`isodev egress-proxy install` creates a systemd user unit; read its logs with `journalctl --user -u isodev-egress-proxy`.

Linux has no Keychain, so the secrets are files in `~/.config/isodev/secrets/` with mode `0600`. Anything that runs as your user can read them. They still stay out of containers, as long as you don't mount that directory.

## Trade-offs

- **Containers can use the credentials, but can't read them.** An agent can still do whatever the GitHub token allows and sign any commit. Limit the token's repositories and permissions as you would otherwise. What changes is that a credential can't be copied out of the container and used elsewhere or later.
- **A container's token is as readable as its environment.** Everything in the container can read it, which only lets it do what the container can do anyway. On the host, `docker inspect` shows it, so a program with access to Docker can use the proxy as that container. Keep `listen` on an address that other machines can't reach.
- **macOS asks again after an upgrade.** The Keychain ties each item to the exact binary that stored it, and Isodev's binaries aren't signed with a developer certificate, so a new version is a different program to macOS. The first time a new version reads a credential, macOS asks for your password; choose **Always Allow**. Storing the credential again with the new version also ends the prompts.
- **The proxy sees the requests it intercepts,** in full, for the hosts that have credentials. Everything else passes through encrypted.
- **Credential helpers give the credential away.** They are the exception to everything above: what a helper releases can be copied out of the container. The approval dialog tells you when that happens, not what the container does with it.
- **Only HTTPS is proxied.** Git over SSH doesn't go through the proxy and gets no credentials; use HTTPS remotes.
