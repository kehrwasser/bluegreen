# Bluegreen

Go CLI for planning blue/green deployments of Docker Compose services.

## Phase 2: definition diff

Requires Go 1.24+. No Docker daemon or Docker CLI is required.

```bash
go run ./cmd/bluegreen plan --old compose.old.yml --new compose.new.yml
go run ./cmd/bluegreen plan --old compose.old.yml --new compose.new.yml --json
go test ./...
```

The independent internal/diff package compares normalized service, network,
volume, config and secret definitions by name, and reports project name changes.
Each category has sorted added, removed, modified and unchanged names.
Shared resource changes are reported separately; unchanged service definitions
do not imply that their dependencies are unchanged or safe to deploy.

Cobra handles the CLI; compose-go normalizes both files independently with all
profiles enabled, resolved paths and process/local .env interpolation.
The comparison is conservative about differences remaining after normalization.
It does not compare historical file contents, mutable image digests, running
containers or external resource state. Those require a deployment snapshot or
runtime inspection. Only names and change categories are printed.
The plan command does not execute deployments.

## Planned deployment sequence: expansion and consolidation

Update one service at a time. Finish consolidation before starting the next
service. For example, update both frontend and backend from version 1.0 to 2.0.

| Step | frontend | frontend-green | backend | Frontend traffic |
| --- | --- | --- | --- | --- |
| Initial state | 1.0 | — | 1.0 | frontend |
| Expand: start green | 1.0 | 2.0 | 1.0 | frontend |
| Green ready: switch delegate | 1.0 | 2.0 | 1.0 | frontend-green |
| Gracefully recreate original | 2.0 | 2.0 | 1.0 | frontend-green |
| Original ready: switch delegate back | 2.0 | 2.0 | 1.0 | frontend |
| Gracefully stop and remove green | 2.0 | — | 1.0 | frontend |

Expansion Compose (illustrative service definitions):

```yaml
services:
  frontend:
    image: myapp/frontend:1.0
  frontend-green:
    image: myapp/frontend:2.0
  backend:
    image: myapp/backend:1.0
```

Consolidation Compose:

```yaml
services:
  frontend:
    image: myapp/frontend:2.0
  frontend-green:
    image: myapp/frontend:2.0
  backend:
    image: myapp/backend:1.0
```

After green is stopped and removed, the consolidated frontend becomes the
starting state for the backend iteration. Repeat the same sequence for
backend, provided its traffic is routed through a suitable delegate and both
versions can safely coexist. The final application Compose configuration
matches the target, without temporary green services. The delegate persists
independently.

Never switch traffic before readiness checks pass. Docker Compose handles graceful shutdown using the application's stop configuration. The application must finish in-flight requests on shutdown. Zero downtime is not yet verified.

## Deployment execution (Phase 6)

Provision one delegate per routed service on the existing application network:

```bash
bluegreen delegate up --name frontend-proxy --network app_default --host-port 8081 --service frontend --port 80
bluegreen apply --old compose.old.yml --new compose.new.yml --route frontend=frontend-proxy,app_default,8081,80 --yes
```

Wire all relevant traffic through the delegate before applying. Repeat --route
for each modified service, using a distinct delegate. Explicit Compose
healthchecks are required. Docker Compose waits for readiness and uses native graceful shutdown. Applications must handle the configured stop signal and complete in-flight requests within stop_grace_period. Bluegreen does not implement connection draining.
The CLI stops on failure; rollback and recovery are not implemented.
Do not use this on production workloads until real Docker integration and
traffic continuity have been verified.

Deployment progress is printed by default. Use `bluegreen apply --verbose` or
`bluegreen delegate up --verbose` to stream Docker output. Set `NO_COLOR=1`
to disable Bluegreen status colors.
