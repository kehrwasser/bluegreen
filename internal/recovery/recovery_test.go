package recovery

import (
 "context"
 "fmt"
 "testing"

 "github.com/kehrwasser/bluegreen/internal/plan"
)

type testRuntime struct { calls []string; fail string }
func (runtime *testRuntime) Validate(plan.Result) error { return nil }
func (runtime *testRuntime) Execute(_ context.Context, action plan.Action) error {
 runtime.calls = append(runtime.calls, action.Instance)
 if action.Instance == runtime.fail { return fmt.Errorf("injected failure") }
 return nil
}
func TestResumeAndLock(t *testing.T) {
 directory := t.TempDir()
 session, err := Open(directory, "project")
 if err != nil { t.Fatal(err) }
 if other, err := Open(directory, "project"); err == nil { other.Close(); t.Fatal("concurrent lock acquired") }
 forward := plan.Result{Actions: []plan.Action{{Instance:"first"},{Instance:"second"}}}
 runtime := &testRuntime{fail:"second"}
 if err := session.Run(context.Background(), forward, plan.Result{}, runtime, "fingerprint", "apply"); err == nil { t.Fatal("expected failure") }
 session.Close()
 session, err = Open(directory, "project")
 if err != nil { t.Fatal(err) }
 defer session.Close()
 runtime = &testRuntime{}
 if err := session.Run(context.Background(), forward, plan.Result{}, runtime, "fingerprint", "resume"); err != nil { t.Fatal(err) }
 if len(runtime.calls)!=1 || runtime.calls[0]!="second" { t.Fatalf("unexpected replay: %v", runtime.calls) }
}

func TestFailedExpansionRollbackDoesNotStartTarget(t *testing.T) {
 forward := plan.Result{Actions: []plan.Action{
  {Kind:plan.Expand,Service:"api",Instance:"api-green"},
  {Kind:plan.SwitchTraffic,Service:"api",Instance:"api-green"},
  {Kind:plan.Consolidate,Service:"api",Instance:"api"},
  {Kind:plan.SwitchTraffic,Service:"api",Instance:"api"},
  {Kind:plan.RemoveGreen,Service:"api",Instance:"api-green"},
 }}
 session, err := Open(t.TempDir(), "project")
 if err != nil { t.Fatal(err) }
 defer session.Close()
 runtime := &testRuntime{fail:"api-green"}
 if err := session.Run(context.Background(), forward, plan.Result{}, runtime, "fingerprint", "apply"); err == nil { t.Fatal("expected failure") }
 runtime = &testRuntime{}
 if err := session.Run(context.Background(), forward, plan.Result{}, runtime, "fingerprint", "rollback"); err != nil { t.Fatal(err) }
 if len(runtime.calls)!=2 || runtime.calls[0]!="api" || runtime.calls[1]!="api-green" { t.Fatalf("unexpected rollback: %v",runtime.calls) }
}


func TestInitialRollbackRemovesDelegateBeforeProject(t *testing.T) {
 forward := plan.Result{Initial:true, Actions: []plan.Action{{Kind:plan.StartProject,Instance:"project"},{Kind:plan.StartDelegate,Instance:"delegate"}}}
 reverse := plan.Result{Initial:true, Actions: []plan.Action{{Kind:plan.StopDelegate,Instance:"delegate"},{Kind:plan.StopProject,Instance:"project"}}}
 session, err := Open(t.TempDir(), "project")
 if err != nil { t.Fatal(err) }; defer session.Close()
 runtime := &testRuntime{fail:"delegate"}
 published := false
 publish := func() error { published = true; return nil }
 if err := session.RunWithResult(context.Background(), forward, reverse, runtime, "initial", "apply", publish); err == nil || published { t.Fatal("failed initial deployment was published") }
 runtime = &testRuntime{}
 if err := session.RunWithResult(context.Background(), forward, reverse, runtime, "initial", "rollback", publish); err != nil { t.Fatal(err) }
 if published || len(runtime.calls)!=2 || runtime.calls[0]!="delegate" || runtime.calls[1]!="project" { t.Fatalf("unexpected rollback: %v",runtime.calls) }
}

func TestResultPublicationFailurePreservesCheckpoint(t *testing.T) {
 forward := plan.Result{Actions: []plan.Action{{Instance:"project"}}}
 session, err := Open(t.TempDir(), "project")
 if err != nil { t.Fatal(err) }; defer session.Close()
 runtime := &testRuntime{}
 if err := session.RunWithResult(context.Background(), forward, plan.Result{}, runtime, "export", "apply", func() error { return fmt.Errorf("disk full") }); err == nil { t.Fatal("expected publication failure") }
 runtime = &testRuntime{}
 if err := session.RunWithResult(context.Background(), forward, plan.Result{}, runtime, "export", "resume", func() error { return nil }); err != nil { t.Fatal(err) }
 if len(runtime.calls)!=0 { t.Fatal("completed deployment actions were repeated") }
}
