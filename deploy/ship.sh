#!/usr/bin/env bash
# Builds the API for the VM and installs it there. On the Mac, from the repo:
#
#   deploy/ship.sh <ssh-host>
#
# A release is three static binaries (migrations are embedded), the rules
# document and the files in deploy/. It ships a commit, never a working tree, so
# what runs on the VM can always be found in git.
set -euo pipefail
host=${1:?usage: deploy/ship.sh <ssh-host>}
arch=${ARCH:-arm64} # Oracle's Always Free A1 is arm64; DigitalOcean's droplets are amd64.
cd "$(dirname "$0")/.."
[ -z "$(git status --porcelain)" ] || { echo "ship: uncommitted changes; ship a commit" >&2; exit 1; }

out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
for c in server token dbmigrate; do
  GOOS=linux GOARCH="$arch" CGO_ENABLED=0 go build -trimpath -o "$out/$c" "./cmd/$c"
done
cp RULES_OF_CREATION.md deploy/install.sh deploy/backup.sh deploy/wctl \
  deploy/workouter-api.service deploy/workouter-backup.service deploy/workouter-backup.timer "$out/"
git rev-parse --short HEAD >"$out/REVISION"

tar -C "$out" -czf - . | ssh "$host" \
  'set -e; d=$(mktemp -d); tar -C "$d" -xzf -; sudo bash "$d/install.sh"; rm -rf "$d"'
