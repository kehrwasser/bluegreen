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
  "$work/bluegreen" apply --current "$work/old.yml" --target "$work/$target.yml" --route "api=$proxy,${project}_default,18084,80" --timeout 2m --plain "$@"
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

# Inject a single native command failure at an exact orchestration boundary.
# Execute the real Compose consolidation first, then report failure, simulating
# loss of acknowledgement after Docker has already changed the original.
real_docker="$(command -v docker)"
export REAL_DOCKER="$real_docker"
export RECOVERY_FAULT="$work/fault"
mkdir "$work/bin"
cat > "$work/bin/docker" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
if [[ -f "$RECOVERY_FAULT" && "$1" == compose ]]; then
  case " $* " in
    *" up --detach --no-deps --wait api ")
      rm "$RECOVERY_FAULT"
      "$REAL_DOCKER" "$@"
      echo "Injected failure after native consolidation" >&2
      exit 97
      ;;
  esac
fi
exec "$REAL_DOCKER" "$@"
SH
chmod +x "$work/bin/docker"
export PATH="$work/bin:$PATH"

apply new --rollback
expect_version old
touch "$RECOVERY_FAULT"
if apply new > "$work/consolidation.log" 2>&1; then
  echo "FAIL: consolidation fault not observed" >&2
  exit 1
fi
cat "$work/consolidation.log"
grep -q 'action 3 (consolidate api)' "$work/consolidation.log"
grep -q 'Injected failure after native consolidation' "$work/consolidation.log"
[[ ! -f "$RECOVERY_FAULT" ]]
expect_version new
apply new --rollback
expect_version old
no_green
echo "PASS: interrupted consolidation rolled back"

apply new
expect_version new
touch "$RECOVERY_FAULT"
if apply new --rollback > "$work/rollback.log" 2>&1; then
  echo "FAIL: rollback fault not observed" >&2
  exit 1
fi
cat "$work/rollback.log"
grep -q 'action 3 (consolidate api)' "$work/rollback.log"
grep -q 'Injected failure after native consolidation' "$work/rollback.log"
[[ ! -f "$RECOVERY_FAULT" ]]
expect_version old
apply new --resume > "$work/resume.log" 2>&1
cat "$work/resume.log"
if grep -q 'START.*expand api-green' "$work/resume.log"; then
  echo "FAIL: resumed rollback repeated expansion" >&2
  exit 1
fi
expect_version old
no_green
echo "PASS: interrupted rollback resumed"


"$work/bluegreen" delegate list --project "$project" | grep 'api:80'
"$work/bluegreen" delegate down --project "$project" --service api --confirm-proxy-redirected
[[ -n "$(docker compose -f "$work/old.yml" ps -q api)" ]]
[[ -z "$(docker ps -a --filter "label=io.bluegreen.project=$project" --format '{{.ID}}')" ]]
echo "PASS: manually configured delegate discovered and removed by project/service"
