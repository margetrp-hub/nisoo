#!/bin/sh
set -eu

model_file=${1:?usage: switch-embedding-model.sh MODEL_FILENAME [ROOT]}
root=${2:-${NISOO_INSTALL_ROOT:-${ERDAI_INSTALL_ROOT:-}}}
if [ -z "$root" ]; then
  if [ -d /opt/stacks/erdai ]; then root=/opt/stacks/erdai; else root=/opt/erdai-agent; fi
fi
env_file=$root/.env
if [ -f "$root/compose.yml" ]; then
  compose_file=$root/compose.yml
else
  compose_file=$root/app/compose.production.yml
fi

fail() { echo "$*" >&2; exit 1; }

case "$model_file" in
  *[!A-Za-z0-9._-]*|''|*..*|/*)
    fail "invalid model filename: $model_file"
    ;;
esac

[ "$(id -u)" -eq 0 ] || fail "run as root"
for command in docker python3 curl; do
  command -v "$command" >/dev/null || fail "$command is required"
done
test -f "$env_file" || fail "missing $env_file"
test -f "$compose_file" || fail "missing $compose_file"
test -r "$root/models/$model_file" || fail "embedding model not readable: $root/models/$model_file"

# Preserve current images if not already exported in .env
env_get() {
  python3 - "$env_file" "$1" <<'PY'
import sys
from pathlib import Path
key = sys.argv[2] + "="
for line in Path(sys.argv[1]).read_text().splitlines():
    if line.startswith(key):
        print(line[len(key):].strip().strip("\"'"))
        break
PY
}

release_image=${ERDAI_RELEASE_IMAGE:-$(env_get ERDAI_RELEASE_IMAGE)}
if [ -z "$release_image" ] && docker container inspect erdai-agent >/dev/null 2>&1; then
  release_image=$(docker inspect -f '{{.Config.Image}}' erdai-agent)
fi
embedding_image=${ERDAI_EMBEDDING_IMAGE:-$(env_get ERDAI_EMBEDDING_IMAGE)}
if [ -z "$embedding_image" ] && docker container inspect erdai-embedding >/dev/null 2>&1; then
  embedding_image=$(docker inspect -f '{{.Config.Image}}' erdai-embedding)
fi
media_check_image=${ERDAI_MEDIA_CHECK_IMAGE:-$(env_get ERDAI_MEDIA_CHECK_IMAGE)}
if [ -z "$media_check_image" ] && docker container inspect erdai-media-check >/dev/null 2>&1; then
  media_check_image=$(docker inspect -f '{{.Config.Image}}' erdai-media-check)
fi

export ERDAI_RELEASE_IMAGE="${release_image:-}"
export ERDAI_EMBEDDING_IMAGE="${embedding_image:-}"
export ERDAI_MEDIA_CHECK_IMAGE="${media_check_image:-}"

backup_env=$(mktemp "${env_file}.bak.XXXXXX")
cp -p "$env_file" "$backup_env"
rolled_back=0

rollback() {
  status=$?
  trap - EXIT INT TERM
  if [ "$status" -ne 0 ] && [ "$rolled_back" -eq 0 ]; then
    rolled_back=1
    echo "switch failed; restoring $env_file and recreating previous erdai-embedding..." >&2
    set +e
    cp -p "$backup_env" "$env_file"
    docker compose --profile sidecars --env-file "$env_file" -f "$compose_file" up -d --no-build --force-recreate erdai-embedding >/dev/null 2>&1
    rm -f "$backup_env"
  else
    rm -f "$backup_env"
  fi
  exit "$status"
}
trap rollback EXIT INT TERM

python3 - "$env_file" "$model_file" <<'PY'
import sys
from pathlib import Path

env_path = Path(sys.argv[1])
model_val = sys.argv[2]
lines = env_path.read_text().splitlines()
updated = False
out = []
for line in lines:
    if line.startswith("ERDAI_EMBEDDING_MODEL_FILE="):
        out.append(f"ERDAI_EMBEDDING_MODEL_FILE={model_val}")
        updated = True
    else:
        out.append(line)
if not updated:
    out.append(f"ERDAI_EMBEDDING_MODEL_FILE={model_val}")
env_path.write_text("\n".join(out) + "\n")
PY

docker compose --profile sidecars --env-file "$env_file" -f "$compose_file" config -q
docker compose --profile sidecars --env-file "$env_file" -f "$compose_file" up -d --no-build --force-recreate erdai-embedding

attempt=0
while [ "$attempt" -lt 90 ]; do
  if [ "$(docker inspect -f '{{.State.Health.Status}}' erdai-embedding 2>/dev/null || true)" = "healthy" ]; then
    break
  fi
  attempt=$((attempt + 1))
  sleep 1
done
[ "$attempt" -lt 90 ] || {
  docker logs --tail 100 erdai-embedding >&2 || true
  fail "erdai-embedding did not become healthy within 90s"
}

active_args=$(docker inspect -f '{{join .Args " "}}' erdai-embedding)
case "$active_args" in
  *"/models/$model_file"*) ;;
  *) fail "erdai-embedding args did not load /models/$model_file: $active_args" ;;
esac

[ "$(docker inspect -f '{{.State.OOMKilled}}' erdai-embedding)" = "false" ] || fail "erdai-embedding was OOM-killed"

printf 'switched=ok\nmodel=%s\nhealth=healthy\n' "$model_file"
