# BlueGreen

## Go implementation — phase 1

The new Go CLI is intentionally separate from the Node.js prototype documented below.
It currently only loads and validates the old and new Compose files and lists their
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

## Existing Node.js prototype

A dependency-free Node.js 22 CLI running on a CI runner, controlling a single Linux Docker host over OpenSSH. Compose is the source of the application service definition. No extra reverse proxy or target-side Node installation. Not production-ready.

## Requirements

* SSH key, trusted known_hosts and Docker permissions on the target; remote curl, sh, mkdir, mv.
* Containerized Nginx attached to the same external Docker network as the application. Mount the upstream **directory**, not an individual file (atomic replacement changes the inode).
* One image-based Compose service with IMAGE_TAG interpolation, exactly one numeric expose port, explicit Docker healthcheck, no host port, fixed container name, dependencies or project-local named volume. Compose run uses unique container names as DNS names. Application must tolerate simultaneous instances, including shared data and jobs.
* One upstream include file per deployment, exclusively managed by this tool, with exactly one server directive.
* Both slot projects use the same Compose file and external network. The target user must be able to write the upstream directory.
* A fresh deployment must first be bootstrapped manually; this CLI only replaces a healthy active slot.

Example Compose:
```yaml
services:
  app:
    image: ghcr.io/example/app:${IMAGE_TAG:?required}
    expose: ["3100"]
    healthcheck:
      test: ["CMD", "curl", "-f", "http://localhost:3100/health/ready"]
      interval: 2s
      timeout: 2s
      retries: 10
    networks: [proxy]
networks:
  proxy:
    external: true
    name: shared-proxy
```

Bootstrap (staging only): create shared-proxy network, attach Nginx, then start app-blue using IMAGE_TAG=1.2.3 docker compose -f /srv/app/compose.yaml -p app-blue run -d --no-deps --name app-blue app. The example image and health command must be replaced with actual ones. Write the upstream include file with exactly `server app-blue:3100;` and validate/reload Nginx. Use the same naming convention and Compose configuration on future deployments.

Nginx example (inside http context):
```nginx
upstream app {
    include /etc/nginx/upstreams/app.conf;
}
server {
    listen 80;
    location / { proxy_pass http://app; }
}
```

## Invocation

```bash
node src/cli.js --host deploy@server \
  --compose /srv/app/compose.yaml --service app --project app \
  --tag 1.2.4 --nginx nginx \
  --upstream-file /srv/nginx/upstreams/app.conf \
  --probe https://staging.example.org/health/ready
```

The probe should go through the actual proxy. Optional --timeout-ms (120000) and --drain-ms (10000). The CLI acquires a remote directory lock and fails closed if it already exists. Pull, start candidate, wait for Docker health, atomically replace upstream, validate/reload, probe, drain, recheck candidate, then stop/remove the old container. Before old retirement, errors restore the original upstream and remove the candidate only after successful restoration. After retirement starts, errors preserve the candidate and require manual inspection. Never remove the lock or a slot without inspecting actual routing after an interrupted deployment.

## Tests

`npm test` runs orchestration and shell-quoting unit tests. CI runs these on pushes/PRs. No deployment happens in CI.

## Limitations

Fixed drain time is not proof of completed requests (especially WebSockets); the HTTP probe checks reachability, not the serving version. No crash recovery journal, no automated bootstrap, no multi-host support, no deployment of applications with shared writers unless the application itself implements safe coordination. Docker health must represent readiness even in passive mode. The supplied tag is scoped to Compose commands, not persisted in the server .env; operators must not independently run compose up on the slot projects. No end-to-end Docker/Nginx validation yet. Verify Compose semantics and actual routing in disposable staging before production.
