#!/usr/bin/env bash

set -euo pipefail

umask 077

namespace="${NAMESPACE:-uptime}"
backup_dir="${BACKUP_DIR:-$HOME/backups/uptime}"
keep_days="${KEEP_DAYS:-7}"

stamp="$(date +%Y%m%d-%H%M%S)"
file="$backup_dir/uptime-$stamp.sql.gz"

mkdir -p "$backup_dir"

cleanup() { rm -f "$file.part"; }
trap cleanup EXIT

kubectl exec -i deploy/db -n "$namespace" -- pg_dump \
    -U uptime uptime | gzip > "$file.part"


gzip -t "$file.part"
mv "$file.part" "$file"


find "$backup_dir" -name "uptime-*.sql.gz" -mtime +"$keep_days" -delete

echo "backup OK: $file"
