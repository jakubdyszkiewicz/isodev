---
title: Security
weight: 4
---

What the proxy protects against, and what it doesn't. For Isodev as a whole, see [Security](../../security).

## Container tokens

The proxy only serves containers that Isodev created. `isodev up` gives each new container a token of its own, as the user name and password in its proxy URLs, and the proxy refuses every request without a valid one: proxied connections, and its own endpoints such as `/ssh/sign`. Other containers, other programs on the host and web pages in your browser get nothing from it. The proxy's log names the container behind each request.

A token is derived from the container's name and a key that is stored with the other secrets, so there is nothing to manage. A container can't derive another container's token. To revoke all tokens, for example after a container's environment leaked, replace the key. Within seconds the proxy refuses the old tokens and closes the connections that were opened with them:

```sh
isodev egress-proxy auth rotate
isodev up --recreate                    # In each workspace, for a new token
```

A container created before the proxy was enabled has no token; recreate it. If a tool doesn't accept a user name and password in `HTTPS_PROXY`, its requests fail with `407 Proxy Authentication Required`.

## The CA

The proxy creates its CA on first use. Its private key is stored with the other secrets and never leaves the host. The certificate is public: Isodev copies it into containers, and `isodev egress-proxy ca export` prints it.

The CA is limited by X.509 name constraints to the hosts of the built-in services and of your [API key and OAuth services](../api-keys-and-oauth), and to their subdomains: a name constraint for `github.com` also covers `anything.github.com`. A client rejects a certificate from it for any other site. So a leaked key could be used to intercept a container's traffic to those hosts and their subdomains, and nothing else. Because the limit is part of the certificate:

- **After adding hosts to `egress_proxy.api_keys` or `egress_proxy.oauth`, run `isodev egress-proxy ca rotate`.** Until then, requests to the new hosts fail with a message that says so.
- **After rotating, containers must trust the new certificate.** Isodev installs it each time it starts a container, so restart them with `isodev stop` and `isodev up`, or recreate them.

Containers trust the CA because Isodev [sets that up](../setup#trust-in-the-proxys-ca) when you enable the proxy. Enabling it is the decision to let the proxy read the requests it adds credentials to; trusting the CA is what makes that work, and it gives the container nothing it could misuse: the private key stays on the host.

Two things to keep in mind:

- **The name constraints only protect clients that check them.** Current OpenSSL, Go, Node.js and Rust's rustls do; very old or unusual TLS libraries might not.
- **Everything in the container goes through the proxy,** not only the agent. A test that calls `api.github.com` gets your token added too.

## Trade-offs

- **Containers can use the credentials, but can't read them.** An agent can still do whatever the GitHub token allows and sign any commit. Limit the token's repositories and permissions as you would otherwise. What changes is that a credential can't be copied out of the container and used elsewhere or later.
- **A container's token is as readable as its environment.** Everything in the container can read it, which only lets it do what the container can do anyway. On the host, `docker inspect` shows it, so a program with access to Docker can use the proxy as that container. Keep `listen` on an address that other machines can't reach.
- **macOS asks again after an upgrade.** The Keychain ties each item to the exact binary that stored it, and Isodev's binaries aren't signed with a developer certificate, so a new version is a different program to macOS. The first time a new version reads a credential, macOS asks for your password; choose **Always Allow**. Storing the credential again with the new version also ends the prompts.
- **The proxy sees the requests it intercepts,** in full, for the hosts that have credentials. Everything else passes through encrypted.
- **Credential helpers give the credential away.** They are the exception to everything above: what a helper releases can be copied out of the container. The approval dialog tells you when that happens, not what the container does with it.
- **Only HTTPS is proxied.** Git over SSH doesn't go through the proxy and gets no credentials; use HTTPS remotes.
