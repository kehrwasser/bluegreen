# Bluegreen engineering rules

- Work directly on main; do not create pull requests unless requested.
- Prioritize intention-revealing domain names and readability over idiomatic brevity. Use current and target for deployment states.
- Keep functions focused, at one abstraction level, with explicit control flow. Avoid unnecessary wrappers and abstractions.
- Prefer established libraries over reinventing Compose or CLI parsing.
- Write focused tests with descriptive names and actionable failure messages. Test normalized real Compose inputs where practical.
- Run gofmt, go test ./..., go vet ./..., and go build ./cmd/bluegreen before declaring work complete.
- Never print secrets or full resolved Compose configurations. Keep planning read-only.
- Document limitations and preserve CLI compatibility unless explicitly changing it.
