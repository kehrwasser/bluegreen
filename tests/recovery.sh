#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
work="$(mktemp -d)"
project="bgrecovery$(date +%s)$$"
proxy="$project-proxy"
cleanup() {
  docker rm -f "$proxy" >/dev/null 2>&1 || true
  docker compose -p "$project" -f "$work/old.yml" down --remove-orphans >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
export XDG_CONFIG_HOME="$work/config"
go build -o "$work/bluegreen" ./cmd/bluegreen
for version in old new bad; do
  health=true
  if [[ "$version" == bad ]]; then health=false; fi
  cat > "$work/$version.yml" <<EOF
name: $project
services:
  api:
    image: nginx:alpine
    command: ["/bin/sh", "-c", "echo $version > /usr/share/nginx/html/index.html; exec nginx -g 'daemon off;'"]
    stop_signal: SIGQUIT
    healthcheck:
      test: ["CMD", "$health"]
      interval: 1s
      timeout: 2s
      retries: 2
EOF
done
docker compose -f "$work/old.yml" up -d --wait
"$work/bluegreen" delegate up --name "$proxy" --network "${project}_default" --host-port 18084 --service api --port 80
expect_version() {
  local expected="$1"
  for attempt in $(seq 1 30); do
    if [[ "$(curl -fsS --max-time 2 http://127.0.0.1:18084/ 2>/dev/null || true)" == "$expected" ]]; then return 0; fi
    sleep 1
  done
  echo "FAIL: expected $expected" >&2
  return 1
}
apply() {
  local target="$1"
  shift
  "$work/bluegreen" apply --old "$work/old.yml" --new "$work/$target.yml" --route "api=$proxy,${project}_default,18084,80" --timeout 2m --plain --yes "$@"
}
no_green() {
  [[ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=api-green")" ]]
}
expect_version old
original="$(docker compose -f "$work/old.yml" ps -q api)"
if apply bad; then echo "FAIL: unhealthy target accepted" >&2; exit 1; fi
expect_version old
apply bad --rollback
expect_version old
no_green
[[ "$(docker compose -f "$work/old.yml" ps -q api)" == "$original" ]]
echo "PASS: failed expansion rolled back without recreating original"
apply new
expect_version new
no_green
apply new --rollback
expect_version old
no_green
echo "PASS: completed deployment reversed"
# Interrupt the first action by making its delegate unavailable. Expansion
# succeeds, traffic switch fails, and resume must continue after expansion.
docker stop "$proxy"
if apply new; then echo "FAIL: unavailable delegate accepted" >&2; exit 1; fi
green="$(docker compose -f "$work/new.yml" ps -q api 2>/dev/null || true)"
green="$(docker ps -q --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=api-green")"
[[ -n "$green" ]]
docker start "$proxy"
apply new --resume
expect_version new
no_green
echo "PASS: deployment resumed after delegate failure"
