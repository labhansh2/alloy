#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$root"

if ! docker buildx version >/dev/null 2>&1; then
  echo "The smoke run requires Docker Buildx/BuildKit; install or configure the CLI plugin first." >&2
  exit 1
fi
export DOCKER_BUILDKIT=1

for target in server events codex opencode; do
  docker build -f examples/alpha/smoke/Dockerfile --target "$target" -t "alloy-alpha-smoke:$target" .
done

prefix="alloy-alpha-smoke-$$"
server="$prefix-server"
subscriber="$prefix-subscriber"
opencode="$prefix-opencode"
codex="$prefix-codex"

cleanup() {
  status=$?
  if (( status != 0 )); then
    for name in "$server" "$subscriber" "$opencode" "$codex"; do
      echo "--- $name ---" >&2
      docker logs "$name" >&2 || true
    done
  fi
  docker rm -f "$codex" "$opencode" "$subscriber" "$server" >/dev/null 2>&1 || true
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

wait_for() {
  for ((i=0; i<90; i++)); do
    if "$@"; then
      return
    fi
    sleep 1
  done
  echo "Timed out waiting for $*" >&2
  return 1
}

log_contains() {
  local logs
  logs=$(docker logs "$1" 2>&1)
  [[ "$logs" == *"$2"* ]]
}

SMOKE_PUBLISHER_TOKEN=$(openssl rand -hex 32)
SMOKE_SUBSCRIBER_TOKEN=$(openssl rand -hex 32)
SMOKE_CODEX_TOKEN=$(openssl rand -hex 32)
SMOKE_OPENCODE_TOKEN=$(openssl rand -hex 32)
export SMOKE_PUBLISHER_TOKEN SMOKE_SUBSCRIBER_TOKEN SMOKE_CODEX_TOKEN SMOKE_OPENCODE_TOKEN

docker run -d --init --name "$server" --network none \
  -e SMOKE_PUBLISHER_TOKEN -e SMOKE_SUBSCRIBER_TOKEN -e SMOKE_CODEX_TOKEN -e SMOKE_OPENCODE_TOKEN \
  alloy-alpha-smoke:server >/dev/null
wait_for log_contains "$server" "Alloy server: http://127.0.0.1:"
ALLOY_SERVER_URL=$(docker logs "$server" 2>&1 | sed -n 's/^.*Alloy server: \(http:\/\/127\.0\.0\.1:[0-9]*\)$/\1/p')
export ALLOY_SERVER_URL

# Separate filesystems and process namespaces; shared loopback for Alloy's local API.
binding=(--init --network "container:$server" -e ALLOY_SERVER_URL -e ALLOY_CLIENT_TOKEN)
ALLOY_CLIENT_TOKEN="$SMOKE_SUBSCRIBER_TOKEN" docker run -d --name "$subscriber" "${binding[@]}" \
  alloy-alpha-smoke:events event-subscriber-node >/dev/null
wait_for log_contains "$subscriber" "Listening on alpha.message.v1"
docker stop "$subscriber" >/dev/null

receipt=$(ALLOY_CLIENT_TOKEN="$SMOKE_PUBLISHER_TOKEN" docker run --rm "${binding[@]}" \
  alloy-alpha-smoke:events event-publisher-node -message "published while offline")
echo "$receipt"
read -r _ message_id _ <<<"$receipt"
test -n "$message_id"

docker start "$subscriber" >/dev/null
wait_for log_contains "$subscriber" "Received $message_id from event-publisher-node: \"published while offline\""
ALLOY_CLIENT_TOKEN="$SMOKE_OPENCODE_TOKEN" docker run -d --name "$opencode" "${binding[@]}" alloy-alpha-smoke:opencode >/dev/null
wait_for log_contains "$opencode" "Listening for alpha.harness.codex.message.v1"
ALLOY_CLIENT_TOKEN="$SMOKE_CODEX_TOKEN" docker run -d --name "$codex" "${binding[@]}" alloy-alpha-smoke:codex codex-relay-node -start >/dev/null

verified() {
  docker exec "$server" python3 /fixture.py "$message_id" 2>/dev/null
}
if ! wait_for verified; then
  docker exec "$server" python3 /fixture.py "$message_id"
fi
