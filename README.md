# Bluegreen

Go CLI for planning blue/green deployments of Docker Compose services.

## Phase 2: service diff

Requires Go 1.24+. No Docker daemon or Docker CLI is required.

```bash
go run ./cmd/bluegreen plan --old compose.old.yml --new compose.new.yml
go test ./...
```

The plan lists added, removed, modified and unchanged services in sorted order.
Cobra handles the CLI; compose-go loads and normalizes both files independently,
with all profiles enabled, resolved paths and process/local .env interpolation.
The diff compares normalized service definitions, not raw YAML. It does not
inspect running containers, image digests, external file contents or changes
to top-level resource definitions. It is conservative about list ordering and
other differences remaining after Compose normalization. No historical
environment snapshot is maintained. Only service names are printed.
Deployment execution and routing are not implemented.
