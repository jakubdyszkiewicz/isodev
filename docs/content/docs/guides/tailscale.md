---
title: Tailscale
weight: 11
aliases: [/docs/guides/tailscale-userspace/]
---

Put each container on your [Tailscale](https://tailscale.com) network. You can then reach servers running in a container from your other devices, and the container can reach services on your tailnet.

## Create an auth key

In the Tailscale admin console, [generate an auth key](https://login.tailscale.com/admin/settings/keys) that is:

- **Reusable**, so every container can use it.
- **Ephemeral**, so Tailscale removes a container's device 30 to 60 minutes after it goes offline, for example after `isodev down`.
- **Pre-approved** and **tagged**, for example with `tag:isodev`, so you can control what the containers reach with access rules.

Save it as `~/.config/isodev/tailscale-auth-key`, readable only by you (`chmod 600`).

## Set up

There are two ways to run Tailscale in the container:

| | Network device | Userspace networking |
| --- | --- | --- |
| **Programs in the container reach your tailnet** | Directly | Through an HTTP proxy, or `tailscale nc` |
| **Needs** | The `NET_ADMIN` capability and the `/dev/net/tun` device | No extra permissions |

{{< tabs >}}
{{< tab name="Network device" >}}
Tailscale creates a network device in the container, so every program in it reaches your tailnet.

Use the files in [`examples/guides/tailscale`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/tailscale), with the image below:

{{< example-file path="guides/tailscale/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/tailscale/hooks/start-tailscale.sh" lang="sh" name="~/.config/isodev/hooks/start-tailscale.sh" >}}

### Trade-off

With `NET_ADMIN`, root in the container can change the container's interfaces, routes and firewall rules. It doesn't affect the host's network, and the container isn't privileged. See [Security](../../security).
{{< /tab >}}
{{< tab name="Userspace networking" >}}
Tailscale runs with [userspace networking](https://tailscale.com/kb/1112/userspace-networking), without a network device or extra permissions. Your other devices reach servers in the container, and programs in the container reach your tailnet through an HTTP proxy.

Use the files in [`examples/guides/tailscale-userspace`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/tailscale-userspace), with the image below:

{{< example-file path="guides/tailscale-userspace/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/tailscale-userspace/hooks/start-tailscale.sh" lang="sh" name="~/.config/isodev/hooks/start-tailscale.sh" >}}

Tailscale passes each incoming connection to the same port on the container's loopback address, so a server must listen on `127.0.0.1`, `0.0.0.0` or `::`. A server that listens only on `::1` isn't reachable; some servers do that when told to listen on `localhost`.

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

{{< callout type="warning" >}}
These variables replace the ones that the [egress proxy](../../egress-proxy) sets, so requests skip it and get no credentials. To use both, choose **Network device**.
{{< /callout >}}

For other connections, such as SSH, use `tailscale nc`:

```sh
ssh -o ProxyCommand='tailscale nc %h %p' my-server
```

### Trade-off

Only programs that use the proxy variables, or `tailscale nc`, reach your tailnet. With the variables set, programs reach the internet through Tailscale too, so they can't while `tailscaled` is stopped. MagicDNS names resolve only through the proxy.
{{< /tab >}}
{{< /tabs >}}

Both ways use the same image:

{{< example-file path="guides/tailscale/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

The script runs whenever Isodev starts the container, so Tailscale comes back after `isodev stop` and `isodev up`. Tailscale's state is in a [private volume](../../configuration#volumessource), so the container keeps its device, name and address across `isodev stop`, `isodev up` and `isodev up --recreate`, instead of joining as a new device each time. `isodev down` removes the volume, and the ephemeral key lets Tailscale remove the device.

If a container stays stopped for longer than about 30 minutes, Tailscale removes its ephemeral device. The script then logs in again with the auth key when the container starts, and the container may get a new address.

To also use [subnet routes](https://tailscale.com/kb/1019/subnets) advertised on your tailnet, add `--accept-routes` to `tailscale up`.

## Use it

```sh
isodev up --recreate
isodev exec tailscale status
```

Each container joins as a device named after its container, `isodev-<hash>`; `isodev ls` shows which workspace it belongs to. Servers in the container are reachable at the address from `isodev exec tailscale ip -4`, or at the device name with [MagicDNS](https://tailscale.com/kb/1081/magicdns).

## Trade-offs

- **Containers are on your tailnet.** Use the key's tag in your access rules to limit what they can reach, and who can reach them.
- **Without an ephemeral key, removed containers stay on the tailnet** as offline devices until you remove them in the admin console.
