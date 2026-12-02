---
title: Tailscale (userspace)
weight: 14
---

Put each container on your [Tailscale](https://tailscale.com) network without extra Docker permissions. Tailscale runs with [userspace networking](https://tailscale.com/kb/1112/userspace-networking): your other devices can reach servers in the container, and programs in the container reach your tailnet through an HTTP proxy.

The [Tailscale](../tailscale) guide instead gives the container a network device, so every program reaches your tailnet directly, but needs the `NET_ADMIN` capability and the `/dev/net/tun` device.

## Create an auth key

Create a reusable, ephemeral, pre-approved and tagged auth key, as in the [Tailscale](../tailscale#create-an-auth-key) guide, and save it as `~/.config/isodev/tailscale-auth-key`, readable only by you (`chmod 600`).

## Set up

Use the files in [`examples/guides/tailscale-userspace`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/tailscale-userspace):

{{< example-file path="guides/tailscale-userspace/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/tailscale-userspace/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

{{< example-file path="guides/tailscale-userspace/hooks/tailscale.sh" lang="sh" name="~/.config/isodev/hooks/tailscale.sh" >}}

The hook runs whenever Isodev starts the container, and Tailscale's state is in a [private volume](../../configuration#volumessource), so the container keeps its device, name and address across `isodev stop`, `isodev up` and `isodev up --recreate`. See [Tailscale](../tailscale#set-up) for how the device is removed.

## Use it

```sh
isodev up --recreate
isodev exec tailscale status
```

Each container joins as a device named after its container, `isodev-<hash>`; `isodev ls` shows which workspace it belongs to.

### Reach the container

Servers in the container are reachable at the address from `isodev exec tailscale ip -4`, or at the device name with [MagicDNS](https://tailscale.com/kb/1081/magicdns). Tailscale passes each incoming connection to the same port on the container's loopback address, so a server must listen on `127.0.0.1`, `0.0.0.0` or `::`. A server that listens only on `::1` isn't reachable; some servers do that when told to listen on `localhost`.

### Reach your tailnet

Programs in the container don't reach your tailnet on their own. To send their HTTP and HTTPS requests through Tailscale's proxy, add to `config.yaml`:

```yaml
environment:
  http_proxy: http://localhost:1055
  https_proxy: http://localhost:1055
  HTTP_PROXY: http://localhost:1055
  HTTPS_PROXY: http://localhost:1055
  no_proxy: localhost,127.0.0.1,::1
  NO_PROXY: localhost,127.0.0.1,::1
```

Tools read either the lowercase or the uppercase names; curl ignores `HTTP_PROXY`. The proxy reaches tailnet devices by address or MagicDNS name, and sends other requests on to the internet, so the variables can stay set. Run `isodev up --recreate` to apply them.

For other connections, such as SSH, use `tailscale nc`:

```sh
ssh -o ProxyCommand='tailscale nc %h %p' my-server
```

## Trade-offs

- **Outbound traffic needs the proxy.** Only programs that use the proxy variables, or `tailscale nc`, reach your tailnet. With the variables set, programs reach the internet through Tailscale too, so they can't while `tailscaled` is stopped. MagicDNS names resolve only through the proxy.
- **Containers are on your tailnet.** Use the key's tag in your access rules to limit what they can reach, and who can reach them.
- **Without an ephemeral key, removed containers stay on the tailnet** as offline devices until you remove them in the admin console.
