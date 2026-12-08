---
title: Credential helpers
weight: 3
---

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

## In the container

The [setup](../setup#configure-containers) mounts `isodev-credential`, which prints a helper's output and waits while you answer the dialog:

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
