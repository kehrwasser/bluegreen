#!/usr/bin/env bash
# Verify ownership-scoped cleanup independently of Caddy reload reliability.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
pid=""
sentinel="bgcleanup-sentinel-$(date +%s)-$$"
cleanup() {
  if [[ -n "$pid" ]]; then
    kill -TERM "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  docker network rm "$sentinel" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
docker network create "$sentinel" >/dev/null
check_clean() {
  local name="$1" owner="io.bluegreen.test=$1"
  [[ -n "$name" ]]
  [[ -z "$(docker ps -aq --filter "label=$owner")" ]]
  [[ -z "$(docker network ls -q --filter "label=$owner")" ]]
  docker network inspect "$sentinel" >/dev/null
  echo "PASS: test-owned containers and network removed ($name); unrelated network retained"
}
run_case() {
  local mode="$1" name="" result=0
  local workers=1
  if [[ "$mode" == failure ]]; then workers=0; fi
  SWITCHES=1 WORKERS="$workers" PORT=18093 bash "$root/tests/caddy-reload.sh" >"$work/$mode.log" 2>&1 &
  pid=$!
  for attempt in $(seq 1 60); do
    name="$(sed -n 's/^Test resources: //p' "$work/$mode.log" | head -1)"
    if [[ -n "$name" ]] && [[ -n "$(docker ps -q --filter "label=io.bluegreen.test=$name")" ]]; then
      break
    fi
    if ! kill -0 "$pid" 2>/dev/null; then break; fi
    sleep 1
  done
  if [[ "$mode" == interrupt ]]; then kill -TERM "$pid"; fi
  wait "$pid" || result=$?
  pid=""
  cat "$work/$mode.log"
  case "$mode" in
    failure) [[ "$result" != 0 ]];;
    interrupt) [[ "$result" == 143 ]];;
    success)
      # A reload error is a Caddy result, not a cleanup failure. The script must
      # have reached its normal report rather than aborting during setup.
      grep -q '^control:' "$work/$mode.log"
      ;;
  esac
  check_clean "$name"
}
run_case success
run_case failure
run_case interrupt
