package deployment

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/kehrwasser/bluegreen/internal/plan"
)

type fakeRuntime struct {
	calls []plan.ActionKind
	failAt int
	validationError error
}

func (runtime *fakeRuntime) Validate(plan.Result) error {
	return runtime.validationError
}

func (runtime *fakeRuntime) Execute(_ context.Context, action plan.Action) error {
	runtime.calls = append(runtime.calls, action.Kind)
	if len(runtime.calls) == runtime.failAt {
		return errors.New("failed")
	}
	return nil
}

func TestExecuteSequentially(t *testing.T) {
	kinds := []plan.ActionKind{plan.Expand, plan.WaitReady, plan.SwitchTraffic, plan.Drain, plan.Consolidate, plan.WaitReady, plan.SwitchTraffic, plan.Drain, plan.RemoveGreen}
	deploymentPlan := plan.Result{}
	for _, service := range []string{"backend", "frontend"} {
		for _, kind := range kinds {
			deploymentPlan.Actions = append(deploymentPlan.Actions, plan.Action{Kind: kind, Service: service})
		}
	}
	runtime := &fakeRuntime{}
	if err := Execute(context.Background(), deploymentPlan, runtime); err != nil {
		t.Fatal(err)
	}
	expected := append(append([]plan.ActionKind{}, kinds...), kinds...)
	if !reflect.DeepEqual(runtime.calls, expected) {
		t.Fatalf("unexpected execution order: %v", runtime.calls)
	}
}

func TestExecuteStopsOnReadinessFailure(t *testing.T) {
	runtime := &fakeRuntime{failAt: 2}
	deploymentPlan := plan.Result{Actions: []plan.Action{{Kind: plan.Expand}, {Kind: plan.WaitReady}, {Kind: plan.SwitchTraffic}}}
	if err := Execute(context.Background(), deploymentPlan, runtime); err == nil || len(runtime.calls) != 2 {
		t.Fatal("readiness failure must prevent switching traffic")
	}
}

func TestExecuteStopsOnDrainFailure(t *testing.T) {
	runtime := &fakeRuntime{failAt: 2}
	deploymentPlan := plan.Result{Actions: []plan.Action{{Kind: plan.SwitchTraffic}, {Kind: plan.Drain}, {Kind: plan.Consolidate}}}
	if err := Execute(context.Background(), deploymentPlan, runtime); err == nil || len(runtime.calls) != 2 {
		t.Fatal("drain failure must prevent consolidation")
	}
}

func TestExecuteRejectsInvalidPlanBeforeMutation(t *testing.T) {
	runtime := &fakeRuntime{validationError: errors.New("invalid")}
	if err := Execute(context.Background(), plan.Result{Actions: []plan.Action{{Kind: plan.Expand}}}, runtime); err == nil || len(runtime.calls) != 0 {
		t.Fatal("preflight failure must prevent execution")
	}
}
