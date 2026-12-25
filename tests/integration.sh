#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
project="bgtest$(date +%s)$$"
proxy_a="$project-a"
proxy_b="$project-b"
pid_a=""
pid_b=""
cleanup() {
  touch "$work/stop"
  if [[ -n "$pid_a" ]]; then wait "$pid_a" || true; fi
  if [[ -n "$pid_b" ]]; then wait "$pid_b" || true; fi
  docker rm -f "$proxy_a" "$proxy_b" >/dev/null 2>&1 || true
  docker compose -p "$project" -f "$work/old.yml" down --remove-orphans >/dev/null 2>&1 || true
  rm -rf "$work"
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
    command: ["/bin/sh", "-c", "echo frontend-$version > /usr/share/nginx/html/index.html; exec nginx -g 'daemon off;'"]
    stop_signal: SIGQUIT
    stop_grace_period: 30s
    healthcheck:
      test: ["CMD", "wget", "-q", "-O", "/dev/null", "http://127.0.0.1/"]
      interval: 1s
      timeout: 2s
      retries: 20
  backend:
    image: nginx:alpine
    command: ["/bin/sh", "-c", "echo backend-$version > /usr/share/nginx/html/index.html; exec nginx -g 'daemon off;'"]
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
  local service="$1" port="$2" response
  while [[ ! -f "$work/stop" ]]; do
    if response="$(curl -fsS --max-time 3 "http://127.0.0.1:$port/" 2>/dev/null)" && [[ "$response" == "$service-1" || "$response" == "$service-2" ]]; then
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
sleep 2
"$work/bluegreen" apply --old "$work/old.yml" --new "$work/new.yml" --route "frontend=$proxy_a,${project}_default,18081,80" --route "backend=$proxy_b,${project}_default,18082,80" --yes
sleep 2
touch "$work/stop"
wait "$pid_a"; pid_a=""
wait "$pid_b"; pid_b=""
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
