package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kehrwasser/bluegreen/internal/plan"
)

type progressTestRuntime struct { err error }

func (runtime progressTestRuntime) Validate(plan.Result) error { return nil }
func (runtime progressTestRuntime) Execute(context.Context, plan.Action) error { return runtime.err }

func TestProgressReportsSuccessAndFailure(t *testing.T) {
	var output bytes.Buffer
	runtime := &progressRuntime{Runtime: progressTestRuntime{}, output: &output, total: 1}
	action := plan.Action{Kind: plan.Expand, Service: "api", Instance: "api-green"}
	if err := runtime.Execute(context.Background(), action); err != nil { t.Fatal(err) }
	if !strings.Contains(output.String(), "Deploying api (1/1)") || !strings.Contains(output.String(), "OK Start and wait for api-green") { t.Fatal(output.String()) }
	runtime.Runtime = progressTestRuntime{err: errors.New("failed")}
	if err := runtime.Execute(context.Background(), action); err == nil { t.Fatal("expected failure") }
	if !strings.Contains(output.String(), "FAIL Start and wait for api-green") { t.Fatal(output.String()) }
}

func TestColorDisabledForRedirectedOutput(t *testing.T) {
	var output bytes.Buffer
	if supportsColor(&output) || colored(false, "32", "OK") != "OK" { t.Fatal("unexpected color") }
	if colored(true, "32", "OK") != "\x1b[32mOK\x1b[0m" { t.Fatal("missing color") }
}
