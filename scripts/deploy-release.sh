#!/bin/sh
set -eu

package_dir=${1:?usage: deploy-release.sh RELEASE_BUNDLE [--dry-run]}
mode=${2:-apply}
case "$mode" in apply|--dry-run) ;; *) echo "invalid mode" >&2; exit 2;; esac

# S6: parameterize cloud install root (NISOO_INSTALL_ROOT > ERDAI_INSTALL_ROOT > live /opt/stacks/erdai > /opt/erdai-agent)
if [ -n "${NISOO_INSTALL_ROOT:-}" ]; then
  root=$NISOO_INSTALL_ROOT
elif [ -n "${ERDAI_INSTALL_ROOT:-}" ]; then
  root=$ERDAI_INSTALL_ROOT
elif [ -d /opt/stacks/erdai ]; then
  root=/opt/stacks/erdai
else
  root=/opt/erdai-agent
fi
case "$root" in *[!A-Za-z0-9._/-]*|'') echo "invalid installation root: $root" >&2; exit 2 ;; esac
env_file=$root/.env
stamp=$(date -u +%Y%m%d-%H%M%S)
stage=
rollback_dir=
old_container=
old_image_ref=
old_image_id=
old_media_check_image_ref=
old_media_check_image_id=
old_channel_mode=off
channel_quiesced=0
swapped_app=0
rollback_armed=0
core_install_started=0
media_check_install_started=0

