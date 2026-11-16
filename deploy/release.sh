#!/usr/bin/env bash
# Builds a release of the committed tree into <dir>:
#
#   deploy/release.sh <dir>
#
# A release is three static binaries (migrations are embedded), the rules
# document and the files in deploy/. It is a commit, never a working tree, so
# what runs on the VM can always be found in git. ship.sh sends it to the VM;
# CI installs it on the runner.
set -euo pipefail
out=${1:?usage: deploy/release.sh <dir>}
arch=${ARCH:-arm64} # Oracle's Always Free A1 is arm64; DigitalOcean's droplets are amd64.
cd "$(dirname "$0")/.."
[ -z "$(git status --porcelain)" ] || { echo "release: uncommitted changes; release a commit" >&2; exit 1; }

mkdir -p "$out"
for c in server token dbmigrate; do
  GOOS=linux GOARCH="$arch" CGO_ENABLED=0 go build -trimpath -o "$out/$c" "./cmd/$c"
done
cp RULES_OF_CREATION.md deploy/install.sh deploy/backup.sh deploy/wctl \
  deploy/workouter-api.service deploy/workouter-backup.service deploy/workouter-backup.timer "$out/"
git rev-parse --short HEAD >"$out/REVISION"
