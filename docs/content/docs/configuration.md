---
title: Configuration
weight: 5
---

Isodev reads an optional `~/.config/isodev/config.yaml`, which applies to every new container. All fields are optional, and unknown fields are rejected. `isodev config show` prints the effective configuration after defaults and overrides, including any environment values.

## Example

```yaml
image: isodev-worker:latest
build:
  context: image          # Relative to ~/.config/isodev
  dockerfile: Dockerfile
privileged: true          # Only when needed, for example for Docker-in-Docker
command: ["sleep", "infinity"]
environment:
  CODEX_HOME: /root/.codex
volumes:
  - type: bind
    source: ~/.codex/auth.json
    target: /run/secrets/codex-auth.json  # Copied to $CODEX_HOME by on-create.sh
    read_only: true
  - type: volume                          # Private to each container, for Docker-in-Docker
    target: /var/lib/docker
lifecycle:
  on_create:
    scripts:
      - file: on-create.sh
  on_start:
    scripts:
      - file: on-start.sh
  on_exec:
    forward_env_vars: [ANTHROPIC_API_KEY]
```

The [guides](../guides) have complete, tested configurations for common setups.

## Editor support

[`config.schema.json`](https://isodev.dyszkiewicz.me/config.schema.json) is a JSON Schema for the file. To get completion, hover documentation and validation in editors that use yaml-language-server, such as Zed, VS Code and Neovim, start your `config.yaml` with:

```yaml
# yaml-language-server: $schema=https://isodev.dyszkiewicz.me/config.schema.json
```

## Paths

In `build.context`, `volumes[].source` and script `file` fields, `~/` means the host user's home, and relative paths are relative to `~/.config/isodev`. Other `~` forms, such as `~user/`, are not supported. `build.dockerfile` is relative to the build context.

## Fields

<!-- BEGIN GENERATED REFERENCE: edit the field comments in internal/config/config.go and run `go generate ./...` -->

### `image`

string · default `ubuntu:24.04`

Image for new containers. The `ISODEV_IMAGE` environment variable overrides it. Required when `build` is set, because it names the built image.

### `build`

object

Build the image before creating each new container, with `docker build --tag IMAGE --file DOCKERFILE CONTEXT`. Docker reuses cached layers and build output goes to stderr. A failed build prevents creation. Existing containers are not rebuilt.

### `build.context`

string · required

Build context directory, which must exist. It is sent to Docker, so keep credentials and hook scripts outside it.

### `build.dockerfile`

string · default `Dockerfile`

Dockerfile path, relative to the context.

### `command`

list of strings · default `["sleep","infinity"]`

Command arguments passed to the image. The container must keep running so that lifecycle scripts and agent commands can run in it. Containers run with `--init`.

### `privileged`

boolean

Run containers with `--privileged`, for example for Docker-in-Docker. Privileged containers have broad access to the host.

### `runtime`

string

OCI runtime for new containers, passed to `docker run --runtime`. The runtime must be registered with the Docker daemon. For example, `sysbox-runc` from [Sysbox](https://github.com/nestybox/sysbox) runs Docker-in-Docker without `privileged`. When unset, Docker uses its default runtime.

### `cap_add`

list of strings

Linux capabilities added to new containers, each passed to `docker run --cap-add`, such as `NET_ADMIN`. Use them instead of `privileged` when a container needs only specific privileges. Each capability gives the container more access to the host.

### `devices`

list of strings

Host devices added to new containers, each passed to `docker run --device`, in the Compose short form `HOST_PATH[:CONTAINER_PATH[:PERMISSIONS]]`, such as `/dev/net/tun`. On macOS, the paths are in Docker's Linux VM.

### `environment`

map of strings

Fixed environment variables set when a container is created. Values are strings; variable interpolation is not supported.

### `volumes`

list of objects

Mounts added to each new container, in the Compose long form: host directories and files, and Docker volumes. Isodev adds the workspace mount itself. Mounted sources are visible to the container even when read-only.

### `volumes[].type`

`bind` or `volume` · required

`bind` mounts a host directory or file. `volume` mounts a Docker volume, which lives on Docker's own disk, so it works for data that needs a real Linux filesystem, such as an inner Docker daemon's `/var/lib/docker`, on macOS too.

### `volumes[].source`

string

For `bind`, the host path, which must exist; `~/` is the host user's home, and relative paths are relative to `~/.config/isodev`. For `volume`, the name of a Docker volume shared by all containers and kept when they are removed. Without a source, a `volume` is private to the container: it is kept by `isodev up --recreate`, emptied by `up --recreate --renew-volumes`, and removed by `isodev down`.

### `volumes[].target`

string · required

Absolute path in the container. It must not overlap the workspace.

### `volumes[].read_only`

boolean

Mount read-only.

### `lifecycle`

object

What Isodev does when it creates or starts a container, and when it runs a command in one.

### `lifecycle.on_create`

object

Runs once in each new container, after `on_start`. If a script fails, the rest are skipped and the new container and its network are removed. Changes apply only to new containers.

### `lifecycle.on_create.scripts`

list of objects

Scripts that run in order, each streamed to `sh` in the container with the workspace as the working directory.

### `lifecycle.on_create.scripts[].file`

string · required

Script path. `~/` is the host user's home, and relative paths are relative to `~/.config/isodev`. The script runs with `sh`, with standard input from `/dev/null`; its shebang is ignored. `ISODEV_PROBE` is `1` in the Paseo probe container and `0` otherwise. Output goes to stderr.

### `lifecycle.on_start`

object

Runs in each new container before `on_create`, and again whenever Isodev starts a stopped container with `up`, `start`, or Paseo or Zed setup, using the current configuration. If a script fails, the rest are skipped: a new container and its network are removed, and a started container is stopped again. Starting a container with `docker start` skips it.

### `lifecycle.on_start.scripts`

list of objects

Scripts that run in order, each streamed to `sh` in the container with the workspace as the working directory.

### `lifecycle.on_start.scripts[].file`

string · required

Script path. `~/` is the host user's home, and relative paths are relative to `~/.config/isodev`. The script runs with `sh`, with standard input from `/dev/null`; its shebang is ignored. `ISODEV_PROBE` is `1` in the Paseo probe container and `0` otherwise. Output goes to stderr.

### `lifecycle.on_exec`

object

Applied each time Isodev runs a command or opens a shell in a container: `isodev exec`, `isodev enter`, and Paseo and Zed agent launches. Changes apply without recreating the container.

### `lifecycle.on_exec.forward_env_vars`

list of strings

Names of environment variables copied from the invoking process into each command and shell. Values are read on every invocation and passed by name, so they don't appear in process arguments. Unset variables are omitted; empty values are forwarded. Forward secrets only to containers and commands you trust.

### `git_worktree`

object

How Isodev handles a workspace that is a linked Git worktree. A worktree's `.git` file points into the main repository's Git directory, which the container doesn't have unless Isodev provides it.

### `git_worktree.common_dir`

`mount` or `inline` or `off`

What happens to the main repository's Git directory, which Git calls the common directory and which a linked worktree's `.git` file points to. `mount` mounts it read-write at its host path, and the workspace at its host path, so commits go straight into the main repository. `inline` replaces the worktree's `.git` file with an independent repository before the container is created, so the container has no access to the main repository, and `isodev down` restores the link. `off` leaves it alone, so Git doesn't work in the container. It applies when a container is created, so switch with `isodev up --recreate`; an inlined worktree is then restored first if the new value isn't `inline`. When unset in a worktree, `isodev up` warns and uses `off`, and Paseo and Zed setup fail.

### `egress_proxy`

object

The optional egress proxy, a host process started with `isodev egress-proxy serve` that adds credentials to requests from containers, so the containers don't hold them. See [Egress proxy](../egress-proxy).

### `egress_proxy.enabled`

boolean

Send HTTPS requests from new containers through the egress proxy: Isodev sets `HTTPS_PROXY`, `NO_PROXY` and `ISODEV_EGRESS_PROXY_URL` in the container and makes `host.docker.internal` resolve to the host. The URLs carry a token that identifies the container to the proxy, which refuses requests without one. With `trust_ca`, the container also trusts the proxy's CA, which can only issue certificates for the hosts of the proxy's services. Variables you set in `environment` win. The proxy must be running.

### `egress_proxy.trust_ca`

boolean · default `true`

Make containers trust the egress proxy's CA, so that the proxy can add credentials to their requests. Each time Isodev creates or starts a container, before its scripts, it writes the CA certificate to `/usr/local/share/isodev/egress-proxy-ca.crt` and adds it to the system's trust store with `update-ca-certificates` or `update-ca-trust`, if the image has either. New containers get `NODE_EXTRA_CA_CERTS`, pointing at the certificate, and `SSL_CERT_FILE`, pointing at `/usr/local/share/isodev/ca-certificates.crt`: the system's certificates and the proxy's. Set it to `false` if your image sets up trust itself.

### `egress_proxy.listen`

string · default `127.0.0.1:9870`

Address the proxy listens on, as an IP address and a port. Containers connect to its port on `host.docker.internal`. The default is where that name leads: `127.0.0.1:9870` with Docker Desktop and OrbStack on macOS, which forward it to the host's loopback, and port 9870 on the address of the `docker0` bridge, usually `172.17.0.1`, with Docker Engine on Linux. `isodev config show` prints the address in use. The proxy only serves containers that Isodev created, which authenticate with a token; still, don't listen on an address that other machines reach.

### `egress_proxy.oauth`

list of objects

OAuth services. For each, `isodev egress-proxy oauth login NAME` signs you in with the authorization code flow and PKCE, and the proxy adds the access token to requests to the service's hosts, refreshing it when it expires.

### `egress_proxy.oauth[].name`

string · required

Name of the service, used in commands. It must be unique in the list. Use lowercase letters, digits and `-`.

### `egress_proxy.oauth[].hosts`

list of strings · required

Hosts whose HTTPS requests get the token, such as `ai-gateway.example.com`. Each host belongs to one service. After changing hosts, replace the CA with `isodev egress-proxy ca rotate`, because the CA is limited to the proxied hosts and their subdomains.

### `egress_proxy.oauth[].login`

object · required

How `isodev egress-proxy oauth login` signs you in to the service.

### `egress_proxy.oauth[].login.issuer`

string · required

Issuer URL. Its endpoints are discovered from `/.well-known/openid-configuration`, or `/.well-known/oauth-authorization-server`.

### `egress_proxy.oauth[].login.client_id`

string · required

Client ID of a public client: no client secret is used.

### `egress_proxy.oauth[].login.audience`

string

Audience requested for the access token, for issuers that take an `audience` parameter.

### `egress_proxy.oauth[].login.scope`

string

Space-separated scopes to request. Include the scope your issuer needs for refresh tokens, usually `offline_access`; without a refresh token you log in again when the access token expires.

### `egress_proxy.oauth[].login.redirect_url`

string · required

Redirect URL registered with the issuer, such as `http://localhost:9876/callback`. It must be an `http` URL on `localhost` or `127.0.0.1` with a port: `oauth login` listens there until the login completes.

### `egress_proxy.oauth[].modify_headers`

object · required

How the access token gets into requests to the hosts.

### `egress_proxy.oauth[].modify_headers.set`

list of objects

Headers set on every request to the hosts, whether or not the request has them. Use it when the client can't send the header the service wants. Every request to the hosts then carries the credential, also one that asked for none, so use it only for hosts that serve nothing else.

### `egress_proxy.oauth[].modify_headers.set[].name`

string · required

Header name, such as `Authorization` or `X-Api-Key`.

### `egress_proxy.oauth[].modify_headers.set[].value`

string · required

Header value, where `{token}` is replaced with the credential, such as `Bearer {token}`, or `{token}` for the credential alone.

### `egress_proxy.oauth[].modify_headers.replace`

list of objects

Headers replaced only in requests that already have them, whatever their value. The client then chooses how it authenticates, and a request without a credential stays that way. List several when a service takes the credential in different headers, such as `Authorization` for one API and `X-Api-Key` for another.

### `egress_proxy.oauth[].modify_headers.replace[].name`

string · required

Header name, such as `Authorization` or `X-Api-Key`.

### `egress_proxy.oauth[].modify_headers.replace[].value`

string · required

Header value, where `{token}` is replaced with the credential, such as `Bearer {token}`, or `{token}` for the credential alone.

### `egress_proxy.oauth[].modify_headers.remove`

list of strings

Headers removed from every request, such as a placeholder `X-Api-Key` that the client insists on sending next to a header from `set`.

### `egress_proxy.api_keys`

list of objects

API keys for other services. Store each key with `isodev egress-proxy api-key set NAME`; `modify_headers` says how the proxy puts it into requests, so a container only needs a placeholder. GitHub, Claude and Codex have commands of their own and can't be listed here.

### `egress_proxy.api_keys[].name`

string · required

Name of the service, used in commands. It must be unique in the list. Use lowercase letters, digits and `-`.

### `egress_proxy.api_keys[].hosts`

list of strings · required

Hosts whose HTTPS requests get the key, such as `opencode.ai`. Each host belongs to one service. After changing hosts, replace the CA with `isodev egress-proxy ca rotate`.

### `egress_proxy.api_keys[].modify_headers`

object · required

How the key gets into requests to the hosts.

### `egress_proxy.api_keys[].modify_headers.set`

list of objects

Headers set on every request to the hosts, whether or not the request has them. Use it when the client can't send the header the service wants. Every request to the hosts then carries the credential, also one that asked for none, so use it only for hosts that serve nothing else.

### `egress_proxy.api_keys[].modify_headers.set[].name`

string · required

Header name, such as `Authorization` or `X-Api-Key`.

### `egress_proxy.api_keys[].modify_headers.set[].value`

string · required

Header value, where `{token}` is replaced with the credential, such as `Bearer {token}`, or `{token}` for the credential alone.

### `egress_proxy.api_keys[].modify_headers.replace`

list of objects

Headers replaced only in requests that already have them, whatever their value. The client then chooses how it authenticates, and a request without a credential stays that way. List several when a service takes the credential in different headers, such as `Authorization` for one API and `X-Api-Key` for another.

### `egress_proxy.api_keys[].modify_headers.replace[].name`

string · required

Header name, such as `Authorization` or `X-Api-Key`.

### `egress_proxy.api_keys[].modify_headers.replace[].value`

string · required

Header value, where `{token}` is replaced with the credential, such as `Bearer {token}`, or `{token}` for the credential alone.

### `egress_proxy.api_keys[].modify_headers.remove`

list of strings

Headers removed from every request, such as a placeholder `X-Api-Key` that the client insists on sending next to a header from `set`.

### `egress_proxy.credential_helpers`

list of objects

Credential helpers: host commands whose output a container can ask the proxy for, for a credential that must be in the container itself because the proxy can't add it to requests. Unlike the proxy's other credentials, a released one can be read and copied by everything in the container, so make the command print something short-lived and narrow.

### `egress_proxy.credential_helpers[].name`

string · required

Name of the helper, which containers ask for it by, used in commands. It must be unique in the list. Use lowercase letters, digits and `-`.

### `egress_proxy.credential_helpers[].command`

list of strings · required

Command and arguments that print the credential on standard output. It runs on the host as the proxy's user, without a shell, and containers can't add to or change its arguments. Use an absolute path, or set `PATH` in `environment`: as a service, the proxy has a minimal `PATH`.

### `egress_proxy.credential_helpers[].environment`

map of strings

Environment variables for the command, added to the proxy's own, such as `AWS_PROFILE`.

### `egress_proxy.credential_helpers[].approval`

`prompt` or `always` · default `prompt`

`prompt` asks you on the host each time a container requests the credential, with a dialog that offers Deny, Allow Once and Always Allow; Always Allow lasts for that workspace until the proxy restarts. `always` releases it to every Isodev container without asking. Prompts need macOS; on Linux, requests to a `prompt` helper are refused, so set `always`.

### `egress_proxy.credential_helpers[].cache`

string

How long the proxy reuses the command's output instead of running it again, as a duration such as `10m`. Approval is still checked for each request. Keep it shorter than the credential's lifetime. When unset, the command runs for every request.

<!-- END GENERATED REFERENCE -->

## Applying changes

Changes to `image`, `build`, `command`, `privileged`, `runtime`, `cap_add`, `devices`, `environment` and `volumes` apply only to new containers. Run `isodev up --recreate` to replace a workspace's container; its workspace files and private volumes stay, but the rest of its private filesystem is removed. Add `--renew-volumes` to empty the private volumes too. Changes to `on_start` apply on the next start, and changes to `on_exec` on the next command. A change to `git_worktree.mode` also applies only to new containers; with `isodev up --recreate`, a replaced worktree is restored first if the new mode isn't `replace`.
