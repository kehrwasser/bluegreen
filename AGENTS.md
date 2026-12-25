# Bluegreen engineering rules

- Work directly on main; do not create pull requests unless requested.
- Prioritize intention-revealing domain names and readability over idiomatic brevity. Use current and target for deployment states.
- Keep functions focused, at one abstraction level, with explicit control flow. Avoid unnecessary wrappers and abstractions.
- Prefer established libraries over reinventing Compose or CLI parsing.
- Write focused tests with descriptive names and actionable failure messages. Test normalized real Compose inputs where practical.
- Run gofmt, go test ./..., go vet ./..., and go build ./cmd/bluegreen before declaring work complete.
- Never print secrets or full resolved Compose configurations. Keep planning read-only.
- Document limitations and preserve CLI compatibility unless explicitly changing it.

## CLI experience
- Treat Docker Compose and Ollama as UX references: discoverable commands, helpful examples, readable progress and actionable errors.
- Provide consistent human-readable output and machine-readable JSON; respect non-interactive terminals and NO_COLOR.
- Prefer descriptive domain names over idiomatic brevity. Avoid abstractions that obscure control flow.

## Deployment safety
- Detect indirect resource changes or reject unsupported changes before mutating Docker state.
- Generate and validate a deployment plan before execution.
- Never switch traffic before Docker Compose readiness checks pass. Switch traffic away before stopping containers; use native graceful shutdown.
- Persist deployment checkpoints, prevent concurrent operations, and support explicit rollback and safe resumption.
- Keep the delegate independent of the application rollout.
- Test failure paths and real Docker/Caddy integration. Do not claim zero downtime or completed phases without verification.

## Orchestration boundary
- Bluegreen coordinates deployment order and state transitions. Do not reimplement low-level functionality already provided by Docker, Docker Compose, Caddy or the application.
- Delegate lifecycle and readiness to Docker Compose, routing to Caddy, and graceful shutdown to the application via Docker's stop signal and stop_grace_period.
- Do not implement request counters, connection draining, health polling or custom shutdown mechanisms. Document prerequisites and verify behavior through integration tests.
