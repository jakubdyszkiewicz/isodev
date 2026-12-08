---
title: Guides
weight: 3
---

Each guide adds one feature to your containers and comes with a complete, tested configuration that you can copy as it is. The files live in the repository's [`examples/guides`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides) directory.

Guides that need a credential, such as an agent's login or a GitHub token, show the ways to provide it in tabs: mount it into the container, forward it from the host's environment, or keep it on the host with the [egress proxy](../egress-proxy), which adds it to requests on the way out. With a mount or a forwarded variable, everything in the container can read the credential; with the proxy, it can only use it.

## Agents

{{< cards >}}
  {{< card link="claude-code" title="Claude Code" subtitle="Your host login, settings and transcripts, or a login kept by the egress proxy." >}}
  {{< card link="codex" title="Codex" subtitle="Your host login and sessions, or a login kept by the egress proxy." >}}
  {{< card link="opencode" title="OpenCode" subtitle="Your host credentials, or API keys kept by the egress proxy." >}}
{{< /cards >}}

## Git and GitHub

{{< cards >}}
  {{< card link="github" title="GitHub authentication" subtitle="gh and git push with a token you control, in a file or in the egress proxy." >}}
  {{< card link="commit-signing" title="Commit signing" subtitle="Signed commits with an SSH key that stays on the host." >}}
  {{< card link="git-config" title="Git config" subtitle="Your host Git config: identity, settings and global ignore file." >}}
{{< /cards >}}

## Credentials

{{< cards >}}
  {{< card link="../egress-proxy/setup" title="Egress proxy" subtitle="Keep credentials on the host, and add them to requests from containers." >}}
  {{< card link="../egress-proxy/api-keys-and-oauth" title="API keys and OAuth" subtitle="Any service that takes an API key or an OAuth token, through the egress proxy." >}}
{{< /cards >}}

## Tools

{{< cards >}}
  {{< card link="docker" title="Docker-in-Docker" subtitle="A private Docker daemon per container, with Sysbox or a privileged container." >}}
  {{< card link="docker-hub-cache" title="Docker Hub cache" subtitle="Pull Docker Hub images through a cache on the host." >}}
  {{< card link="caches" title="Shared caches" subtitle="Download and build caches shared by all containers." >}}
  {{< card link="dotfiles" title="Dotfiles" subtitle="Your shell, its configuration and tools, from your dotfiles." >}}
{{< /cards >}}

## Network

To reach servers in a container without Tailscale, see [Networking](../networking).

{{< cards >}}
  {{< card link="tailscale" title="Tailscale" subtitle="Each container on your tailnet." >}}
{{< /cards >}}

## Use a guide

Each guide's configuration replaces `~/.config/isodev`. Back up your current configuration, then copy the guide's directory from a clone of the repository, for example:

```sh
cp -r examples/guides/claude-code/. ~/.config/isodev/
isodev config show
isodev up --recreate
```

Containers run as `root`, so `~` in the container is `/root`.

## Tools come from mise

Every guide's image installs [mise](https://mise.jdx.dev) and uses it for tools, such as Claude Code, Codex, OpenCode, `gh` and Tailscale. mise installs prebuilt releases of thousands of tools, pins their versions, and puts them on `PATH` through its shims. To add a tool, add a step to the Dockerfile:

```dockerfile
RUN mise use --global ripgrep
```

`mise use --global TOOL@VERSION` pins a version; without one, each image build gets the latest. Only system packages, such as Docker Engine, come from `apt`.

## Combine guides

All guides start from the same Ubuntu image, so you can merge several into one configuration:

- **`image/Dockerfile`:** append each guide's steps after the shared first lines, which install mise. Several `mise use --global` steps can become one, such as `RUN mise use --global claude-code gh`.
- **`config.yaml`:** merge the fields. Add `volumes`, `cap_add`, `devices` and `forward_env_vars` entries to your lists, and `environment` entries to your map; `privileged: true` is needed if any guide sets it.
- **Scripts:** copy each guide's `hooks/` scripts, and add an entry for each to the `scripts` list of `on_create` or `on_start`. Scripts run in the order they're listed.
- **Egress proxy:** the guides that use it share `egress_proxy.enabled`; Isodev sets up the rest. Don't mix two ways for the same tool, such as the `~/.codex` mount with the proxy's Codex login. Tailscale's userspace networking replaces the proxy's variables; use its network device instead.

For every field, see the [configuration reference](../configuration).
