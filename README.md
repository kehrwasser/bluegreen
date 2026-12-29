# Bluegreen

Go CLI for planning blue/green deployments of Docker Compose services.

## Phase 2: definition diff

Requires Go 1.24+. No Docker daemon or Docker CLI is required.

```bash
go run ./cmd/bluegreen plan --current compose.old.yml --target compose.new.yml
go run ./cmd/bluegreen plan --current compose.old.yml --target compose.new.yml --json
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

Start the existing application first. From the Compose project directory:

```bash
docker compose -f compose.old.yml up -d
bluegreen delegate up
# Point your existing reverse proxy at the reported delegate endpoint(s).
bluegreen apply --current compose.old.yml --target compose.new.yml
```

One persistent Caddy container (`bluegreen-<project>-delegate`) discovers the
running project's published TCP ports from Docker. For a service with
`8080:80`, the delegate listens at `http://127.0.0.1:18080` on the host
and at `http://bluegreen-<project>-delegate:18080` on the service network.
Both forward to `frontend:80` when the service is named frontend.
The original host port remains unchanged. Rewire your outer proxy once;
Bluegreen does not edit its configuration. All relevant HTTP traffic must
go through the delegate before applying. Direct calls to the original
service or host port are not protected during consolidation.

The default offset is 10000; use `--port-offset 20000` to choose another
offset if needed, or `--project NAME` to select an explicitly named running
project. Docker rejects host port conflicts. Overflow and ambiguous
listeners are rejected. `delegate up --json` prints structured endpoint
metadata. Multiple published ports and multiple services share one Caddy
container; switching one service only changes that service's listeners.
Unpublished services (e.g. Redis without ports) are left alone. Automatic
mode assumes published TCP endpoints are HTTP; it is not a generic TCP or
UDP forwarder. Currently each published service must have one user-defined
network and static published ports; automatic apply rejects changed port
or network definitions and modified services without a suitable delegate.
Use Compose files whose project name matches the running project.

An enabled, explicit Compose healthcheck is required for every service version
that will be started. Use `--accept-no-healthchecks` to opt in to deployments
without one; Compose may then only verify that the container is running.
The option never bypasses a failing healthcheck. The same rule applies to
resume and rollback; unchanged and excluded services are not checked.

The explicit single-service delegate syntax remains available:

```bash
bluegreen delegate up --name frontend-proxy --network app_default --host-port 8081 --service frontend --port 80
bluegreen apply --current compose.old.yml --target compose.new.yml --route frontend=frontend-proxy,app_default,8081,80
```

Repeat explicit --route for each modified service, using distinct manual
delegates. The managed project delegate does not require --route.
Use `--resume` or `--rollback` as described below after failures.
The delegate stays running independently of the application. To uninstall
it, first point the outer proxy directly at the application again, then
remove the managed container with `docker rm -f bluegreen-<project>-delegate`.

Deployment progress is printed by default. Use `bluegreen apply --verbose` or
`bluegreen delegate up --verbose` to stream Docker output. Set `NO_COLOR=1`
to disable Bluegreen status colors.

## Known limitation: Caddy reloads under load

Bluegreen uses Caddy's documented [reload command](https://caddyserver.com/docs/command-line#caddy-reload), which applies configuration through the admin API without restarting the process. The delegate supplies native JSON through /dev/stdin and addresses the local admin endpoint.

On December 26, 2026, an isolated test with Caddy 2.10.2, Docker Desktop 4.6.1 and two continuously running Nginx containers recorded 22,410 successful HTTP requests and 10 empty replies (curl 52) across 100 reloads. The equally long control without reloads recorded 22,737 successful requests and zero failures. All three containers reported zero restarts. Earlier deployment tests also reproduced empty replies using native Docker and Caddy commands without Bluegreen.

These observations establish that Bluegreen is not necessary to reproduce the failures; they do not establish the precise root cause or prove that Bluegreen cannot introduce additional failures. Absolute zero request loss is not guaranteed in this environment. Bluegreen does not implement retries or custom connection draining to compensate for underlying component behavior. Validate the deployment on the intended production stack.

Reproduce with `bash tests/caddy-reload.sh` (optionally `SWITCHES=10` for a shorter run). The diagnostic intentionally exits nonzero when HTTP failures occur; results and reload logs are retained. The integration test also retains its strict HTTP failure criterion. Phase 6 is closed by explicit project-owner decision under the orchestration boundary in AGENTS.md. Absolute zero HTTP errors is not a phase acceptance requirement when the underlying mechanism independently exhibits failures. The strict diagnostic tests remain unchanged.

### Phase 6 closure

- Sequential deployment, readiness gating, routing changes and removal of temporary instances were demonstrated in integration runs.
- Native Docker/application graceful shutdown is used; successful server-throttled responses were observed, but overlap with the actual stop signal during a Bluegreen deployment has not been demonstrated conclusively.
- The isolated Caddy reload limitation is accepted for phase closure, not claimed fixed. The comparative runs do not establish statistical equivalence or guarantee zero additional errors.
- The project owner explicitly closes Phase 6 with these residual verification limitations. Phase 7 (rollback and recovery) may proceed.

## Phase 7: recovery (implementation pending verification)

