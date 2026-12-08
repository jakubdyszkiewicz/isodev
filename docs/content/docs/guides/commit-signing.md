---
title: Commit signing
weight: 5
---

Sign Git commits and tags in the container with an SSH key that stays on the host. The [egress proxy](../../egress-proxy) holds the key and makes the signatures, so commits show as verified on GitHub while nothing in the container can read the key.

## Set up

Start the proxy as described in [Set up](../../egress-proxy/setup#start-the-proxy). Then use the files in [`examples/guides/commit-signing`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/commit-signing). The signing script must be executable; copying the directory keeps its mode.

{{< example-file path="guides/commit-signing/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/commit-signing/hooks/configure-commit-signing.sh" lang="sh" name="~/.config/isodev/hooks/configure-commit-signing.sh" >}}

{{< example-file path="guides/commit-signing/bin/isodev-ssh-sign" lang="sh" name="~/.config/isodev/bin/isodev-ssh-sign" >}}

{{< example-file path="guides/commit-signing/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

## Store a key

Create a key that is only for signing, and move it into the proxy:

```sh
ssh-keygen -t ed25519 -f ~/.ssh/isodev_signing -C "isodev signing"
isodev egress-proxy ssh import-key ~/.ssh/isodev_signing
isodev egress-proxy ssh status          # Prints the public key
rm ~/.ssh/isodev_signing                # The key now lives with the proxy's other credentials
```

Add the public key to GitHub as a [signing key](https://github.com/settings/keys) so that commits show as verified. Then recreate your containers, so that the `on_create` script configures Git:

```sh
isodev up --recreate
```

From then on, commits and tags made in the container are signed.

## How it works

In the container, Git calls `isodev-ssh-sign`, which sends the commit to the proxy and gets the signature back. The proxy only signs in the `git` namespace of the SSH signature format. Such a signature can't log in to a server or push, so use a key that is only for signing, not the one you authenticate with.

## Trade-off

The container can sign anything, but can't read the key. An agent can sign any commit or tag while the container runs, but it can't copy the key out and sign elsewhere or later. See the proxy's [trade-offs](../../egress-proxy/security#trade-offs).
