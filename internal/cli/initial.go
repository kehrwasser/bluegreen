package cli

import (
 "context"
 "fmt"
 "io"
 "os"
 "path/filepath"
 "strings"
 "time"

 "github.com/compose-spec/compose-go/v2/types"
 "github.com/kehrwasser/bluegreen/internal/compose"
 "github.com/kehrwasser/bluegreen/internal/delegate"
 "github.com/kehrwasser/bluegreen/internal/deployment"
 "github.com/kehrwasser/bluegreen/internal/plan"
 "github.com/kehrwasser/bluegreen/internal/recovery"
)

func stateDirectory() (string, error) {
 if directory := os.Getenv("BLUEGREEN_STATE_DIR"); directory != "" { return filepath.Abs(directory) }
 directory, err := os.UserConfigDir()
 if err != nil { return "", err }
 return filepath.Join(directory, "bluegreen", "deployments"), nil
}

func currentMissing(path string) (bool, error) {
 _, err := os.Lstat(path)
 if os.IsNotExist(err) { return true, nil }
 return false, err
}

func projectExists(ctx context.Context, runner delegate.QueryRunner, name string) (bool, error) {
 ids, err := runner.Query(ctx, "ps", "-a", "--filter", "label=com.docker.compose.project="+name, "--format", "{{.ID}}")
 if err != nil { return false, err }
 return strings.TrimSpace(string(ids)) != "", nil
}

func deploymentState(ctx context.Context, runner delegate.QueryRunner, session *recovery.Session, name string, initial, recovering bool) error {
 pending, err := session.HasPending()
 if err != nil { return err }
 if pending {
  if !recovering { return fmt.Errorf("unfinished deployment: use --resume or --rollback") }
  return nil
 }
 exists, err := projectExists(ctx, runner, name)
 if err != nil { return err }
 if initial == exists { return fmt.Errorf("Compose file and Docker project %q disagree; reconcile deployment state before applying", name) }
 if initial {
  existing, err := delegate.List(ctx, runner, name)
  if err != nil { return err }
  if len(existing) != 0 { return fmt.Errorf("managed delegate already exists for %q; reconcile deployment state", name) }
 }
 return nil
}

func applyInitial(ctx context.Context, output, warnings io.Writer, paths composePaths, target *types.Project, runner delegate.DockerRunner, session *recovery.Session, mode, resultPath string, timeout time.Duration, offset int, acceptNoHealthchecks bool) error {
 forward, reverse, err := plan.GenerateInitial(target)
 if err != nil { return err }
 proxy, err := delegate.InitialProject(target, offset)
 if err != nil { return err }
 fingerprint, err := recovery.Fingerprint(forward, reverse, []string{fmt.Sprint(offset)})
 if err != nil { return err }
 var publish func() error
 if mode != "rollback" {
  var cleanup func()
  publish, cleanup, err = compose.PrepareResult(ctx, paths.current, paths.target, resultPath, nil, target)
  if err != nil { return err }; defer cleanup()
 }
 runtime := initialProgress{DockerRuntime: deployment.DockerRuntime{Runner: runner, Timeout: timeout, AcceptNoHealthchecks: acceptNoHealthchecks, Warnings: warnings, InitialDelegate: proxy}, output: output}
 if err := session.RunWithResult(ctx, forward, reverse, runtime, fingerprint, mode, publish); err != nil { return err }
 fmt.Fprintln(output, "Initial deployment operation completed")
 if mode != "rollback" { for _, route := range proxy.Routes { fmt.Fprintf(output, "Delegate: http://127.0.0.1:%d -> %s:%d\n", route.ListenerPort, route.Service, route.UpstreamPort) } }
 return nil
}

type initialProgress struct { deployment.DockerRuntime; output io.Writer }
func (runtime initialProgress) Execute(ctx context.Context, action plan.Action) error {
 fmt.Fprintf(runtime.output, "START %s %s\n", action.Kind, action.Instance)
 if err := runtime.DockerRuntime.Execute(ctx, action); err != nil { return err }
 fmt.Fprintf(runtime.output, "OK %s %s\n", action.Kind, action.Instance)
 return nil
}