fail() { echo "$*" >&2; exit 1; }
manifest_value() {
  key=$1
  value=$(sed -n "s/^${key}=//p" "$package_dir/manifest.env")
  [ "$(printf '%s\n' "$value" | wc -l | tr -d ' ')" = 1 ] || fail "invalid manifest field: $key"
  [ -n "$value" ] || fail "missing manifest field: $key"
  printf '%s' "$value"
}
safe_value() {
  case "$1" in *[!A-Za-z0-9._:/@-]*|'') fail "unsafe manifest value";; esac
}
persist_env_value() {
  key=$1
  value=$2
  python3 - "$env_file" "$key" "$value" <<'PY'
import os, stat, sys
from pathlib import Path

env_path, key, value = Path(sys.argv[1]), sys.argv[2], sys.argv[3]
lines = env_path.read_text(encoding="utf-8").splitlines() if env_path.exists() else []
prefix = key + "="
out, updated = [], False
for line in lines:
    if line.startswith(prefix):
        out.append(prefix + value)
        updated = True
    else:
        out.append(line)
if not updated:
    out.append(prefix + value)
tmp = env_path.with_name("." + env_path.name + ".tmp")
mode = stat.S_IMODE(env_path.stat().st_mode) if env_path.exists() else 0o600
tmp.write_text("\n".join(out) + "\n", encoding="utf-8")
os.chmod(tmp, mode)
os.replace(tmp, env_path)
PY
}
cleanup() {
  status=$?
  trap - EXIT INT TERM
  if [ "$status" -ne 0 ] && [ "$rollback_armed" -eq 1 ]; then
    echo "release failed; restoring the temporary rollback point" >&2
    set +e
    if [ "$core_install_started" -eq 1 ]; then docker rm -f erdai-agent >/dev/null 2>&1 || true; fi
    if [ "$media_check_install_started" -eq 1 ]; then docker rm -f erdai-media-check >/dev/null 2>&1 || true; fi
    if [ -n "$old_media_check_image_ref" ]; then export ERDAI_MEDIA_CHECK_IMAGE="$old_media_check_image_ref"; fi
    [ -z "$old_image_ref" ] || docker image tag "$old_image_id" "$old_image_ref" >/dev/null 2>&1 || true
    [ -z "$old_media_check_image_ref" ] || docker image tag "$old_media_check_image_id" "$old_media_check_image_ref" >/dev/null 2>&1 || true
    # This pipeline only accepts schema-compatible releases. Preserve all
    # post-cutover ledger and receipt writes; snapshots are disaster recovery,
    # never an automatic rollback source.
    if [ "$swapped_app" -eq 1 ] && [ -d "$rollback_dir/app" ]; then
      rm -rf "$root/app"
      mv "$rollback_dir/app" "$root/app"
    fi
    if [ -f "$rollback_dir/.env" ]; then
      cp -a "$rollback_dir/.env" "$env_file"
    fi
    if [ -n "$old_container" ] && docker container inspect "$old_container" >/dev/null 2>&1; then
      docker rename "$old_container" erdai-agent >/dev/null 2>&1 && docker start erdai-agent >/dev/null 2>&1 || true
    elif [ "$core_install_started" -eq 0 ] && docker container inspect erdai-agent >/dev/null 2>&1; then
      docker start erdai-agent >/dev/null 2>&1 || true
    elif [ -n "$old_image_ref" ] && [ -f "$root/app/compose.production.yml" ]; then
      ERDAI_RELEASE_IMAGE="$old_image_ref" ERDAI_EMBEDDING_IMAGE="$embedding_image" \
        docker compose --env-file "$env_file" -f "$root/app/compose.production.yml" \
        up -d --no-build --force-recreate erdai-agent >/dev/null 2>&1 || true
    fi
    if [ "$media_check_install_started" -eq 1 ] && [ -n "$old_media_check_image_ref" ] && [ -f "$root/app/compose.production.yml" ]; then
      ERDAI_RELEASE_IMAGE="${old_image_ref:-$release_image}" ERDAI_EMBEDDING_IMAGE="$embedding_image" \
        docker compose --profile sidecars --env-file "$env_file" -f "$root/app/compose.production.yml" \
        up -d --no-build --force-recreate erdai-media-check >/dev/null 2>&1 || true
    fi
    attempt=0
    while docker container inspect erdai-agent >/dev/null 2>&1 && [ "$attempt" -lt 60 ]; do
      if curl -fsS http://127.0.0.1:6280/healthz >/dev/null 2>&1 &&
        [ "$(docker inspect -f '{{.State.Health.Status}}' erdai-agent)" = healthy ]; then
        ERDAI_INSTALL_ROOT="$root" "$root/app/scripts/set-channel-mode.sh" "$old_channel_mode" >/dev/null 2>&1 || true
        break
      fi
      attempt=$((attempt + 1))
      sleep 1
    done
  elif [ "$status" -ne 0 ] && [ "$channel_quiesced" -eq 1 ]; then
    set +e
    if docker ps --format '{{.Names}}' | grep -qx erdai-agent; then
      ERDAI_INSTALL_ROOT="$root" "$root/app/scripts/set-channel-mode.sh" "$old_channel_mode" >/dev/null 2>&1 || true
    fi
  fi
  [ -z "$stage" ] || rm -rf "$stage"
  if [ "$status" -eq 0 ] && [ "$mode" = --dry-run ]; then
    [ -z "$rollback_dir" ] || rm -rf "$rollback_dir"
  fi
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

[ "$(id -u)" -eq 0 ] || fail "run as root"
for command in docker flock python3 sha256sum curl; do command -v "$command" >/dev/null || fail "$command is required"; done
test -d "$package_dir"
for file in manifest.env SHA256SUMS images.tar app.tar.gz; do test -f "$package_dir/$file" || fail "missing $file"; done
(cd "$package_dir" && sha256sum -c SHA256SUMS)

release=$(manifest_value RELEASE_ID)
release_image=$(manifest_value RELEASE_IMAGE)
embedding_image=$(manifest_value EMBEDDING_IMAGE)
media_check_image=$(manifest_value MEDIA_CHECK_IMAGE)
export ERDAI_MEDIA_CHECK_IMAGE="$media_check_image"
schema=$(manifest_value SCHEMA_VERSION)
platform=$(manifest_value PLATFORM)
source_revision=$(manifest_value SOURCE_REVISION)
memory_total=$(manifest_value MEMORY_LIMIT_TOTAL_BYTES)
for value in "$release" "$release_image" "$embedding_image" "$media_check_image" "$platform" "$source_revision"; do safe_value "$value"; done
case "$schema:$memory_total" in *[!0-9:]*|:*) fail "invalid numeric manifest field";; esac
case "$platform" in
	linux/amd64|linux/arm64) ;;
	*) fail "unsupported release platform: $platform" ;;
