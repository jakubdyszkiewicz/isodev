#!/bin/sh
# Runs once in each new container: sign commits and tags with the key in the
# egress proxy.
set -eu
if ! key=$(curl -fsS "$ISODEV_EGRESS_PROXY_URL/ssh/public-key"); then
  echo "No SSH signing key in the egress proxy; commits won't be signed." >&2
  exit 0
fi
git config --global gpg.format ssh
git config --global gpg.ssh.program isodev-ssh-sign
git config --global user.signingkey "key::$key"
git config --global commit.gpgsign true
git config --global tag.gpgsign true
