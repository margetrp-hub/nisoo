#!/bin/sh
set -eu

# Optional /etc/erdai-backup.env:
#   ERDAI_BACKUP_RCLONE_REMOTE=r2:erdai-backups/jp-tokyo
#   ERDAI_BACKUP_RSYNC_TARGET=sg:/opt/erdai-offsite-backups/
#   ERDAI_BACKUP_RSYNC_MEDIA_TARGET=sg:/opt/erdai-offsite-backups/media/
#   ERDAI_OPS_NOTIFY_TOKEN=...
#   ERDAI_OPS_NOTIFY_URL=http://127.0.0.1:6282/api/v1/ops/notify
if [ -f /etc/erdai-backup.env ]; then
  set -a
  # shellcheck disable=SC1091
  . /etc/erdai-backup.env
  set +a
fi

if [ -n "${NISOO_INSTALL_ROOT:-}" ]; then
  INSTALL_ROOT=$NISOO_INSTALL_ROOT
elif [ -n "${ERDAI_INSTALL_ROOT:-}" ]; then
  INSTALL_ROOT=$ERDAI_INSTALL_ROOT
elif [ -d /opt/stacks/erdai ]; then
  INSTALL_ROOT=/opt/stacks/erdai
else
  INSTALL_ROOT=/opt/erdai-agent
fi

SRC_DB="${NISOO_BACKUP_DB:-${ERDAI_BACKUP_DB:-$INSTALL_ROOT/data/nisoo.sqlite3}}"
BK_DIR="${NISOO_BACKUP_DIR:-${ERDAI_BACKUP_DIR:-$INSTALL_ROOT/backups}}"
KEEP_LOCAL="${NISOO_BACKUP_KEEP_LOCAL:-${ERDAI_BACKUP_KEEP_LOCAL:-7}}"
MEDIA_DIR="${NISOO_BACKUP_MEDIA_DIR:-${ERDAI_BACKUP_MEDIA_DIR:-$INSTALL_ROOT/data/media}}"
RSYNC_SSH="${NISOO_BACKUP_RSYNC_SSH:-${ERDAI_BACKUP_RSYNC_SSH:-ssh -o BatchMode=yes -o ConnectTimeout=15}}"
NOTIFY_URL="${NISOO_OPS_NOTIFY_URL:-${ERDAI_OPS_NOTIFY_URL:-http://127.0.0.1:6282/api/v1/ops/notify}}"

send_failure_alert() {
  reason="$1"
  if [ -n "${ERDAI_OPS_NOTIFY_TOKEN:-}" ]; then
    payload=$(python3 -c 'import json,sys; print(json.dumps({"severity":"critical","source":"erdai-backup","title":"ErDai 数据库备份/异地同步异常","body":sys.argv[1]}))' "$reason" 2>/dev/null || printf '{}')
    curl -fsS --max-time 8 -X POST "$NOTIFY_URL" \
      -H "Content-Type: application/json" \
      -H "X-Ops-Notify-Token: $ERDAI_OPS_NOTIFY_TOKEN" \
      -d "$payload" >/dev/null 2>&1 || true
  fi
}

