#!/usr/bin/env bash
# Real Docker/Caddy smoke test for automatic project delegates.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
project="bgauto$(date +%s)$$"
delegate="bluegreen-${project}-delegate"
cleanup() {
  docker rm -f "$delegate" >/dev/null 2>&1 || true
  docker compose -f "$work/compose.old.yml" down --remove-orphans >/dev/null 2>&1 || true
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
./bluegreen delegate up
curl --fail --silent --retry 10 --retry-connrefused http://127.0.0.1:38080 | grep -Fx frontend-old
curl --fail --silent --retry 10 --retry-connrefused http://127.0.0.1:38081 | grep -Fx backend-old
./bluegreen apply --old compose.old.yml --new compose.new.yml --yes --plain
curl --fail --silent http://127.0.0.1:38080 | grep -Fx frontend-new
curl --fail --silent http://127.0.0.1:38081 | grep -Fx backend-new
[[ "$(docker ps --filter "label=io.bluegreen.project=$project" --format '{{.Names}}')" == "$delegate" ]]
[[ -z "$(docker ps -a --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=frontend-green" --format '{{.ID}}')" ]]
[[ -z "$(docker ps -a --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=backend-green" --format '{{.ID}}')" ]]
echo "PASS: one automatically discovered delegate, two services, no explicit healthchecks"
