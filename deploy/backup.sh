#!/bin/sh
# Dumps the database in pg_restore's format and keeps 14 days of dumps on the VM.
# A dump that stays on the VM is not a backup of the VM: when WORKOUTER_BACKUP_REMOTE
# names an rclone remote:path, each dump is also copied there.
set -eu
dir=/var/backups/workouter
f="$dir/workouter-$(date -u +%Y%m%dT%H%M%SZ).dump"
pg_dump -Fc -d workouter -f "$f.part"
mv "$f.part" "$f"
find "$dir" -name 'workouter-*.dump' -mtime +14 -delete
if [ -n "${WORKOUTER_BACKUP_REMOTE:-}" ]; then
  rclone copy "$f" "$WORKOUTER_BACKUP_REMOTE"
fi
echo "backup: $f ($(du -h "$f" | cut -f1))"
