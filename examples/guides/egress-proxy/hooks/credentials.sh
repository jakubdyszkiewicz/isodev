#!/bin/sh
# Runs once in each new container. Remove the parts you don't use.
set -eu

# Sign commits and tags with the key in the proxy.
if key=$(curl -fsS "$ISODEV_EGRESS_PROXY_URL/ssh/public-key"); then
  git config --global gpg.format ssh
  git config --global gpg.ssh.program isodev-ssh-sign
  git config --global user.signingkey "key::$key"
  git config --global commit.gpgsign true
  git config --global tag.gpgsign true
else
  echo "No SSH signing key in the egress proxy; commits won't be signed." >&2
fi

# Codex: the account of the login in the proxy, with tokens that authenticate
# nothing. The proxy replaces them in requests.
mkdir -p ~/.codex
if ! curl -fsS "$ISODEV_EGRESS_PROXY_URL/codex/auth.json" -o ~/.codex/auth.json; then
  echo "No Codex login in the egress proxy; Codex isn't logged in." >&2
  rm -f ~/.codex/auth.json
fi