esac
[ "$memory_total" -le 1717986918 ] || fail "release memory budget exceeds the 1.6-GiB VPS safety limit"

install -d -m 700 "$root"
exec 9>"$root/.erdai-agent-release.lock"
flock -n 9 || fail "another ErDai release is already running"
docker info >/dev/null
[ "$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')" = "$platform" ] || fail "Docker architecture mismatch"
test -f "$env_file" || fail "missing $env_file"
ERDAI_MEDIA_CHECK_TOKEN=$(python3 - "$env_file" <<'PY'
import re
import secrets
import sys
from pathlib import Path
token = ""
for line in Path(sys.argv[1]).read_text().splitlines():
    if line.startswith("ERDAI_MEDIA_CHECK_TOKEN="):
        token = line.split("=", 1)[1].strip().strip("\"'")
if token and not re.fullmatch(r"[A-Za-z0-9_-]{32,128}", token):
    raise SystemExit("invalid media checker token")
print(token or secrets.token_urlsafe(32))
PY
)
export ERDAI_MEDIA_CHECK_TOKEN
test -d "$root/data" || fail "missing $root/data"
python3 - "$root/data/nisoo.sqlite3" "$schema" <<'PY'
import sqlite3
import sys
with sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True) as db:
    current = db.execute("PRAGMA user_version").fetchone()[0]
if current != int(sys.argv[2]):
    raise SystemExit("schema-changing deployment requires a separately reviewed migration and data-safe rollback")
PY
embedding_model_file=$(python3 - "$env_file" <<'PY'
import re
import sys
from pathlib import Path

model_file = "bge-small-zh-v1.5-q4_k_m.gguf"
for line in Path(sys.argv[1]).read_text().splitlines():
    if line.startswith("ERDAI_EMBEDDING_MODEL_FILE="):
        val = line.split("=", 1)[1].strip().strip("\"'")
        if val:
            model_file = val
        break
if not re.fullmatch(r"[A-Za-z0-9._-]+", model_file):
    raise SystemExit(f"invalid ERDAI_EMBEDDING_MODEL_FILE: {model_file}")
print(model_file)
PY
)
test -r "$root/models/$embedding_model_file" || fail "embedding model is missing: $embedding_model_file"
docker container inspect erdai-embedding >/dev/null 2>&1 || fail "embedding container must already exist"
docker network inspect erdai-agent-internal >/dev/null
docker network inspect grok-egress >/dev/null
[ "$(awk '/MemAvailable:/ {print $2}' /proc/meminfo)" -ge 393216 ] || fail "less than 384 MiB RAM is available"
[ "$(df -Pk "$root" | awk 'NR == 2 {print $4}')" -ge 524288 ] || fail "less than 512 MiB disk is available"

stage=$root/.release-$release-$stamp
rollback_dir=$root/.rollback-$release-$stamp
install -d -m 700 "$stage" "$rollback_dir"
tar -xzf "$package_dir/app.tar.gz" -C "$stage"
test -f "$stage/compose.production.yml"
test -x "$stage/scripts/verify-production.sh"
chmod 755 "$stage"
chown root:root "$stage"
ERDAI_RELEASE_IMAGE="$release_image" ERDAI_EMBEDDING_IMAGE="$embedding_image" docker compose --profile sidecars --env-file "$env_file" -f "$stage/compose.production.yml" config -q

if [ "$mode" = --dry-run ]; then
  printf 'dry_run=ok\nrelease=%s\nimage=%s\nschema=%s\n' "$release" "$release_image" "$schema"
  exit 0
fi

