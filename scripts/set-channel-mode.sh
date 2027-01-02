#!/bin/sh
set -eu

mode=${1:?usage: set-channel-mode.sh off|shadow|active}
case "$mode" in
	off|shadow|active) ;;
	*) echo "invalid channel mode: $mode" >&2; exit 2 ;;
esac

if [ -n "${NISOO_INSTALL_ROOT:-}" ]; then
  root=$NISOO_INSTALL_ROOT
elif [ -n "${ERDAI_INSTALL_ROOT:-}" ]; then
  root=$ERDAI_INSTALL_ROOT
elif [ -d /opt/stacks/erdai ]; then
  root=/opt/stacks/erdai
else
  root=/opt/erdai-agent
fi
env_file=$root/.env
admin_token=$(sed -n 's/^NISOO_ADMIN_TOKEN=//p' "$env_file" | tail -n 1 | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' -e 's/^"//' -e 's/"$//' -e "s/^'//" -e "s/'$//")
if [ -z "$admin_token" ]; then
  admin_token=$(sed -n 's/^ERDAI_ADMIN_TOKEN=//p' "$env_file" | tail -n 1 | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' -e 's/^"//' -e 's/"$//' -e "s/^'//" -e "s/'$//")
fi
test "${#admin_token}" -ge 32

output=$(mktemp /tmp/erdai-channel-mode.XXXXXX)
trap 'rm -f "$output"' EXIT INT TERM

# Read the current settings and change only mode. Deployment must not reset
# operator-selected capture or delivery polling settings.
curl -fsS -o "$output" \
	http://127.0.0.1:6282/api/v1/integrations/channel_runtime \
	-H "X-Erdai-Admin-Token: $admin_token"
payload=$(python3 - "$output" "$mode" <<'PY'
import json
import sys

config = json.load(open(sys.argv[1], encoding="utf-8"))["data"]["config"]
config["mode"] = sys.argv[2]
print(json.dumps(config))
PY
)

curl -fsS -o "$output" -X PUT \
	http://127.0.0.1:6282/api/v1/integrations/channel_runtime \
	-H 'content-type: application/json' \
	-H "X-Erdai-Admin-Token: $admin_token" \
	--data "$payload"

python3 - "$output" "$mode" <<'PY'
import json
import sys

config = json.load(open(sys.argv[1], encoding="utf-8"))["data"]["config"]
assert config["mode"] == sys.argv[2], config
print(f"channel_mode={config['mode']}")
PY
