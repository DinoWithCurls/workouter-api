#!/usr/bin/env bash
# Builds the API for the VM and installs it there. On the Mac, from the repo:
#
#   deploy/ship.sh <ssh-host>
#
# release.sh builds; install.sh, run on the VM, installs, checks health and
# rolls back a release that does not come up.
set -euo pipefail
host=${1:?usage: deploy/ship.sh <ssh-host>}

out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
"$(dirname "$0")/release.sh" "$out"

tar -C "$out" -czf - . | ssh "$host" \
  'set -e; d=$(mktemp -d); tar -C "$d" -xzf -; sudo bash "$d/install.sh"; rm -rf "$d"'