OUT_GZ=$(python3 - "$SRC_DB" "$BK_DIR" "$KEEP_LOCAL" <<'PY'
import datetime, glob, gzip, os, shutil, sqlite3, sys, tempfile

src_db, bk_dir, keep = sys.argv[1], sys.argv[2], max(1, int(sys.argv[3]))
os.makedirs(bk_dir, mode=0o700, exist_ok=True)
ts = datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%d-%H%M%S')
out_gz = os.path.join(bk_dir, f'erdai-core-{ts}.sqlite3.gz')
fd, tmp_db = tempfile.mkstemp(prefix=f'.erdai-backup-{ts}-', suffix='.sqlite3', dir=bk_dir)
os.close(fd)
os.chmod(tmp_db, 0o600)
tmp_gz = out_gz + '.tmp'

try:
    src = sqlite3.connect(f'file:{src_db}?mode=ro', uri=True, timeout=30)
    dst = sqlite3.connect(tmp_db)
    with dst:
        src.backup(dst)
    dst.close()
    src.close()

    with open(tmp_db, 'rb') as fin, gzip.open(tmp_gz, 'wb', compresslevel=6) as fout:
        shutil.copyfileobj(fin, fout)
    os.chmod(tmp_gz, 0o600)
    os.replace(tmp_gz, out_gz)
finally:
    for p in (tmp_db, tmp_gz):
        if os.path.exists(p):
            os.remove(p)

files = sorted(glob.glob(os.path.join(bk_dir, 'erdai-core-*.sqlite3.gz')))
for old in files[:-keep]:
    os.remove(old)

print(out_gz)
PY
) || {
  send_failure_alert "Local SQLite online backup failed for $SRC_DB"
  exit 1
}

SIZE_BYTES=$(wc -c < "$OUT_GZ" | tr -d ' ')
KEPT_COUNT=$(ls -1 "$BK_DIR"/erdai-core-*.sqlite3.gz 2>/dev/null | wc -l | tr -d ' ')
echo "BACKUP_OK: $OUT_GZ size=$SIZE_BYTES kept=$KEPT_COUNT"

OFFSITE_DONE=0
if [ -n "${ERDAI_BACKUP_RCLONE_REMOTE:-}" ]; then
  if command -v rclone >/dev/null 2>&1; then
    if rclone copy "$OUT_GZ" "$ERDAI_BACKUP_RCLONE_REMOTE"; then
      rclone delete --min-age "${ERDAI_BACKUP_REMOTE_RETENTION:-30d}" "$ERDAI_BACKUP_RCLONE_REMOTE" >/dev/null 2>&1 || true
      echo "OFFSITE_RCLONE_OK: $ERDAI_BACKUP_RCLONE_REMOTE"
      OFFSITE_DONE=1
    else
      send_failure_alert "rclone offsite backup failed to $ERDAI_BACKUP_RCLONE_REMOTE"
      exit 1
    fi
  else
    send_failure_alert "ERDAI_BACKUP_RCLONE_REMOTE is set but rclone binary is missing"
    exit 1
  fi
fi

if [ -n "${ERDAI_BACKUP_RSYNC_TARGET:-}" ]; then
  if rsync -az --no-owner --no-group --chmod=Fu=rw,go= -e "$RSYNC_SSH" "$OUT_GZ" "$ERDAI_BACKUP_RSYNC_TARGET"; then
    echo "OFFSITE_RSYNC_OK: $ERDAI_BACKUP_RSYNC_TARGET"
    OFFSITE_DONE=1
  else
    send_failure_alert "rsync offsite backup failed to $ERDAI_BACKUP_RSYNC_TARGET"
    exit 1
  fi
fi

if [ -n "${ERDAI_BACKUP_RSYNC_MEDIA_TARGET:-}" ] && [ -d "$MEDIA_DIR" ]; then
  if rsync -az --no-owner --no-group --chmod=Du=rwx,Fu=rw,go= -e "$RSYNC_SSH" "$MEDIA_DIR/" "$ERDAI_BACKUP_RSYNC_MEDIA_TARGET"; then
    echo "OFFSITE_MEDIA_RSYNC_OK: $ERDAI_BACKUP_RSYNC_MEDIA_TARGET"
    OFFSITE_DONE=1
  else
    send_failure_alert "rsync offsite media backup failed to $ERDAI_BACKUP_RSYNC_MEDIA_TARGET"
    exit 1
  fi
fi

if [ "$OFFSITE_DONE" -eq 0 ]; then
  echo "OFFSITE_SKIPPED: configure /etc/erdai-backup.env (ERDAI_BACKUP_RCLONE_REMOTE or ERDAI_BACKUP_RSYNC_TARGET)"
fi
