#!/usr/bin/env bash
# Installs the release unpacked next to this script, on the VM, as root. ship.sh
# runs it; nothing else needs to.
set -euo pipefail
src=$(cd "$(dirname "$0")" && pwd)

install -m 755 "$src/server" "$src/token" "$src/dbmigrate" "$src/backup.sh" /opt/workouter-api/
install -m 644 "$src/RULES_OF_CREATION.md" "$src/REVISION" /opt/workouter-api/
install -m 755 "$src/wctl" /usr/local/bin/wctl
install -m 644 "$src/workouter-api.service" "$src/workouter-backup.service" "$src/workouter-backup.timer" /etc/systemd/system/
systemctl daemon-reload

grep -q '^GROQ_API_KEY=.' /etc/workouter-api.env || { echo "install: GROQ_API_KEY is empty in /etc/workouter-api.env" >&2; exit 1; }
grep -q '^WORKOUTER_APP_KEY=.' /etc/workouter-api.env || { echo "install: WORKOUTER_APP_KEY is empty in /etc/workouter-api.env" >&2; exit 1; }

wctl dbmigrate
systemctl enable --now workouter-backup.timer
systemctl enable workouter-api
systemctl restart workouter-api

for _ in $(seq 1 20); do
  curl -fsS -o /dev/null http://127.0.0.1:8080/healthz 2>/dev/null && break
  sleep 1
done
if curl -fsS -o /dev/null http://127.0.0.1:8080/healthz; then
  echo "install: $(cat /opt/workouter-api/REVISION) is up"
else
  journalctl -u workouter-api -n 40 --no-pager
  exit 1
fi
