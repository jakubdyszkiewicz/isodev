---
title: Set up
weight: 1
---

Start the proxy on the host, then configure containers to send HTTPS through it. The guides for [GitHub](../../guides/github), [Claude Code](../../guides/claude-code), [Codex](../../guides/codex), [OpenCode](../../guides/opencode) and [commit signing](../../guides/commit-signing) each come with a complete configuration that includes the steps below.

## Start the proxy

```sh
isodev egress-proxy install    # Start the proxy now and every time you log in
```

`isodev egress-proxy serve` runs the proxy in the foreground instead, and `isodev egress-proxy uninstall` removes the service. On macOS the service logs to `~/Library/Logs/isodev/egress-proxy.log`: one line for each request that got a credential, without headers or query strings. On Linux, see [below](#linux).

The proxy reads `egress_proxy` from the same `~/.config/isodev/config.yaml` as the rest of Isodev.

## Configure containers

These files are the part that every guide shares; to add the proxy to your own configuration, merge them as described in [Combine guides](../../guides#combine-guides). They are in [`examples/guides/egress-proxy`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/egress-proxy).

{{< example-file path="guides/egress-proxy/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/egress-proxy/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

With `egress_proxy.enabled: true`, Isodev sets `HTTPS_PROXY`, `NO_PROXY` and `ISODEV_EGRESS_PROXY_URL` in new containers. The URLs include the container's [token](../security#container-tokens).

Isodev also makes the container [trust the proxy's CA](#trust-in-the-proxys-ca). The `isodev-credential` mount is for [credential helpers](../credential-helpers).

Containers created before you enabled the proxy don't use it; recreate them:

```sh
isodev up --recreate
```

## Trust in the proxy's CA

To add a credential to a request, the proxy decrypts it with a certificate from its own [CA](../security#the-ca). That only works if the container accepts the proxy's certificates, so Isodev makes it trust the CA. Each time it creates or starts the container, before your scripts run, it:

1. Writes the CA certificate to `/usr/local/share/isodev/egress-proxy-ca.crt`.
2. Adds it to the system's trust store with `update-ca-certificates` or `update-ca-trust`, if the image has either; the image needs the `ca-certificates` package. Otherwise it warns.
3. Writes `/usr/local/share/isodev/ca-certificates.crt`: the system's certificates and the proxy's.

New containers also get `NODE_EXTRA_CA_CERTS`, pointing at the certificate, and `SSL_CERT_FILE`, pointing at the combined file, for tools that carry their own certificate list instead of reading the system's: Node.js and Bun tools, such as Claude Code and OpenCode, and Codex. Values you set in `environment` win.

What this means: programs in the container accept certificates from the proxy, but only for the hosts of the proxy's services, because the CA can't issue certificates for any other site. The CA's private key stays on the host. See [Security](../security#the-ca).

### Turn it off

If your image sets up trust itself, turn it off and recreate your containers, because the variables are set when a container is created:

```yaml
egress_proxy:
  enabled: true
  trust_ca: false
```

The container then trusts the CA only if you set that up, for example with the certificate from `isodev egress-proxy ca export`, or from `$ISODEV_EGRESS_PROXY_URL/ca.crt` in the container. Without it, requests to the hosts that have credentials fail their certificate check; other hosts still work.

## Store credentials

Each guide says which command stores its credential, such as `isodev egress-proxy github set token`. Commands that read a credential take it from standard input, never from an argument, so it doesn't end up in your shell history or in the process list. On a terminal they prompt without showing what you paste.

All commands are in the [command reference](../../commands#isodev-egress-proxy).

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
