#!/usr/bin/env bash
# Installs the release in directory $1, as root. workouter-receive runs it
# through sudo, and it is the only thing workouter-deploy may run as root. The
# release is copied into a directory only root can enter before anything is
# checked or run, so the caller cannot change a file between the check and
# install.sh. Installed by setup.sh as /usr/local/sbin/workouter-install.
set -euo pipefail
export LC_ALL=C
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

# The names release.sh writes. workouter-receive checks the same list.
files=(REVISION RULES_OF_CREATION.md backup.sh dbmigrate install.sh server token wctl
  workouter-api.service workouter-backup.service workouter-backup.timer)

refuse() {
  echo "install: $*" >&2
  exit 1
}

src=${1:?usage: workouter-install <release dir>}
{ [ -d "$src" ] && [ ! -L "$src" ]; } || refuse "$src is not a directory"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cp -r --no-dereference --no-preserve=all "$src/." "$work/"

# A count and a test of each name: exactly the release's files, none of them a link.
[ "$(find "$work" -mindepth 1 -printf x | wc -c)" = "${#files[@]}" ] || refuse "the release must hold exactly: ${files[*]}"
for f in "${files[@]}"; do
  { [ -f "$work/$f" ] && [ ! -L "$work/$f" ]; } || refuse "$f is missing or not a regular file"
done

bash "$work/install.sh"
