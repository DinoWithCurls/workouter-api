#!/usr/bin/env bash
# Prepares a fresh Ubuntu 24.04 VM (arm64 or amd64) to run workouter-api, once:
#
#   sudo bash setup.sh
#
# Safe to run again: every step checks before it acts. Tailscale is not set up
# here, because logging it in is interactive; deploy/README.md has those steps.
set -euo pipefail

[ "$(id -u)" = 0 ] || { echo "setup: run as root: sudo bash $0" >&2; exit 1; }
# shellcheck disable=SC1091
. /etc/os-release
[ "$ID" = ubuntu ] || { echo "setup: written for Ubuntu, this is $ID" >&2; exit 1; }

# A 1 GB VM: swap keeps a restore or an apt upgrade from being killed for memory.
if ! swapon --show=NAME --noheadings | grep -qx /swapfile; then
  [ -f /swapfile ] || { fallocate -l 2G /swapfile && chmod 600 /swapfile && mkswap /swapfile; }
  swapon /swapfile
  grep -q '^/swapfile ' /etc/fstab || echo '/swapfile none swap sw 0 0' >>/etc/fstab
fi

export DEBIAN_FRONTEND=noninteractive
apt-get update -q
apt-get install -yq curl ca-certificates postgresql-common unattended-upgrades
# PostgreSQL 17 from the PostgreSQL project's apt repository: Ubuntu 24.04 ships 16,
# and development runs 17.
[ -f /etc/apt/sources.list.d/pgdg.list ] || [ -f /etc/apt/sources.list.d/pgdg.sources ] ||
  /usr/share/postgresql-common/pgdg/apt.postgresql.org.sh -y
apt-get install -yq postgresql-17
systemctl enable --now postgresql

# The service runs as its own user and owns nothing on disk: the store is Postgres.
id workouter >/dev/null 2>&1 ||
  useradd --system --home-dir /opt/workouter-api --no-create-home --shell /usr/sbin/nologin workouter
install -d -m 755 /opt/workouter-api
install -d -o postgres -g postgres -m 700 /var/backups/workouter

# The database, owned by the service's role. Peer authentication over the local
# socket: the OS user is the credential, so no database password exists anywhere.
# C collation, as in development, so ordering never follows the host's locale.
q() { sudo -u postgres psql -qtAX -c "$1"; }
[ "$(q "SELECT 1 FROM pg_roles WHERE rolname = 'workouter'")" = 1 ] || sudo -u postgres createuser workouter
[ "$(q "SELECT 1 FROM pg_database WHERE datname = 'workouter'")" = 1 ] ||
  sudo -u postgres createdb -O workouter -E UTF8 --locale=C -T template0 workouter

# The environment the service and wctl read. Root-only: systemd reads it before it
# drops to the service user. Written once; filled in by hand.
env=/etc/workouter-api.env
if [ ! -f "$env" ]; then
  umask 077
  cat >"$env" <<'EOF'
DATABASE_URL=postgres://workouter@/workouter?host=/var/run/postgresql
GROQ_API_KEY=
WORKOUTER_APP_KEY=
EOF
  echo "setup: wrote $env; fill in GROQ_API_KEY and WORKOUTER_APP_KEY (sudo nano $env)"
fi

echo "setup: done. Next: Tailscale (deploy/README.md), then deploy/ship.sh from the Mac."
