# BlueGreen

## Go implementation — phase 1

The Go CLI currently only loads and validates the old and new Compose files and lists their
services. It does not compute a diff or change any containers, networks or routing.

Requirements: Go 1.24+ (required by compose-go). For phase 1, neither the Docker CLI
nor a running Docker daemon is necessary.

```bash
go run ./cmd/bluegreen plan --old compose.old.yml --new compose.new.yml
go test ./...
```

The CLI uses Cobra for commands and flags and compose-go for parsing,
normalization and validation. Each file is loaded independently into a
`*types.Project` with all profiles enabled, relative paths resolved against
its own directory, and interpolation using the process environment and local
.env file. Supply the interpolation values appropriate for both files; this
phase does not snapshot separate historical environment values. Only service
names are printed. Loader tests use actual Compose YAML files and the library,
without requiring Docker.
