#!/bin/sh
# Runs once in each new container: the account of the login in the egress
# proxy, with tokens that authenticate nothing. The proxy replaces them in
# requests.
set -eu
mkdir -p ~/.codex
if ! curl -fsS "$ISODEV_EGRESS_PROXY_URL/codex/auth.json" -o ~/.codex/auth.json; then
  echo "No Codex login in the egress proxy; Codex isn't logged in." >&2
  rm -f ~/.codex/auth.json
fi
