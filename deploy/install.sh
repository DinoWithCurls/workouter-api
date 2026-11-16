#!/usr/bin/env bash
# Installs the release unpacked next to this script, on the VM, as root. ship.sh
# runs it; nothing else needs to. The release it replaces is kept in
# /opt/workouter-api/previous, and put back if the new one does not come up.
set -euo pipefail
src=$(cd "$(dirname "$0")" && pwd)
app=/opt/workouter-api
prev=$app/previous

# Puts the release in directory $1 in place (a fresh one, or previous/).
put() {
  install -m 755 "$1/server" "$1/token" "$1/dbmigrate" "$1/backup.sh" $app/
  install -m 644 "$1/RULES_OF_CREATION.md" "$1/REVISION" $app/
  install -m 755 "$1/wctl" /usr/local/bin/wctl
  install -m 644 "$1/workouter-api.service" "$1/workouter-backup.service" "$1/workouter-backup.timer" /etc/systemd/system/
  systemctl daemon-reload
}

# /healthz answers 200 {"ok":true}: within 20 seconds.
wait_healthy() {
  for _ in $(seq 1 20); do
    curl -fsS http://127.0.0.1:8080/healthz 2>/dev/null | grep -q '"ok":true' && return 0
    sleep 1
  done
  return 1
}

grep -q '^GROQ_API_KEY=.' /etc/workouter-api.env || { echo "install: GROQ_API_KEY is empty in /etc/workouter-api.env" >&2; exit 1; }
grep -q '^WORKOUTER_APP_KEY=.' /etc/workouter-api.env || { echo "install: WORKOUTER_APP_KEY is empty in /etc/workouter-api.env" >&2; exit 1; }

# What is running now becomes previous/, in the shape put() reads.
old=
if [ -x $app/server ]; then
  old=$(cat $app/REVISION)
  rm -rf "$prev"
  install -d "$prev"
  cp -p $app/server $app/token $app/dbmigrate $app/backup.sh $app/RULES_OF_CREATION.md $app/REVISION \
    /usr/local/bin/wctl /etc/systemd/system/workouter-api.service \
    /etc/systemd/system/workouter-backup.service /etc/systemd/system/workouter-backup.timer "$prev/"
fi

new=$(cat "$src/REVISION")
put "$src"
# Any step failing, a migration included, rolls back: inside `if`, set -e does not stop the script.
if wctl dbmigrate &&
  systemctl enable --now workouter-backup.timer &&
  systemctl enable workouter-api &&
  systemctl restart workouter-api &&
  wait_healthy; then
  echo "install: $new is up"
  exit 0
fi

journalctl -u workouter-api -n 40 --no-pager
[ -n "$old" ] || { echo "install: $new failed, and there is nothing to roll back to" >&2; exit 1; }
# Migrations stay: they only add, so the previous binary runs on the newer schema.
put "$prev"
systemctl restart workouter-api
if wait_healthy; then
  echo "install: $new failed; rolled back to $old" >&2
else
  echo "install: $new failed; rolled back to $old, which is not healthy either" >&2
fi
exit 1
