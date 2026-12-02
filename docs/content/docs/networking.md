---
title: Networking
weight: 7
---

Isodev doesn't publish container ports on the host, and has no option to. Each workspace runs in its own container on its own network, so several workspaces can run the same server on the same port, such as an app on port 3000 in every worktree. Published ports would clash on the host, and you'd have to pick a different port for each workspace. Published ports are also reachable from your network by default.

Instead, reach each container at its own address. How depends on where Docker runs.

## Linux

With Docker Engine on Linux, the host reaches every container directly at its IP address on its network. Find the container's name with `isodev ps`, then its address:

```sh
docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' isodev-<hash>
curl http://172.18.0.2:3000
```

- **Servers must listen on all interfaces,** `0.0.0.0` or `::`, not only `127.0.0.1` or `localhost`. Many development servers listen on `localhost` unless told otherwise, for example with `--host 0.0.0.0`.
- **The container's name doesn't resolve on the host,** only in the container.
- **Only the host reaches the address.** Other machines, such as your laptop when Isodev runs on a server, can't.
- **Containers can't reach each other,** because each one is on its own network.

The address can change when the container is recreated.

## macOS with OrbStack

[OrbStack](https://orbstack.dev) makes every container reachable from the Mac by a name, with no published ports:

```sh
curl http://isodev-<hash>.orb.local:3000
```

The name is the container's name from `isodev ps`, followed by `.orb.local`. OrbStack also serves the domains over HTTPS with no setup, reaches containers by IP address, and lists running containers at [orb.local](http://orb.local) while it runs. The domains need **Allow access to container domains & IPs**, in OrbStack's network settings. See OrbStack's [container domains](https://docs.orbstack.dev/docker/domains) and [networking](https://docs.orbstack.dev/docker/network) documentation.

Docker Desktop doesn't route traffic from the Mac to container addresses; use [Tailscale](#tailscale) with it.

## Tailscale

With Tailscale in each container, every container is a device on your tailnet, reachable by its tailnet address or by its name with [MagicDNS](https://tailscale.com/kb/1081/magicdns), such as `http://isodev-<hash>:3000`, from any of your devices. It works the same wherever Docker runs, so it suits Isodev on a development server that you reach from your laptop. Containers can also reach the services on your tailnet.

Follow one of the guides:

- [Tailscale](../guides/tailscale) gives each container a network device, so every program in it reaches your tailnet. It needs the `NET_ADMIN` capability and the `/dev/net/tun` device.
- [Tailscale (userspace)](../guides/tailscale-userspace) needs no extra permissions. Programs in the container reach your tailnet through a proxy.