docker load --input "$package_dir/images.tar" >/dev/null
core_image_id=$(docker image inspect -f '{{.Id}}' "$release_image")
[ "$(docker image inspect -f '{{ index .Config.Labels "org.opencontainers.image.version" }}' "$release_image")" = "$release" ] || fail "loaded Core version label does not match manifest"
[ "$(docker image inspect -f '{{ index .Config.Labels "org.opencontainers.image.revision" }}' "$release_image")" = "$source_revision" ] || fail "loaded Core revision label does not match manifest"
[ "$(docker image inspect -f '{{.Os}}/{{.Architecture}}' "$release_image")" = "$platform" ] || fail "loaded Core platform does not match manifest"
docker image inspect "$embedding_image" >/dev/null 2>&1 || fail "immutable embedding image is unavailable"
docker image inspect "$media_check_image" >/dev/null 2>&1 || fail "media checker image is unavailable"
[ "$(docker image inspect -f '{{.Os}}/{{.Architecture}}' "$media_check_image")" = "$platform" ] || fail "media checker platform does not match manifest"
[ "$(docker image inspect -f '{{ index .Config.Labels "org.opencontainers.image.version" }}' "$media_check_image")" = "$release" ] || fail "media checker version does not match manifest"
[ "$(docker image inspect -f '{{ index .Config.Labels "org.opencontainers.image.revision" }}' "$media_check_image")" = "$source_revision" ] || fail "media checker revision does not match manifest"
[ "$(docker inspect -f '{{.Config.Image}}' erdai-embedding)" = "$embedding_image" ] || fail "running embedding reference differs; upgrade it separately"
if docker container inspect erdai-agent >/dev/null 2>&1; then
  old_image_ref=$(docker container inspect -f '{{.Config.Image}}' erdai-agent)
  old_image_id=$(docker container inspect -f '{{.Image}}' erdai-agent)
fi
if docker container inspect erdai-media-check >/dev/null 2>&1; then
  old_media_check_image_ref=$(docker container inspect -f '{{.Config.Image}}' erdai-media-check)
  old_media_check_image_id=$(docker container inspect -f '{{.Image}}' erdai-media-check)
fi
old_channel_mode=$(python3 - "$root/data/nisoo.sqlite3" <<'PY'
import json
import sqlite3
import sys

mode = "off"
try:
    with sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True) as database:
        row = database.execute(
            "SELECT config_json FROM integration_settings WHERE id = 'channel_runtime'"
        ).fetchone()
        if row:
            mode = json.loads(row[0]).get("mode", "off")
except (OSError, sqlite3.Error, TypeError, ValueError):
    pass
print(mode if mode in {"off", "shadow", "active"} else "off")
PY
)
cp -a "$env_file" "$rollback_dir/.env"
if docker ps --format '{{.Names}}' | grep -qx erdai-agent; then
  channel_quiesced=1
  ERDAI_INSTALL_ROOT="$root" "$stage/scripts/set-channel-mode.sh" off
  sleep "${ERDAI_DRAIN_SECONDS:-15}"
fi

# Stop all runtime writers before the snapshot so rollback includes every
# committed delivery receipt and ledger entry at cutover.
if docker container inspect erdai-agent >/dev/null 2>&1; then
  rollback_armed=1
  docker stop --time 300 erdai-agent >/dev/null
  docker rename erdai-agent "erdai-agent-rollback-$release-$stamp"
  old_container=erdai-agent-rollback-$release-$stamp
fi

python3 - "$root/data/nisoo.sqlite3" "$rollback_dir/nisoo.sqlite3" "$root/data/erdai-runtime.sqlite3" "$rollback_dir/erdai-runtime.sqlite3" <<'PY'
import os
import sqlite3
import sys
for index, (source_path, target_path) in enumerate(zip(sys.argv[1::2], sys.argv[2::2])):
    if index > 0 and not os.path.exists(source_path):
        continue
    with sqlite3.connect(f"file:{source_path}?mode=ro", uri=True) as source:
        with sqlite3.connect(target_path + ".partial") as target:
            source.backup(target)
            assert target.execute("PRAGMA quick_check").fetchone()[0] == "ok"
    os.replace(target_path + ".partial", target_path)
PY

rollback_armed=1
swapped_app=1
if [ -d "$root/app" ]; then mv "$root/app" "$rollback_dir/app"; fi
mv "$stage" "$root/app"
stage=

