set shell := ["bash", "-eu", "-o", "pipefail", "-c"]

demo_dir := justfile_directory() + "/examples/local-deployment"
work := demo_dir + "/.run"
bluegreen := work + "/bluegreen"
project := "bluegreen-local-demo"
export BLUEGREEN_STATE_DIR := work + "/state"

# List local deployment commands.
default:
    @just --list

# Build Bluegreen from the local source tree.
demo-build:
    mkdir -p "{{work}}"
    go build -o "{{bluegreen}}" ./cmd/bluegreen

# Start v1 with native Docker Compose, then attach Bluegreen's delegate.
demo-init: demo-build
    test ! -e "{{work}}/compose.yml" || { echo 'Demo already initialized; use just demo-status or demo-clean.' >&2; exit 1; }
    test -z "$(docker ps -aq --filter 'label=com.docker.compose.project={{project}}')" || { echo 'Demo containers already exist; use just demo-clean.' >&2; exit 1; }
    cp "{{demo_dir}}/compose.v1.yml" "{{work}}/compose.yml"
    docker compose -f "{{work}}/compose.yml" up -d --wait
    "{{bluegreen}}" delegate up --project "{{project}}"
    just demo-check v1 v1

# Alternative: simulate a CI initial deployment through Bluegreen itself.
demo-init-bluegreen: demo-build
    test ! -e "{{work}}/compose.yml" || { echo 'Demo already initialized; use just demo-clean first.' >&2; exit 1; }
    cp "{{demo_dir}}/compose.v1.yml" "{{work}}/compose.initial.yml"
    "{{bluegreen}}" apply --current "{{work}}/compose.yml" --target "{{work}}/compose.initial.yml" --output "{{work}}/compose.result.yml" --timeout 5m
    mv "{{work}}/compose.result.yml" "{{work}}/compose.yml"
    just demo-check v1 v1

# Deploy one service from v2, then promote the effective result (not the v2 target).
demo-deploy service: demo-build
    test -f "{{work}}/compose.yml" || { echo 'Run just demo-init first.' >&2; exit 1; }
    case "{{service}}" in frontend|backend) ;; *) echo 'Choose frontend or backend.' >&2; exit 1 ;; esac
    cp "{{demo_dir}}/compose.v2.yml" "{{work}}/compose.next.yml"
    "{{bluegreen}}" plan --current "{{work}}/compose.yml" --target "{{work}}/compose.next.yml" --service "{{service}}"
    "{{bluegreen}}" apply --current "{{work}}/compose.yml" --target "{{work}}/compose.next.yml" --service "{{service}}" --output "{{work}}/compose.result.yml" --timeout 5m
    @echo 'Resulting Compose changes:'
    diff -u "{{work}}/compose.yml" "{{work}}/compose.result.yml" || test "$?" -eq 1
    mv "{{work}}/compose.result.yml" "{{work}}/compose.yml"

# Inspect live HTTP responses through the delegate and the current Compose file.
demo-status:
    docker compose -f "{{work}}/compose.yml" ps
    @curl --retry 10 --retry-all-errors --retry-delay 1 --max-time 5 -fsS http://127.0.0.1:18891/
    @curl --retry 10 --retry-all-errors --retry-delay 1 --max-time 5 -fsS http://127.0.0.1:18892/
    @echo 'Current Compose:'
    @cat "{{work}}/compose.yml"

# Assert actual service versions through Caddy, including after a partial rollout.
demo-check frontend backend:
    test "$(curl --retry 10 --retry-all-errors --retry-delay 1 --max-time 5 -fsS http://127.0.0.1:18891/)" = "frontend {{frontend}}"
    test "$(curl --retry 10 --retry-all-errors --retry-delay 1 --max-time 5 -fsS http://127.0.0.1:18892/)" = "backend {{backend}}"
    grep -Fq 'echo frontend {{frontend}} ' "{{work}}/compose.yml"
    grep -Fq 'echo backend {{backend}} ' "{{work}}/compose.yml"

# Run the entire local simulation. Leave the final containers up for inspection.
demo-run:
    just demo-init
    just demo-deploy frontend
    just demo-check v2 v1
    just demo-deploy backend
    just demo-check v2 v2
    just demo-status

# Remove only the local demo project, its delegate, and generated files.
demo-clean:
    ids="$(docker ps -aq --filter 'label=io.bluegreen.project={{project}}' --filter 'name=^/bluegreen-{{project}}-delegate$')"; if [[ -n "$ids" ]]; then docker rm -f $ids; fi
    docker compose -f "{{demo_dir}}/compose.v1.yml" down --remove-orphans
    rm -rf "{{work}}"
