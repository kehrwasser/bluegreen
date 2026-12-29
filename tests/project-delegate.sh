#!/usr/bin/env bash
# Real Docker/Caddy smoke test for automatic project delegates.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
project="bgauto$(date +%s)$$"
delegate="bluegreen-${project}-delegate"
cleanup() {
  status=$?
  if [[ "$status" != 0 ]]; then
    docker ps -a --filter "label=com.docker.compose.project=$project" || true
    docker logs "$delegate" 2>&1 || true
    docker compose -f "$work/compose.old.yml" logs || true
  fi
  docker rm -fv "$delegate" >/dev/null 2>&1 || true
  docker compose -f "$work/compose.old.yml" down --remove-orphans --volumes >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
(cd "$root"; go build -o "$work/bluegreen" ./cmd/bluegreen)
for version in old new; do
  cat > "$work/compose.$version.yml" <<EOF
name: $project
services:
  frontend:
    image: nginx:alpine
    command: ["/bin/sh", "-c", "echo frontend-$version > /usr/share/nginx/html/index.html; exec nginx -g 'daemon off;'"]
    ports: ["28080:80"]
  backend:
    image: nginx:alpine
    command: ["/bin/sh", "-c", "echo backend-$version > /usr/share/nginx/html/index.html; exec nginx -g 'daemon off;'"]
    ports: ["28081:80"]
  internal:
    image: nginx:alpine
EOF
done
cd "$work"
docker compose -f compose.old.yml up -d --wait
./bluegreen delegate up -f compose.old.yml
check_response() {
  local url="$1" expected="$2" response
  response="$(curl --noproxy '*' --fail --silent --show-error --retry 8 --retry-all-errors --max-time 10 "$url")"
  printf '%s -> %s\n' "$url" "$response"
  if [[ "$response" != "$expected" ]]; then
    echo "Expected: $expected" >&2
    return 1
  fi
}
check_response http://127.0.0.1:28080 frontend-old
check_response http://127.0.0.1:28081 backend-old
check_response http://127.0.0.1:38080 frontend-old
check_response http://127.0.0.1:38081 backend-old
./bluegreen delegate list --project "$project" | grep 'frontend:80'
if ./bluegreen apply --current compose.old.yml --target compose.new.yml --plain; then
  echo "Expected missing healthchecks to reject deployment" >&2
  exit 1
fi
check_response http://127.0.0.1:38080 frontend-old
backend_id="$(docker compose -f compose.old.yml ps -q backend)"
./bluegreen apply --current compose.old.yml --target compose.new.yml --service frontend --accept-no-healthchecks --plain | tee "$work/selected.log"
grep 'Caddy http://127.0.0.1:38080 → frontend-green:80' "$work/selected.log"
grep 'Caddy http://127.0.0.1:38080 → frontend:80' "$work/selected.log"
[[ "$(docker compose -f compose.old.yml ps -q backend)" == "$backend_id" ]]
check_response http://127.0.0.1:38080 frontend-new
check_response http://127.0.0.1:38081 backend-old
# Restore only the selected service, then exercise the complete deployment.
./bluegreen apply --current compose.old.yml --target compose.new.yml --service frontend --accept-no-healthchecks --rollback --plain
check_response http://127.0.0.1:38080 frontend-old
./bluegreen apply --current compose.old.yml --target compose.new.yml --accept-no-healthchecks --plain
check_response http://127.0.0.1:38080 frontend-new
check_response http://127.0.0.1:38081 backend-new
[[ "$(docker ps --filter "label=io.bluegreen.project=$project" --format '{{.Names}}')" == "$delegate" ]]
[[ -z "$(docker ps -a --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=frontend-green" --format '{{.ID}}')" ]]
[[ -z "$(docker ps -a --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=backend-green" --format '{{.ID}}')" ]]
echo "PASS: one automatically discovered delegate, two services, no explicit healthchecks"


# An enabled but failing healthcheck must not be bypassed by the opt-in.
cat > compose.bad.yml <<EOF
name: $project
services:
  frontend:
    image: nginx:alpine
    command: ["/bin/sh", "-c", "echo bad > /usr/share/nginx/html/index.html; exec nginx -g 'daemon off;'"]
    ports: ["28080:80"]
    healthcheck:
      test: ["CMD", "false"]
      interval: 1s
      timeout: 1s
      retries: 1
  backend:
    image: nginx:alpine
    command: ["/bin/sh", "-c", "echo backend-new > /usr/share/nginx/html/index.html; exec nginx -g 'daemon off;'"]
    ports: ["28081:80"]
  internal:
    image: nginx:alpine
EOF
if ./bluegreen apply --current compose.new.yml --target compose.bad.yml --service frontend --accept-no-healthchecks --plain; then
  echo "Expected unhealthy green to be rejected" >&2
  exit 1
fi
if ./bluegreen delegate down --project "$project" --confirm-proxy-redirected; then
  echo "Expected delegate down to refuse unfinished deployment" >&2
  exit 1
fi
check_response http://127.0.0.1:38080 frontend-new
./bluegreen apply --current compose.new.yml --target compose.bad.yml --service frontend --rollback --accept-no-healthchecks --plain
./bluegreen delegate list --project "$project" --json | grep 'frontend:80'
if ./bluegreen delegate down --project "$project"; then
  echo "Expected delegate down to require confirmation" >&2
  exit 1
fi
./bluegreen delegate down --project "$project" --confirm-proxy-redirected
check_response http://127.0.0.1:28080 frontend-new
check_response http://127.0.0.1:28081 backend-new
[[ -z "$(docker ps -a --filter "label=io.bluegreen.project=$project" --format '{{.ID}}')" ]]
