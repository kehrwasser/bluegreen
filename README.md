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
