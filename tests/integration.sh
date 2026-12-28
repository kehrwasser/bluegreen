#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
project="bgtest$(date +%s)$$"
proxy_a="$project-a"
proxy_b="$project-b"
pid_a=""
pid_b=""
extra_pids=""
long_pid=""
cleanup() {
  local result=$?
  touch "$work/stop"
  for pid in $extra_pids; do wait "$pid" || true; done
  if [[ -n "$long_pid" ]]; then kill "$long_pid" 2>/dev/null || true; wait "$long_pid" || true; fi
  if [[ -n "$pid_a" ]]; then wait "$pid_a" || true; fi
  if [[ -n "$pid_b" ]]; then wait "$pid_b" || true; fi
  if [[ "$result" != 0 ]]; then
    echo "=== Failure diagnostics (before cleanup) ===" >&2
    for service in frontend backend; do
      for outcome in ok fail; do
        count=0
        if [[ -f "$work/$service.$outcome" ]]; then count="$(wc -l < "$work/$service.$outcome")"; fi
        echo "$service $outcome: $count" >&2
      done
    done
    docker compose version >&2 || true
    docker version >&2 || true
    docker ps -a --filter "label=com.docker.compose.project=$project" >&2 || true
    docker stats --no-stream >&2 || true
    for port in 18081 18082; do
      echo "Final HTTP probe on $port:" >&2
      curl -fsS --max-time 5 "http://127.0.0.1:$port/" >&2 || true
    done
  fi
  docker rm -f "$proxy_a" "$proxy_b" >/dev/null 2>&1 || true
  docker compose -p "$project" -f "$work/old.yml" down --remove-orphans >/dev/null 2>&1 || true
  rm -rf "$work"
  return "$result"
}
trap cleanup EXIT
docker info >/dev/null
cd "$root"
go build -o "$work/bluegreen" ./cmd/bluegreen
for version in 1 2; do
  file="$work/old.yml"
  [[ "$version" == 1 ]] || file="$work/new.yml"
  cat > "$file" <<EOF
name: $project
services:
  frontend:
    image: nginx:alpine
    command: ["/bin/sh", "-c", "echo frontend-$version > /usr/share/nginx/html/index.html; dd if=/dev/zero of=/usr/share/nginx/html/slow.bin bs=1024 count=512 2>/dev/null; printf 'server { listen 80; root /usr/share/nginx/html; location = /slow.bin { limit_rate 16k; } }' > /etc/nginx/conf.d/default.conf; exec nginx -g 'daemon off;'"]
    stop_signal: SIGQUIT
    stop_grace_period: 60s
    healthcheck:
      test: ["CMD", "wget", "-q", "-O", "/dev/null", "http://127.0.0.1/"]
      interval: 1s
      timeout: 2s
      retries: 20
  backend:
    image: nginx:alpine
    command: ["/bin/sh", "-c", "echo backend-$version > /usr/share/nginx/html/index.html; dd if=/dev/zero of=/usr/share/nginx/html/slow.bin bs=1024 count=512 2>/dev/null; printf 'server { listen 80; root /usr/share/nginx/html; location = /slow.bin { limit_rate 16k; } }' > /etc/nginx/conf.d/default.conf; exec nginx -g 'daemon off;'"]
    stop_signal: SIGQUIT
    stop_grace_period: 60s
    healthcheck:
      test: ["CMD", "wget", "-q", "-O", "/dev/null", "http://127.0.0.1/"]
      interval: 1s
      timeout: 2s
      retries: 20
