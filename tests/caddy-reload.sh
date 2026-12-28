#!/usr/bin/env bash
set -euo pipefail

switches="${SWITCHES:-100}"
workers="${WORKERS:-9}"
port="${PORT:-18083}"
name="caddytest$(date +%s)$$"
work="$(mktemp -d)"
pids=()
owner="io.bluegreen.test=$name"
echo "Test resources: $name"
cleanup() {
  local result=$?
  touch "$work/stop"
  for pid in ${pids[@]+"${pids[@]}"}; do kill "$pid" 2>/dev/null || true; wait "$pid" || true; done
  if [[ "$result" != 0 ]]; then docker logs "$name-proxy" > "$work/caddy.log" 2>&1 || true; fi
  local containers networks
  containers="$(docker ps -aq --filter "label=$owner")" || true
  if [[ -n "$containers" ]]; then
    # Docker IDs are whitespace-delimited; only test-owned objects are selected.
    docker rm -fv $containers >/dev/null 2>&1 || true
  fi
  networks="$(docker network ls -q --filter "label=$owner")" || true
  if [[ -n "$networks" ]]; then
    docker network rm $networks >/dev/null 2>&1 || true
  fi
  echo "Logs retained: $work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
config() {
  printf '{"admin":{"listen":"127.0.0.1:2019"},"apps":{"http":{"servers":{"delegate":{"listen":[":8080"],"routes":[{"handle":[{"handler":"reverse_proxy","upstreams":[{"dial":"%s:80"}],"stream_close_delay":"5m"}]}]}}}}}' "$1"
}
docker network create --label "$owner" "$name" >/dev/null
for color in blue green; do
  docker run -d --label "$owner" --name "$name-$color" --network "$name" --network-alias "$color" nginx:alpine /bin/sh -c "echo $color > /usr/share/nginx/html/index.html; exec nginx -g 'daemon off;'" >/dev/null
done
docker run -d --label "$owner" --name "$name-proxy" --network "$name" -p "127.0.0.1:$port:8080" --entrypoint /bin/sh caddy:2.10.2-alpine -c 'printf "%s" "$1" > /config/bluegreen.json && exec caddy run --config /config/bluegreen.json' caddy "$(config blue)" >/dev/null
for color in blue green; do
  for attempt in $(seq 1 30); do
    if [[ "$(docker exec "$name-$color" wget -qO- http://127.0.0.1/ 2>/dev/null || true)" == "$color" ]]; then break; fi
    sleep 1
  done
  [[ "$(docker exec "$name-$color" wget -qO- http://127.0.0.1/)" == "$color" ]]
done
for attempt in $(seq 1 30); do
  if [[ "$(curl -fsS --max-time 3 "http://127.0.0.1:$port/" 2>/dev/null || true)" == blue ]]; then break; fi
  sleep 1
done
[[ "$(curl -fsS --max-time 3 "http://127.0.0.1:$port/")" == blue ]]
probe() {
  local id="$1" response rc started body
  while [[ ! -f "$work/stop" ]]; do
    started="$(date -u +%FT%TZ)"
    rc=0
    response="$(curl -sS --max-time 3 -w '\nHTTP=%{http_code} duration=%{time_total}' "http://127.0.0.1:$port/" 2>&1)" || rc=$?
    body="$(printf '%s\n' "$response" | head -n 1)"
    if [[ "$rc" == 0 && ( "$body" == blue || "$body" == green ) && "$response" == *"HTTP=200 duration="* ]]; then
      printf '%s\n' "$body" >> "$work/$id.ok"
    else
      printf '%s curl=%s %s\n' "$started" "$rc" "$(printf '%s' "$response" | tr '\n' ' ')" >> "$work/$id.fail"
    fi
    sleep 0.05
  done
}
start_probes() {
  rm -f "$work/stop"
  pids=()
  for id in $(seq 1 "$workers"); do probe "$id" & pids+=("$!"); done
}
stop_probes() {
  touch "$work/stop"
  for pid in ${pids[@]+"${pids[@]}"}; do wait "$pid"; done
  pids=()
}
report() {
  local phase="$1" ok=0 fail=0
  for id in $(seq 1 "$workers"); do
    if [[ -f "$work/$id.ok" ]]; then ok=$((ok + $(wc -l < "$work/$id.ok"))); mv "$work/$id.ok" "$work/$phase-$id.ok"; fi
    if [[ -f "$work/$id.fail" ]]; then fail=$((fail + $(wc -l < "$work/$id.fail"))); cat "$work/$id.fail"; mv "$work/$id.fail" "$work/$phase-$id.fail"; fi
  done
  echo "$phase: $ok successful, $fail failed"
  [[ "$ok" -gt 0 && "$fail" == 0 ]]
}
start_probes
sleep 2
started=$SECONDS
for i in $(seq 1 "$switches"); do
  color=green
  if (( i % 2 == 0 )); then color=blue; fi
  echo "$(date -u +%FT%TZ) START reload $i/$switches -> $color" | tee -a "$work/reloads.log"
  config "$color" | docker exec -i "$name-proxy" caddy reload --config /dev/stdin --address 127.0.0.1:2019 2>&1 | tee -a "$work/reloads.log"
  echo "$(date -u +%FT%TZ) END reload $i/$switches" | tee -a "$work/reloads.log"
  sleep 0.2
done
duration=$((SECONDS-started))
sleep 2
stop_probes
reload_result=0
report reload || reload_result=$?
echo "Control without reloads: $duration seconds"
start_probes
sleep 2
sleep "$duration"
sleep 2
stop_probes
control_result=0
report control || control_result=$?
docker inspect --format '{{.Name}} started={{.State.StartedAt}} restarts={{.RestartCount}}' "$name-blue" "$name-green" "$name-proxy"
docker logs "$name-proxy" > "$work/caddy.log" 2>&1
if [[ "$reload_result" != 0 || "$control_result" != 0 ]]; then
  echo "FAIL: HTTP errors or missing successful requests"
  exit 1
fi
echo "PASS: no observed HTTP errors"

