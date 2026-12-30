#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
project="bluegreen-initial-$$"
export BLUEGREEN_STATE_DIR="$work/state"
cleanup() {
  docker rm -f "bluegreen-$project-delegate" >/dev/null 2>&1 || true
  docker compose -p "$project" -f "$work/compose.next.yml" down >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
cd "$root"
go build -o "$work/bluegreen" ./cmd/bluegreen
cat > "$work/compose.next.yml" <<YAML
name: $project
services:
  web:
    image: nginx:alpine
    ports: ['8900:80']
    healthcheck:
      test: ['CMD', 'wget', '-qO-', 'http://localhost/']
      interval: 1s
      timeout: 2s
      retries: 20
  database:
    image: redis:alpine
    healthcheck:
      test: ['CMD', 'redis-cli', 'ping']
      interval: 1s
      timeout: 2s
      retries: 20
YAML
cd "$work"
if ./bluegreen plan --current compose.yml --target compose.next.yml; then exit 1; fi
if ./bluegreen apply --current compose.yml --target compose.next.yml --output compose.result.yml; then exit 1; fi
test ! -e compose.result.yml
test -z "$(docker ps -aq --filter "label=com.docker.compose.project=$project")"
cp compose.next.yml compose.yml
if ./bluegreen apply --current compose.yml --target compose.next.yml; then exit 1; fi
docker compose -f compose.yml up -d --wait
sed 's/nginx:alpine/nginx:stable-alpine/' compose.yml > compose.next.yml
if ./bluegreen apply --current compose.yml --target compose.next.yml --output compose.result.yml; then exit 1; fi
test ! -e compose.result.yml
test -z "$(docker ps -aq --filter "label=io.bluegreen.project=$project")"
before=$(docker compose -f compose.yml ps -q)
./bluegreen init -f compose.yml
./bluegreen init -f compose.yml
test "$before" = "$(docker compose -f compose.yml ps -q)"
# The delegate is independent and Docker Compose owns service readiness.
for attempt in $(seq 1 30); do
  if curl -fsS http://127.0.0.1:18900/ >/dev/null; then break; fi
  sleep 1
done
curl -fsS http://127.0.0.1:18900/ >/dev/null
# A missing current file with an existing project must never initiate another deployment.
if ./bluegreen apply --current missing.yml --target compose.next.yml; then exit 1; fi
# A selected no-op still exports the effective current state, not skipped changes.
sed 's/redis:alpine/redis:7-alpine/' compose.yml > compose.next.yml
./bluegreen apply --current compose.yml --target compose.next.yml --service web --output compose.result.yml
grep 'redis:alpine' compose.result.yml
! grep -q 'redis:7-alpine' compose.result.yml

# Seeding must refuse to adopt an existing project without its current file.
mv compose.yml saved.yml
if ./bluegreen init --seed compose.next.yml; then exit 1; fi
test ! -e compose.yml
mv saved.yml compose.yml
docker rm -f "bluegreen-$project-delegate"
docker compose -f compose.yml down
rm compose.yml
./bluegreen init --seed compose.next.yml
cmp compose.yml compose.next.yml
before=$(docker compose -f compose.yml ps -q)
./bluegreen init --seed nonexistent.yml
test "$before" = "$(docker compose -f compose.yml ps -q)"