Repeat the original apply command with identical Compose definitions and routes plus `--resume` to continue from the first unconfirmed action. Use `--rollback` to restore the original definitions; an interrupted rollout restores the active service and reverses completed services without requiring the failed target to become healthy. Without a checkpoint, rollback assumes the target is currently deployed. Checkpoints store only a fingerprint and progress, not resolved secrets. Locks are local to the OS user and project name, not distributed across hosts or users. Do not modify the Docker context, environment, Compose files or delegates during recovery. An interrupted native command can have uncertain effects; Compose up uses native configuration reconciliation rather than forced recreation. Replay safety and external Docker operations require integration verification. Phase 7 is not accepted until these paths are verified.


## Selective rollout and delegate management

```sh
bluegreen plan --current compose.old.yml --target compose.new.yml --service frontend
bluegreen apply --current compose.old.yml --target compose.new.yml --service frontend --plain
bluegreen delegate list --project bluegreen
bluegreen delegate list --json
# Redirect your external reverse proxy directly to the original services first:
bluegreen delegate down --project bluegreen --confirm-proxy-redirected
```

Repeat `--service` to select several services. Other services retain their
current definitions; use the same selection and Compose files for resume or
rollback. Shared resource and selected dependency changes are rejected.
Application-level compatibility across versions is the operator's responsibility.
The previous `--old`, `--new` and `--yes` flags remain compatibility aliases;
`--yes` is no longer required.

The delegate list reads live Caddy routing, not the initial route labels.
Stopped or unreachable delegates report unknown routing. Removal targets only
the labeled managed delegate, and refuses while a deployment checkpoint exists.
New manually named delegates are also labeled and discoverable. Specify
`--project` for manual delegates on an external network without Compose labels;
use `delegate down --project NAME --service SERVICE` to disambiguate them.
Older manually named, unlabeled delegates cannot be safely discovered or removed
automatically; migrate by redirecting traffic away, removing the old container
manually, then installing a project-managed delegate.

Apply defaults to animated progress in a terminal; `--plain` prints chronological
snapshots and `--verbose` adds native command diagnostics. Colors are disabled
for redirected output or when NO_COLOR is set. Initial state is observed through
Docker and Caddy; subsequent readiness means the native Compose wait succeeded.

## Pipeline deployment (initial and selective)

Keep the current and target Compose files in the same project directory, with a
stable project name (`name:` or an unchanged directory/environment). The
pipeline owns promotion of the resulting configuration:

```sh
export BLUEGREEN_STATE_DIR=/persistent/bluegreen/deployments
bluegreen apply --current compose.yml --target compose.next.yml --output compose.result.yml \
  && mv compose.result.yml compose.yml
```

If `compose.yml` does not exist and Docker has no containers for the project,
Bluegreen plans an initial deployment: Compose starts the full project with
`up --detach --wait`, then Bluegreen creates its independent HTTP delegate
where static published TCP ports exist. Use `--port-offset` to change the
initial delegate port offset. The outer proxy is still provisioned separately.
A mismatched file/container state fails closed; stopped containers count as
existing. `plan` can preview an initial deployment without Docker. Initial
rollouts cannot use `--service` or manual `--route`. On failure retain the target
and rerun with `--resume` or `--rollback`; initial rollback removes the managed
delegate first and runs Compose down without deleting volumes. The delegate
start uses the existing Docker lifecycle and is replayable; it does not add a
separate health polling mechanism.

For selective rollouts pass `--service SERVICE` (repeatable) and promote the
result, not the target. `--output` stages an unresolved source YAML before the
rollout, checks its normalized semantics against the selected deployment, then
publishes it only after successful forward execution (including no-op plans).
No output is published on rollback. Output must be a new file beside both input
files; existing files are never overwritten. Full deployment output copies the
target source bytes; partial output substitutes selected service definitions
into the current source, retaining variable references and secret references.
Selective export conservatively rejects aliases, custom tags, includes and
extends instead of writing a potentially incorrect document. Shared resource
changes remain unsupported during updates. Keep referenced files and the
interpolation environment stable and retain them for recovery.

Mount `BLUEGREEN_STATE_DIR` on persistent storage shared by every invocation
for the same Docker daemon and project (including delegate commands). Locks
are filesystem-local, not distributed: serialize pipeline jobs per project,
including the final `mv`. Use a consistent project directory and Docker context
through recovery. A failure between successful Bluegreen exit and pipeline
promotion requires the pipeline to retain and promote the result before the
next deployment; Bluegreen does not replace the input file itself.

## Local deployment simulation with Just

With Go, Docker Compose, `just`, and `curl` installed, run from the repository root:

```sh
just demo-init             # native Compose v1 + delegate
just demo-status           # frontend v1, backend v1
just demo-deploy frontend  # only frontend v2; promote compose.result.yml
just demo-status           # frontend v2, backend v1
just demo-deploy backend   # backend v2; promote the resulting Compose again
just demo-status           # both v2
just demo-clean            # remove the disposable demonstration project
```

`just demo-run` executes and checks the whole sequence, leaving both services up.
To test the automatic initial deployment instead, start with
`just demo-init-bluegreen` (on a clean demo), then deploy either service as above.

The fixture changes both HTTP responses in v2 so skipped changes are visible.
Read the running versions via the Caddy delegate at `http://127.0.0.1:18891/`
(frontend) and `http://127.0.0.1:18892/` (backend). Ports 8891, 8892, 18891, and
18892 must be free. All app and delegate host bindings are loopback-only.
The project is named `bluegreen-local-demo`; generated files, the binary and
recovery state stay in the ignored `examples/local-deployment/.run/` directory.
The `demo-deploy` recipe displays the result diff before atomically promoting
it; it never replaces the current file if Bluegreen exits unsuccessfully.
`demo-clean` deliberately discards this demo's recovery state and containers.
