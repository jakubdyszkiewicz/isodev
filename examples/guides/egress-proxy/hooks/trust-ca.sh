#!/bin/sh
# Runs each time the container starts: trust the egress proxy's CA.
set -eu
if ! curl -fsS --max-time 10 "$ISODEV_EGRESS_PROXY_URL/ca.crt" -o /usr/local/share/ca-certificates/isodev-egress-proxy.crt; then
  echo "The egress proxy is not reachable at $ISODEV_EGRESS_PROXY_URL. Start it on the host with: isodev egress-proxy install" >&2
  exit 1
fi
update-ca-certificates >/dev/null
