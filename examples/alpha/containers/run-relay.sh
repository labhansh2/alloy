#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$root"

context=${DOCKER_CONTEXT:-colima-alloy-alpha}
server_url=${ALLOY_SERVER_URL:?Set ALLOY_SERVER_URL to the running host Alloy server URL}
host_port=${server_url##*:}
server_port=${host_port%%/*}
[[ "$server_port" =~ ^[0-9]+$ ]] || {
  echo "ALLOY_SERVER_URL must end with a loopback port, such as http://127.0.0.1:50404" >&2
  exit 2
}

mkdir -p "$HOME/.cache"
docker_config=$(mktemp -d "$HOME/.cache/alloy-alpha-docker.XXXXXX")
plugin_dir="$(brew --prefix)/lib/docker/cli-plugins"
printf '{"cliPluginsExtraDirs":["%s"]}\n' "$plugin_dir" > "$docker_config/config.json"
if [[ -d "$HOME/.docker/contexts" ]]; then
  ln -s "$HOME/.docker/contexts" "$docker_config/contexts"
fi
export DOCKER_CONFIG="$docker_config"

docker --context "$context" buildx build --load --progress=plain -f examples/alpha/smoke/Dockerfile --target codex -t alloy-alpha-smoke:codex .
docker --context "$context" buildx build --load --progress=plain -f examples/alpha/smoke/Dockerfile --target opencode -t alloy-alpha-smoke:opencode .

run_dir=$(mktemp -d "$HOME/.cache/alloy-alpha-relay.XXXXXX")
chmod 700 "$run_dir"
codex_secret="$run_dir/codex.env"
opencode_secret="$run_dir/opencode.env"

python3 - "$root/examples/alpha/server/.env" "$codex_secret" "$opencode_secret" <<'PY'
import os
import sys
from pathlib import Path

values = {}
for line in Path(sys.argv[1]).read_text().splitlines():
    if line and not line.lstrip().startswith("#") and "=" in line:
        name, value = line.split("=", 1)
        values[name.strip()] = value.strip().strip("\"'")

for name, variable in (("codex", "ALLOY_CODEX_RELAY_TOKEN"), ("opencode", "ALLOY_OPENCODE_RELAY_TOKEN")):
    token = os.environ.get(variable) or values.get(variable, "")
    if len(token) < 32:
        raise SystemExit(f"missing or invalid {variable} in server/.env")
    Path(sys.argv[2 if name == "codex" else 3]).write_text(f"ALLOY_CLIENT_TOKEN={token}\n")
    os.chmod(sys.argv[2 if name == "codex" else 3], 0o444)
PY

prefix="alloy-alpha-relay-$$"
codex="$prefix-codex"
opencode="$prefix-opencode"
codex_network="$prefix-codex-net"
opencode_network="$prefix-opencode-net"

cleanup() {
  docker --context "$context" rm -f "$codex" "$opencode" >/dev/null 2>&1 || true
  docker --context "$context" network rm "$codex_network" "$opencode_network" >/dev/null 2>&1 || true
  rm -f "$codex_secret" "$opencode_secret"
  rmdir "$run_dir" 2>/dev/null || true
  rm -f "$docker_config/config.json" "$docker_config/contexts"
  rmdir "$docker_config" 2>/dev/null || true
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

server_url="http://host.docker.internal:$server_port"
docker --context "$context" network create "$codex_network" >/dev/null
docker --context "$context" network create "$opencode_network" >/dev/null
docker_args=(--rm --init)

docker --context "$context" run -d --name "$opencode" --network "$opencode_network" "${docker_args[@]}" \
  --mount "type=bind,src=$opencode_secret,dst=/run/secrets/node.env,readonly" \
  alloy-alpha-smoke:opencode opencode-relay-node -server "$server_url" >/dev/null

docker --context "$context" run -d --name "$codex" --network "$codex_network" "${docker_args[@]}" \
  --mount "type=bind,src=$codex_secret,dst=/run/secrets/node.env,readonly" \
  alloy-alpha-smoke:codex codex-relay-node -server "$server_url" -start >/dev/null

if [[ ${ALLOY_RELAY_EXTERNAL_LOGS:-0} == 1 ]]; then
  echo "Codex container: $codex"
  echo "OpenCode container: $opencode"

  while [[ $(docker --context "$context" inspect --format '{{.State.Running}}' "$codex" 2>/dev/null || echo false) == true &&
    $(docker --context "$context" inspect --format '{{.State.Running}}' "$opencode" 2>/dev/null || echo false) == true ]]; do
    sleep 1
  done

  exit 1
fi

docker --context "$context" logs --follow --since 0s "$opencode" | sed 's/^/[opencode] /' &
opencode_logs=$!
docker --context "$context" logs --follow --since 0s "$codex" | sed 's/^/[codex] /' &
codex_logs=$!

wait "$opencode_logs" "$codex_logs"
