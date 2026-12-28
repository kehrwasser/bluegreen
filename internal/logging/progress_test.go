package logging

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kehrwasser/bluegreen/internal/plan"
)

type fakeRuntime struct{ err error }

func (runtime fakeRuntime) Validate(plan.Result) error                 { return nil }
func (runtime fakeRuntime) Execute(context.Context, plan.Action) error { return runtime.err }

func TestProgressShowsConfirmedTrafficAndReadiness(t *testing.T) {
	var output bytes.Buffer
	progress := New(fakeRuntime{}, &output, []string{"api"}, []string{"api=proxy,app_default,8081,80"}, false)
	for _, action := range []plan.Action{
		{Kind: plan.Expand, Service: "api", Instance: "api-green"},
		{Kind: plan.SwitchTraffic, Service: "api", Instance: "api-green"},
	} {
		if err := progress.Execute(context.Background(), action); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(output.String(), "api-green:80  Ready (Compose --wait)  [TRAFFIC]") || !strings.Contains(output.String(), "http://127.0.0.1:8081") {
		t.Fatal(output.String())
	}
	if strings.Contains(output.String(), "\x1b[") {
		t.Fatal("redirected output must not contain terminal escapes")
	}
}

func TestFailedSwitchDoesNotClaimTraffic(t *testing.T) {
	var output bytes.Buffer
	progress := New(fakeRuntime{err: errors.New("failed")}, &output, []string{"api"}, nil, false)
	if err := progress.Execute(context.Background(), plan.Action{Kind: plan.SwitchTraffic, Service: "api", Instance: "api-green"}); err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(output.String(), "Unknown (switch failed)") || strings.Contains(output.String(), "[TRAFFIC]") {
		t.Fatal(output.String())
	}
}