media_check_install_started=1
if [ ! -d "$root/data/media" ]; then install -d -m 700 -o 1000 -g 1000 "$root/data/media"; fi
ERDAI_RELEASE_IMAGE="$release_image" ERDAI_EMBEDDING_IMAGE="$embedding_image" docker compose --profile sidecars --env-file "$env_file" -f "$root/app/compose.production.yml" up -d --no-build --force-recreate erdai-media-check
attempt=0
while [ "$attempt" -lt 60 ]; do
  if [ "$(docker inspect -f '{{.State.Health.Status}}' erdai-media-check 2>/dev/null || true)" = healthy ]; then break; fi
  attempt=$((attempt + 1)); sleep 1
done
[ "$attempt" -lt 60 ] || fail "media checker did not become healthy"
core_install_started=1
ERDAI_RELEASE_IMAGE="$release_image" ERDAI_EMBEDDING_IMAGE="$embedding_image" docker compose --env-file "$env_file" -f "$root/app/compose.production.yml" up -d --no-build --force-recreate erdai-agent
attempt=0
while [ "$attempt" -lt 180 ]; do
  if curl -fsS http://127.0.0.1:6280/healthz >/dev/null 2>&1 && curl -fsS http://127.0.0.1:6282/healthz >/dev/null 2>&1 && [ "$(docker inspect -f '{{.State.Health.Status}}' erdai-agent)" = healthy ]; then break; fi
  attempt=$((attempt + 1)); sleep 1
done
[ "$attempt" -lt 180 ] || { docker logs --tail 250 erdai-agent; fail "Core did not become healthy"; }
if docker container inspect erdai-monitor-browser >/dev/null 2>&1; then
  docker rm -f erdai-monitor-browser >/dev/null 2>&1 || true
fi

core_memory=$(docker inspect -f '{{.HostConfig.Memory}}' erdai-agent)
[ "$core_memory" -le 536870912 ] || fail "Core memory limit exceeds the release safety budget"
if docker container inspect erdai-embedding >/dev/null 2>&1; then
  [ "$(docker inspect -f '{{.State.Health.Status}}' erdai-embedding)" = healthy ] || fail "embedding is not healthy"
  embedding_memory=$(docker inspect -f '{{.HostConfig.Memory}}' erdai-embedding)
  media_check_memory=$(docker inspect -f '{{.HostConfig.Memory}}' erdai-media-check)
  [ $((core_memory + embedding_memory + media_check_memory)) -le "$memory_total" ] || fail "container memory limits exceed the release budget"
fi
[ "$(docker inspect -f '{{.State.OOMKilled}}' erdai-agent)" = false ] || fail "Core was OOM-killed"
[ "$(docker inspect -f '{{.RestartCount}}' erdai-agent)" = 0 ] || fail "Core restarted during cutover"

ERDAI_RELEASE_IMAGE="$release_image" ERDAI_EMBEDDING_IMAGE="$embedding_image" "$root/app/scripts/verify-production.sh" off "$release_image" "$schema" "$memory_total"
ERDAI_INSTALL_ROOT="$root" "$root/app/scripts/set-channel-mode.sh" "$old_channel_mode"
channel_quiesced=0
persist_env_value ERDAI_RELEASE_IMAGE "$release_image"
persist_env_value ERDAI_MEDIA_CHECK_IMAGE "$media_check_image"
persist_env_value ERDAI_MEDIA_CHECK_TOKEN "$ERDAI_MEDIA_CHECK_TOKEN"
# Keep one usable rollback point; the operator can retire the prior point
# after checking ownership and completing post-release acceptance.
printf 'old_container=%s\nold_image_ref=%s\nold_image_id=%s\nold_channel_mode=%s\n' \
  "$old_container" "$old_image_ref" "$old_image_id" "$old_channel_mode" > "$rollback_dir/rollback.env"
printf 'old_media_check_image_ref=%s\nold_media_check_image_id=%s\n' "$old_media_check_image_ref" "$old_media_check_image_id" >> "$rollback_dir/rollback.env"
rollback_armed=0
printf 'release=%s\nimage=%s\nschema=%s\nchannel_mode=%s\nrollback=%s\n' "$release" "$release_image" "$schema" "$old_channel_mode" "$rollback_dir"
