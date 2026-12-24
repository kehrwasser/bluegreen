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
Deployment execution and routing are not implemented.

## Planned deployment sequence: expansion and consolidation

Update one service at a time. Finish consolidation before starting the next
service. For example, update both frontend and backend from version 1.0 to 2.0.

| Step | frontend | frontend-green | backend | Frontend traffic |
| --- | --- | --- | --- | --- |
| Initial state | 1.0 | — | 1.0 | frontend |
| Expand: start green | 1.0 | 2.0 | 1.0 | frontend |
| Green ready: switch delegate | 1.0 | 2.0 | 1.0 | frontend-green |
| Drain and recreate original | 2.0 | 2.0 | 1.0 | frontend-green |
| Original ready: switch delegate back | 2.0 | 2.0 | 1.0 | frontend |
| Drain and remove green | 2.0 | — | 1.0 | frontend |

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

After green is drained and removed, the consolidated frontend becomes the
starting state for the backend iteration. Repeat the same sequence for
backend, provided its traffic is routed through a suitable delegate and both
versions can safely coexist. The final application Compose configuration
matches the target, without temporary green services. The delegate persists
independently.

Never switch traffic before readiness checks pass. Drain existing traffic
before stopping either version. This is the intended design, not an implemented
or verified zero-downtime guarantee. Phase 3 generates configurations only;
later phases handle ordering, routing, execution and rollback.
