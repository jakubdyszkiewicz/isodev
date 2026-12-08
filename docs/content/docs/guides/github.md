---
title: GitHub authentication
weight: 4
---

Let `gh` and `git push` over HTTPS authenticate with a GitHub token that you choose, instead of your own credentials.

## Create a token

{{< tabs >}}
  {{< tab name="Your gh login" >}}
Reuse the token of your `gh` login on the host: `gh auth token` prints it. It has all your repositories and scopes, so prefer a fine-grained token for unattended agents.
  {{< /tab >}}
  {{< tab name="Personal access token" >}}
Create a [fine-grained personal access token](https://github.com/settings/personal-access-tokens) limited to the repositories and permissions the containers need, for example **Contents** and **Pull requests** with read and write access. Commits you push and pull requests you open are attributed to you.
  {{< /tab >}}
  {{< tab name="GitHub App" >}}
[Create a GitHub App](https://docs.github.com/en/apps/creating-github-apps) with the repository permissions the containers need, install it on those repositories, and generate a private key.

Isodev doesn't create the token. You need a process on the host that exchanges the app's private key for an [installation access token](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-an-installation-access-token-for-a-github-app) and hands it to the container: by writing it to the token file, replacing the file atomically, or with `isodev egress-proxy github set token`, which reads it from standard input. Installation tokens expire after an hour, so the process must replace the token before then.

Pull requests and comments are attributed to the app's bot account. To attribute commits to it too, set the bot's identity in an `on_create` script, with the bot's user ID from `gh api /users/APP-SLUG%5Bbot%5D --jq .id`:

```sh
git config --global user.name 'APP-SLUG[bot]'
git config --global user.email 'USER-ID+APP-SLUG[bot]@users.noreply.github.com'
```
  {{< /tab >}}
{{< /tabs >}}

## Set up

There are two ways to give the container the token:

| | Mount a token file | Use the egress proxy |
| --- | --- | --- |
| **The token in the container** | In a mounted file, readable by everything in the container | Never there: the proxy on the host adds it to requests |
| **Needs** | A mount and a small `gh` wrapper | The [egress proxy](../../egress-proxy/setup) running on the host |

{{< tabs >}}
{{< tab name="Mount a token file" >}}
The token lives in a file on the host. A small `gh` wrapper reads it on every call, and Git uses `gh` as its credential helper, so both work in `isodev exec`, agents, hooks and `isodev enter` shells, and a replaced token takes effect immediately.

Use the files in [`examples/guides/github`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/github). The wrapper must be executable; copying the directory keeps its mode, otherwise run `chmod +x ~/.config/isodev/bin/gh`.

{{< example-file path="guides/github/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/github/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

{{< example-file path="guides/github/bin/gh" lang="sh" name="~/.config/isodev/bin/gh" >}}

The configuration mounts the token's directory rather than the file: tools that replace the token atomically create a new file, which a single-file mount would not see.

Write the token to `~/.config/isodev/github-token/token`, readable only by you:

```sh
mkdir -p ~/.config/isodev/github-token
chmod 700 ~/.config/isodev/github-token
cat > ~/.config/isodev/github-token/token   # Paste the token, then press Ctrl-D
chmod 600 ~/.config/isodev/github-token/token
```

### Trade-off

Anything in the container can read the token, including agents and the tools they run, and use it elsewhere until it expires. Grant it only the repositories and permissions the containers need.
{{< /tab >}}
{{< tab name="Use the egress proxy" >}}
Keep the token on the host. `gh` and Git in the container send a placeholder, and the [egress proxy](../../egress-proxy) replaces it in every request to `github.com`, `gist.github.com`, `api.github.com` and `uploads.github.com`.

Start the proxy as described in [Set up](../../egress-proxy/setup#start-the-proxy). Then use the files in [`examples/guides/github-egress-proxy`](https://github.com/jakubdyszkiewicz/isodev/tree/main/examples/guides/github-egress-proxy):

{{< example-file path="guides/github-egress-proxy/config.yaml" lang="yaml" name="~/.config/isodev/config.yaml" >}}

{{< example-file path="guides/github-egress-proxy/image/Dockerfile" lang="dockerfile" name="~/.config/isodev/image/Dockerfile" >}}

Store the token:

```sh
isodev egress-proxy github set token    # Paste the token at the prompt
isodev egress-proxy github status       # Ask GitHub who the token belongs to
```

`isodev egress-proxy github delete token` removes it. Git needs no credential helper: use HTTPS remotes, because Git over SSH doesn't go through the proxy.

### Trade-off

The container can use the token, but can't read it. An agent can still do whatever the token allows while the container runs, but it can't copy the token out and use it elsewhere or later. Grant it only the repositories and permissions the containers need. See the proxy's [trade-offs](../../egress-proxy/security#trade-offs).
{{< /tab >}}
{{< /tabs >}}

## Use it

```sh
isodev up --recreate
isodev exec gh auth status
```
