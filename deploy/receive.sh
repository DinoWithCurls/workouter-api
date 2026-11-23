#!/usr/bin/env bash
# The login shell of workouter-deploy, the account CI ships with. sshd and
# Tailscale SSH run a user's command as `<shell> -c <command>`. This ignores the
# command and does one thing: reads a release (a gzipped tar) from stdin, checks
# that it holds exactly the files release.sh writes, and hands it to
# workouter-install, which runs as root. Installed by setup.sh as
# /usr/local/sbin/workouter-receive.
set -euo pipefail
export LC_ALL=C
PATH=/usr/bin:/bin

# The names release.sh writes. workouter-install checks the same list.
files=(REVISION RULES_OF_CREATION.md backup.sh dbmigrate install.sh server token wctl
  workouter-api.service workouter-backup.service workouter-backup.timer)
max=$((200 * 1024 * 1024))

refuse() {
  echo "receive: $*" >&2
  exit 1
}

{ [ $# -eq 2 ] && [ "$1" = -c ]; } || refuse "this account only installs releases"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# One byte over the cap tells a release that fits from one that does not.
head -c $((max + 1)) >"$work/release.tgz"
[ "$(stat -c %s "$work/release.tgz")" -le "$max" ] || refuse "release is over $((max / 1024 / 1024)) MB"

# Read the listing before extracting anything: only the release's own files,
# each a regular file (the directory entry for "." is the one other thing allowed).
names=$(tar -tzf "$work/release.tgz" 2>/dev/null | sed 's|^\./||' | { grep -vx '' || true; } | sort) ||
  refuse "not a gzipped tar"
[ "$names" = "$(printf '%s\n' "${files[@]}" | sort)" ] || refuse "the release must hold exactly: ${files[*]}"
types=$(tar -tvzf "$work/release.tgz" | cut -c1 | sort -u | tr -d '\n')
case $types in
  - | -d) ;;
  *) refuse "the release may hold only regular files" ;;
esac

mkdir "$work/rel"
tar -xzf "$work/release.tgz" -C "$work/rel" --no-same-owner
sudo -n /usr/local/sbin/workouter-install "$work/rel"