EOF
done
docker compose -f "$work/old.yml" up -d --wait
"$work/bluegreen" delegate up --name "$proxy_a" --network "$project"_default --host-port 18081 --service frontend --port 80
"$work/bluegreen" delegate up --name "$proxy_b" --network "$project"_default --host-port 18082 --service backend --port 80
probe() {
  local service="$1" port="$2" response rc started body
  while [[ ! -f "$work/stop" ]]; do
    started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    rc=0
    response="$(curl -sS --max-time 3 -w '\nHTTP=%{http_code} duration=%{time_total}' "http://127.0.0.1:$port/" 2>&1)" || rc=$?
    body="$(printf '%s\n' "$response" | head -n 1)"
    if [[ "$rc" == 0 ]] && [[ "$body" == "$service-1" || "$body" == "$service-2" ]] && [[ "$response" == *"HTTP=200 duration="* ]]; then
      response="$body"
      printf '%s\n' "$response" >> "$work/$service.ok"
    else
      printf '%s curl=%s %s\n' "$started" "$rc" "$(printf '%s' "$response" | tr '\n' ' ')" >> "$work/$service.fail"
    fi
    sleep 0.05
  done
}
for pair in frontend:18081 backend:18082; do
  service="$(echo "$pair" | cut -d: -f1)"
  port="$(echo "$pair" | cut -d: -f2)"
  ready=0
  for i in $(seq 1 30); do
    if [[ "$(curl -fsS --max-time 2 "http://127.0.0.1:$port/" 2>/dev/null || true)" == "$service-1" ]]; then ready=1; break; fi
    sleep 1
  done
  [[ "$ready" == 1 ]]
done
start_probes() {
  rm -f "$work/stop"
probe frontend 18081 & pid_a=$!
probe backend 18082 & pid_b=$!
if [[ "${STRESS:-0}" == 1 ]]; then
  for worker in $(seq 1 8); do
    probe frontend 18081 & extra_pids="$extra_pids $!"
    probe backend 18082 & extra_pids="$extra_pids $!"
  done
fi
 }
stop_probes() {
touch "$work/stop"
wait "$pid_a"; pid_a=""
wait "$pid_b"; pid_b=""
for pid in $extra_pids; do wait "$pid"; done
extra_pids=""
 }
report_probes() {
  local service outcome count
  for service in frontend backend; do
    for outcome in ok fail; do
      count=0
      if [[ -f "$work/$service.$outcome" ]]; then count="$(wc -l < "$work/$service.$outcome")"; fi
      echo "$service $outcome: $count"
    done
    if [[ -s "$work/$service.fail" ]]; then cat "$work/$service.fail"; fi
  done
}
start_download() {
# Nginx throttles the response on the server, not the client.
# Verify the response has actually started before deployment.
rm -f "$work/slow.bin"
curl -fsS --max-time 90 http://127.0.0.1:18082/slow.bin -o "$work/slow.bin" &
long_pid=$!
for i in $(seq 1 50); do
  [[ -s "$work/slow.bin" ]] && break
  sleep 0.1
done
[[ -s "$work/slow.bin" ]]
kill -0 "$long_pid"
 }
finish_download() {
local result=0
wait "$long_pid" || result=$?
long_pid=""
[[ "$result" == 0 ]] || return "$result"
[[ "$(wc -c < "$work/slow.bin" | tr -d ' ')" == 524288 ]] || return 1
echo "PASS: server-throttled HTTP response completed"
 }
manual_switch() {
  local proxy="$1" instance="$2"
  printf '{"admin":{"listen":"127.0.0.1:2019"},"apps":{"http":{"servers":{"delegate":{"listen":[":8080"],"routes":[{"handle":[{"handler":"reverse_proxy","upstreams":[{"dial":"%s:80"}],"stream_close_delay":"5m"}]}]}}}}}' "$instance" |
    docker exec --interactive "$proxy" caddy reload --config /dev/stdin --address 127.0.0.1:2019
}
manual_deploy() {
  local service proxy phase current="$work/old.yml"
  for service in backend frontend; do
    proxy="$proxy_b"
    [[ "$service" == backend ]] || proxy="$proxy_a"
    # Fixtures have no explicit ports, aliases, or container names.
    # Extract the target service block and rename only its service key.
    awk -v service="$service" '
      $0 == "  " service ":" { active=1; print "  " service "-green:"; next }
      /^  [^ ]/ { active=0 }
      active { print }
    ' "$work/new.yml" > "$work/green-block"
    cat "$current" "$work/green-block" > "$work/manual-expand.yml"
    # Replace the original service definition with the target definition.
    awk -v service="$service" '
      FNR==NR {
        if ($0 == "  " service ":") active=1
        else if (/^  [^ ]/) active=0
        if (active) block=block $0 "\n"
        next
      }
      $0 == "  " service ":" { printf "%s", block; skip=1; next }
      /^  [^ ]/ { skip=0 }
      !skip { print }
    ' "$work/new.yml" "$current" > "$work/manual-next.yml"
    cat "$work/manual-next.yml" "$work/green-block" > "$work/manual-consolidate.yml"
    echo "$(date -u +%FT%TZ) MANUAL expand $service-green"
    docker compose -p "$project" -f "$work/manual-expand.yml" up --detach --no-deps --wait --force-recreate "$service-green" || return
    echo "$(date -u +%FT%TZ) MANUAL switch $service-green"
    manual_switch "$proxy" "$service-green" || return
    echo "$(date -u +%FT%TZ) MANUAL consolidate $service"
    docker compose -p "$project" -f "$work/manual-consolidate.yml" up --detach --no-deps --wait --force-recreate "$service" || return
    echo "$(date -u +%FT%TZ) MANUAL switch $service"
    manual_switch "$proxy" "$service" || return
    echo "$(date -u +%FT%TZ) MANUAL remove $service-green"
    docker compose -p "$project" -f "$work/manual-consolidate.yml" stop "$service-green" || return
    docker compose -p "$project" -f "$work/manual-consolidate.yml" rm --force "$service-green" || return
    cp "$work/manual-next.yml" "$work/manual-current.yml"
    current="$work/manual-current.yml"
  done
}
start_probes
sleep 2
start_download
deployment_started=$SECONDS
deployment_result=0
"$work/bluegreen" apply --current "$work/old.yml" --target "$work/new.yml" --route "frontend=$proxy_a,${project}_default,18081,80" --route "backend=$proxy_b,${project}_default,18082,80" --timeout "${DEPLOY_TIMEOUT:-2m}" --verbose 2>&1 | tee "$work/deployment.log" || deployment_result=$?
deployment_seconds=$((SECONDS - deployment_started))
download_result=0
finish_download || download_result=$?
sleep 2
stop_probes
echo "=== Deployment under load ($deployment_seconds seconds; exit $deployment_result) ==="
report_probes
for service in frontend backend; do
  for outcome in ok fail; do
    if [[ -f "$work/$service.$outcome" ]]; then mv "$work/$service.$outcome" "$work/deployment-$service.$outcome"; fi
  done
done
echo "=== Control: identical load, no deployment ($deployment_seconds seconds) ==="
start_probes
sleep 2
start_download
sleep "$deployment_seconds"
control_download_result=0
finish_download || control_download_result=$?
sleep 2
stop_probes
report_probes
echo "=== Comparison ==="
for service in frontend backend; do
  for phase in deployment control; do
    prefix=""
    if [[ "$phase" == deployment ]]; then prefix="deployment-"; fi
    ok=0; fail=0
    if [[ -f "$work/$prefix$service.ok" ]]; then ok="$(wc -l < "$work/$prefix$service.ok")"; fi
    if [[ -f "$work/$prefix$service.fail" ]]; then fail="$(wc -l < "$work/$prefix$service.fail")"; fi
    echo "$phase $service: $ok successful, $fail failed"
  done
done
# Preserve control results and reset to the same initial topology without load.
for service in frontend backend; do
  for outcome in ok fail; do
    if [[ -f "$work/$service.$outcome" ]]; then mv "$work/$service.$outcome" "$work/control-$service.$outcome"; fi
  done
done
[[ "$deployment_result" == 0 && "$download_result" == 0 && "$control_download_result" == 0 ]]
docker compose -p "$project" -f "$work/old.yml" up --detach --wait --force-recreate
for pair in frontend:18081 backend:18082; do
  service="${pair%:*}"; port="${pair#*:}"
  [[ "$(curl -fsS --max-time 5 "http://127.0.0.1:$port/")" == "$service-1" ]]
done
echo "=== Manual deployment: same load, no Bluegreen execution ==="
start_probes
sleep 2
start_download
manual_started=$SECONDS
manual_result=0
manual_deploy > "$work/manual.log" 2>&1 || manual_result=$?
cat "$work/manual.log"
manual_seconds=$((SECONDS - manual_started))
manual_download_result=0
finish_download || manual_download_result=$?
sleep 2
stop_probes
echo "=== Manual deployment ($manual_seconds seconds; exit $manual_result) ==="
report_probes
echo "=== Three-way comparison ==="
for service in frontend backend; do
  for phase in deployment control manual; do
    prefix="$phase-"
    [[ "$phase" != manual ]] || prefix=""
    ok=0; fail=0
    if [[ -f "$work/$prefix$service.ok" ]]; then ok="$(wc -l < "$work/$prefix$service.ok")"; fi
    if [[ -f "$work/$prefix$service.fail" ]]; then fail="$(wc -l < "$work/$prefix$service.fail")"; fi
    echo "$phase $service: $ok successful, $fail failed"
  done
done
[[ "$manual_result" == 0 && "$manual_download_result" == 0 ]]
for service in frontend backend; do
  grep -qx "$service-1" "$work/$service.ok"
  grep -qx "$service-2" "$work/$service.ok"
done

for service in frontend backend; do
  grep -qx "$service-1" "$work/deployment-$service.ok"
  grep -qx "$service-2" "$work/deployment-$service.ok"
  if [[ -s "$work/deployment-$service.fail" || -s "$work/control-$service.fail" || -s "$work/$service.fail" ]]; then
    echo "FAIL: HTTP errors observed for $service" >&2
    exit 1
  fi
done
[[ "$(curl -fsS http://127.0.0.1:18081/)" == frontend-2 ]]
[[ "$(curl -fsS http://127.0.0.1:18082/)" == backend-2 ]]
[[ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=frontend-green")" ]]
[[ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=backend-green")" ]]
echo "PASS: both services updated without observed HTTP failures"

# Isolate the native graceful shutdown prerequisite from deployment timing.
# A Docker kill event must occur strictly between first bytes and completion.
echo "=== Native graceful shutdown with active upstream response ==="
backend_id="$(docker compose -p "$project" -f "$work/new.yml" ps -q backend)"
event_start="$(date +%s)"
start_download
first_bytes="$(date +%s)"
docker compose -p "$project" -f "$work/new.yml" stop backend &
stop_pid=$!
finish_download
response_end="$(date +%s)"
wait "$stop_pid"
event_end="$(($(date +%s) + 1))"
signal_time="$(docker events --since "$event_start" --until "$event_end" --filter "container=$backend_id" --filter event=kill --format '{{.Time}} {{.Actor.Attributes.signal}}' | awk '$2 == "3" || $2 == "SIGQUIT" {print $1; exit}')"
if [[ -z "$signal_time" ]] || (( signal_time <= first_bytes || signal_time >= response_end )); then
  echo "FAIL: no proven overlap of graceful stop and active response (first=$first_bytes signal=$signal_time end=$response_end)" >&2
  exit 1
fi
echo "PASS: complete server-throttled response across SIGQUIT (first=$first_bytes signal=$signal_time end=$response_end)"
docker compose -p "$project" -f "$work/new.yml" up -d --no-deps --wait backend

# Start from the successfully deployed version and reject an unhealthy green.
cp "$work/new.yml" "$work/bad.yml"
# Both services change; backend is attempted first.
sed 's/"wget", "-q", "-O", "\/dev\/null", "http:\/\/127.0.0.1\/"/"false"/g; s/retries: 20/retries: 2/g' "$work/new.yml" > "$work/bad.yml"
rm -f "$work/stop"
probe frontend 18081 & pid_a=$!
probe backend 18082 & pid_b=$!
if "$work/bluegreen" apply --current "$work/new.yml" --target "$work/bad.yml" --route "frontend=$proxy_a,${project}_default,18081,80" --route "backend=$proxy_b,${project}_default,18082,80" --timeout 30s --plain > "$work/rejected.log" 2>&1; then
  echo "FAIL: unhealthy deployment unexpectedly succeeded" >&2
  exit 1
fi
cat "$work/rejected.log"
grep -q 'action 1 (expand backend-green)' "$work/rejected.log"
touch "$work/stop"
wait "$pid_a"; pid_a=""
wait "$pid_b"; pid_b=""
if [[ -s "$work/frontend.fail" || -s "$work/backend.fail" ]]; then
  echo "FAIL: HTTP errors during unhealthy deployment" >&2
  exit 1
fi
[[ "$(curl -fsS http://127.0.0.1:18081/)" == frontend-2 ]]
[[ "$(curl -fsS http://127.0.0.1:18082/)" == backend-2 ]]
echo "PASS: unhealthy green rejected; originals remain reachable"

