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
