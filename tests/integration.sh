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
    command: ["/bin/sh", "-c", "echo frontend-$version > /usr/share/nginx/html/index.html; dd if=/dev/zero of=/usr/share/nginx/html/slow.bin bs=1024 count=512 2>/dev/null; exec nginx -g 'daemon off;'"]
    stop_signal: SIGQUIT
    stop_grace_period: 30s
    healthcheck:
      test: ["CMD", "wget", "-q", "-O", "/dev/null", "http://127.0.0.1/"]
      interval: 1s
      timeout: 2s
      retries: 20
  backend:
    image: nginx:alpine
    command: ["/bin/sh", "-c", "echo backend-$version > /usr/share/nginx/html/index.html; dd if=/dev/zero of=/usr/share/nginx/html/slow.bin bs=1024 count=512 2>/dev/null; exec nginx -g 'daemon off;'"]
    stop_signal: SIGQUIT
    stop_grace_period: 30s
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
  local service="$1" port="$2" response rc started
  while [[ ! -f "$work/stop" ]]; do
    started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    rc=0
    response="$(curl -sS --max-time 3 -w '\nHTTP=%{http_code} duration=%{time_total}' "http://127.0.0.1:$port/" 2>&1)" || rc=$?
    if [[ "$rc" == 0 && ( "$response" == "$service-1"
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
# Throttle the client; this does not guarantee an open upstream connection.
# Verify the response has actually started before deployment.
rm -f "$work/slow.bin"
curl -fsS --limit-rate 16k --max-time 90 http://127.0.0.1:18082/slow.bin -o "$work/slow.bin" &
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
echo "PASS: throttled HTTP response completed"
 }
start_probes
sleep 2
start_download
deployment_started=$SECONDS
deployment_result=0
"$work/bluegreen" apply --old "$work/old.yml" --new "$work/new.yml" --route "frontend=$proxy_a,${project}_default,18081,80" --route "backend=$proxy_b,${project}_default,18082,80" --timeout "${DEPLOY_TIMEOUT:-2m}" --verbose --yes || deployment_result=$?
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
[[ "$deployment_result" == 0 && "$download_result" == 0 && "$control_download_result" == 0 ]]
for service in frontend backend; do
  grep -qx "$service-1" "$work/deployment-$service.ok"
  grep -qx "$service-2" "$work/deployment-$service.ok"
  [[ ! -s "$work/deployment-$service.fail" && ! -s "$work/$service.fail" ]]
done
[[ "$(curl -fsS http://127.0.0.1:18081/)" == frontend-2 ]]
[[ "$(curl -fsS http://127.0.0.1:18082/)" == backend-2 ]]
[[ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=frontend-green")" ]]
[[ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=backend-green")" ]]
echo "PASS: both services updated without observed HTTP failures"

# Start from the successfully deployed version and reject an unhealthy green.
cp "$work/new.yml" "$work/bad.yml"
# Both services change; backend is attempted first.
sed 's/"wget", "-q", "-O", "\/dev\/null", "http:\/\/127.0.0.1\/"/"false"/g; s/retries: 20/retries: 2/g' "$work/new.yml" > "$work/bad.yml"
rm -f "$work/stop"
probe frontend 18081 & pid_a=$!
probe backend 18082 & pid_b=$!
if "$work/bluegreen" apply --old "$work/new.yml" --new "$work/bad.yml" --route "frontend=$proxy_a,${project}_default,18081,80" --route "backend=$proxy_b,${project}_default,18082,80" --timeout 30s --plain --yes > "$work/rejected.log" 2>&1; then
  echo "FAIL: unhealthy deployment unexpectedly succeeded" >&2
  exit 1
fi
cat "$work/rejected.log"
grep -q 'action 1 (expand backend-green)' "$work/rejected.log"
touch "$work/stop"
wait "$pid_a"; pid_a=""
wait "$pid_b"; pid_b=""
[[ ! -s "$work/frontend.fail" && ! -s "$work/backend.fail" ]]
[[ "$(curl -fsS http://127.0.0.1:18081/)" == frontend-2 ]]
[[ "$(curl -fsS http://127.0.0.1:18082/)" == backend-2 ]]
echo "PASS: unhealthy green rejected; originals remain reachable"
\n'HTTP=200* || "$response" == "$service-2"
      printf '%s\n' "$response" >> "$work/$service.ok"
    else
      printf 'failure\n' >> "$work/$service.fail"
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
probe frontend 18081 & pid_a=$!
probe backend 18082 & pid_b=$!
if [[ "${STRESS:-0}" == 1 ]]; then
  for worker in $(seq 1 8); do
    probe frontend 18081 & extra_pids="$extra_pids $!"
    probe backend 18082 & extra_pids="$extra_pids $!"
  done
fi
sleep 2
# Throttle the client; this does not guarantee an open upstream connection.
# Verify the response has actually started before deployment.
curl -fsS --limit-rate 16k --max-time 90 http://127.0.0.1:18082/slow.bin -o "$work/slow.bin" &
long_pid=$!
for i in $(seq 1 50); do
  [[ -s "$work/slow.bin" ]] && break
  sleep 0.1
done
[[ -s "$work/slow.bin" ]]
kill -0 "$long_pid"
"$work/bluegreen" apply --old "$work/old.yml" --new "$work/new.yml" --route "frontend=$proxy_a,${project}_default,18081,80" --route "backend=$proxy_b,${project}_default,18082,80" --timeout "${DEPLOY_TIMEOUT:-2m}" --verbose --yes
wait "$long_pid"; long_pid=""
[[ "$(wc -c < "$work/slow.bin" | tr -d ' ')" == 524288 ]]
echo "PASS: throttled HTTP response completed"
sleep 2
touch "$work/stop"
wait "$pid_a"; pid_a=""
wait "$pid_b"; pid_b=""
for pid in $extra_pids; do wait "$pid"; done
extra_pids=""
for service in frontend backend; do
  echo "$service: $(wc -l < "$work/$service.ok") successful requests"
  grep -qx "$service-1" "$work/$service.ok"
  grep -qx "$service-2" "$work/$service.ok"
  if [[ -s "$work/$service.fail" ]]; then
    echo "$service: $(wc -l < "$work/$service.fail") failed requests" >&2
    exit 1
  fi
done
[[ "$(curl -fsS http://127.0.0.1:18081/)" == frontend-2 ]]
[[ "$(curl -fsS http://127.0.0.1:18082/)" == backend-2 ]]
[[ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=frontend-green")" ]]
[[ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=backend-green")" ]]
echo "PASS: both services updated without observed HTTP failures"

# Start from the successfully deployed version and reject an unhealthy green.
cp "$work/new.yml" "$work/bad.yml"
# Both services change; backend is attempted first.
sed 's/"wget", "-q", "-O", "\/dev\/null", "http:\/\/127.0.0.1\/"/"false"/g; s/retries: 20/retries: 2/g' "$work/new.yml" > "$work/bad.yml"
rm -f "$work/stop"
probe frontend 18081 & pid_a=$!
probe backend 18082 & pid_b=$!
if "$work/bluegreen" apply --old "$work/new.yml" --new "$work/bad.yml" --route "frontend=$proxy_a,${project}_default,18081,80" --route "backend=$proxy_b,${project}_default,18082,80" --timeout 30s --plain --yes > "$work/rejected.log" 2>&1; then
  echo "FAIL: unhealthy deployment unexpectedly succeeded" >&2
  exit 1
fi
cat "$work/rejected.log"
grep -q 'action 1 (expand backend-green)' "$work/rejected.log"
touch "$work/stop"
wait "$pid_a"; pid_a=""
wait "$pid_b"; pid_b=""
[[ ! -s "$work/frontend.fail" && ! -s "$work/backend.fail" ]]
[[ "$(curl -fsS http://127.0.0.1:18081/)" == frontend-2 ]]
[[ "$(curl -fsS http://127.0.0.1:18082/)" == backend-2 ]]
echo "PASS: unhealthy green rejected; originals remain reachable"
\n'HTTP=200* ) ]]; then
      response="${response%%
      printf '%s\n' "$response" >> "$work/$service.ok"
    else
      printf 'failure\n' >> "$work/$service.fail"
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
probe frontend 18081 & pid_a=$!
probe backend 18082 & pid_b=$!
if [[ "${STRESS:-0}" == 1 ]]; then
  for worker in $(seq 1 8); do
    probe frontend 18081 & extra_pids="$extra_pids $!"
    probe backend 18082 & extra_pids="$extra_pids $!"
  done
fi
sleep 2
# Throttle the client; this does not guarantee an open upstream connection.
# Verify the response has actually started before deployment.
curl -fsS --limit-rate 16k --max-time 90 http://127.0.0.1:18082/slow.bin -o "$work/slow.bin" &
long_pid=$!
for i in $(seq 1 50); do
  [[ -s "$work/slow.bin" ]] && break
  sleep 0.1
done
[[ -s "$work/slow.bin" ]]
kill -0 "$long_pid"
"$work/bluegreen" apply --old "$work/old.yml" --new "$work/new.yml" --route "frontend=$proxy_a,${project}_default,18081,80" --route "backend=$proxy_b,${project}_default,18082,80" --timeout "${DEPLOY_TIMEOUT:-2m}" --verbose --yes
wait "$long_pid"; long_pid=""
[[ "$(wc -c < "$work/slow.bin" | tr -d ' ')" == 524288 ]]
echo "PASS: throttled HTTP response completed"
sleep 2
touch "$work/stop"
wait "$pid_a"; pid_a=""
wait "$pid_b"; pid_b=""
for pid in $extra_pids; do wait "$pid"; done
extra_pids=""
for service in frontend backend; do
  echo "$service: $(wc -l < "$work/$service.ok") successful requests"
  grep -qx "$service-1" "$work/$service.ok"
  grep -qx "$service-2" "$work/$service.ok"
  if [[ -s "$work/$service.fail" ]]; then
    echo "$service: $(wc -l < "$work/$service.fail") failed requests" >&2
    exit 1
  fi
done
[[ "$(curl -fsS http://127.0.0.1:18081/)" == frontend-2 ]]
[[ "$(curl -fsS http://127.0.0.1:18082/)" == backend-2 ]]
[[ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=frontend-green")" ]]
[[ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=backend-green")" ]]
echo "PASS: both services updated without observed HTTP failures"

# Start from the successfully deployed version and reject an unhealthy green.
cp "$work/new.yml" "$work/bad.yml"
# Both services change; backend is attempted first.
sed 's/"wget", "-q", "-O", "\/dev\/null", "http:\/\/127.0.0.1\/"/"false"/g; s/retries: 20/retries: 2/g' "$work/new.yml" > "$work/bad.yml"
rm -f "$work/stop"
probe frontend 18081 & pid_a=$!
probe backend 18082 & pid_b=$!
if "$work/bluegreen" apply --old "$work/new.yml" --new "$work/bad.yml" --route "frontend=$proxy_a,${project}_default,18081,80" --route "backend=$proxy_b,${project}_default,18082,80" --timeout 30s --plain --yes > "$work/rejected.log" 2>&1; then
  echo "FAIL: unhealthy deployment unexpectedly succeeded" >&2
  exit 1
fi
cat "$work/rejected.log"
grep -q 'action 1 (expand backend-green)' "$work/rejected.log"
touch "$work/stop"
wait "$pid_a"; pid_a=""
wait "$pid_b"; pid_b=""
[[ ! -s "$work/frontend.fail" && ! -s "$work/backend.fail" ]]
[[ "$(curl -fsS http://127.0.0.1:18081/)" == frontend-2 ]]
[[ "$(curl -fsS http://127.0.0.1:18082/)" == backend-2 ]]
echo "PASS: unhealthy green rejected; originals remain reachable"
\n'*}"
      printf '%s\n' "$response" >> "$work/$service.ok"
    else
      printf 'failure\n' >> "$work/$service.fail"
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
probe frontend 18081 & pid_a=$!
probe backend 18082 & pid_b=$!
if [[ "${STRESS:-0}" == 1 ]]; then
  for worker in $(seq 1 8); do
    probe frontend 18081 & extra_pids="$extra_pids $!"
    probe backend 18082 & extra_pids="$extra_pids $!"
  done
fi
sleep 2
# Throttle the client; this does not guarantee an open upstream connection.
# Verify the response has actually started before deployment.
curl -fsS --limit-rate 16k --max-time 90 http://127.0.0.1:18082/slow.bin -o "$work/slow.bin" &
long_pid=$!
for i in $(seq 1 50); do
  [[ -s "$work/slow.bin" ]] && break
  sleep 0.1
done
[[ -s "$work/slow.bin" ]]
kill -0 "$long_pid"
"$work/bluegreen" apply --old "$work/old.yml" --new "$work/new.yml" --route "frontend=$proxy_a,${project}_default,18081,80" --route "backend=$proxy_b,${project}_default,18082,80" --timeout "${DEPLOY_TIMEOUT:-2m}" --verbose --yes
wait "$long_pid"; long_pid=""
[[ "$(wc -c < "$work/slow.bin" | tr -d ' ')" == 524288 ]]
echo "PASS: throttled HTTP response completed"
sleep 2
touch "$work/stop"
wait "$pid_a"; pid_a=""
wait "$pid_b"; pid_b=""
for pid in $extra_pids; do wait "$pid"; done
extra_pids=""
for service in frontend backend; do
  echo "$service: $(wc -l < "$work/$service.ok") successful requests"
  grep -qx "$service-1" "$work/$service.ok"
  grep -qx "$service-2" "$work/$service.ok"
  if [[ -s "$work/$service.fail" ]]; then
    echo "$service: $(wc -l < "$work/$service.fail") failed requests" >&2
    exit 1
  fi
done
[[ "$(curl -fsS http://127.0.0.1:18081/)" == frontend-2 ]]
[[ "$(curl -fsS http://127.0.0.1:18082/)" == backend-2 ]]
[[ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=frontend-green")" ]]
[[ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=backend-green")" ]]
echo "PASS: both services updated without observed HTTP failures"

# Start from the successfully deployed version and reject an unhealthy green.
cp "$work/new.yml" "$work/bad.yml"
# Both services change; backend is attempted first.
sed 's/"wget", "-q", "-O", "\/dev\/null", "http:\/\/127.0.0.1\/"/"false"/g; s/retries: 20/retries: 2/g' "$work/new.yml" > "$work/bad.yml"
rm -f "$work/stop"
probe frontend 18081 & pid_a=$!
probe backend 18082 & pid_b=$!
if "$work/bluegreen" apply --old "$work/new.yml" --new "$work/bad.yml" --route "frontend=$proxy_a,${project}_default,18081,80" --route "backend=$proxy_b,${project}_default,18082,80" --timeout 30s --plain --yes > "$work/rejected.log" 2>&1; then
  echo "FAIL: unhealthy deployment unexpectedly succeeded" >&2
  exit 1
fi
cat "$work/rejected.log"
grep -q 'action 1 (expand backend-green)' "$work/rejected.log"
touch "$work/stop"
wait "$pid_a"; pid_a=""
wait "$pid_b"; pid_b=""
[[ ! -s "$work/frontend.fail" && ! -s "$work/backend.fail" ]]
[[ "$(curl -fsS http://127.0.0.1:18081/)" == frontend-2 ]]
[[ "$(curl -fsS http://127.0.0.1:18082/)" == backend-2 ]]
echo "PASS: unhealthy green rejected; originals remain reachable"
