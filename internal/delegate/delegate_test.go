package delegate

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type recordedCall struct {
	input string
	args  []string
}

type recordingRunner struct {
	calls []recordedCall
}

func (runner *recordingRunner) Run(_ context.Context, input []byte, args ...string) error {
	runner.calls = append(runner.calls, recordedCall{string(input), args})
	return nil
}

func newTestDelegate(t *testing.T) (*Delegate, *recordingRunner) {
	t.Helper()
	runner := &recordingRunner{}
	delegate, err := New(Config{ContainerName: "bluegreen-delegate", Network: "app_default", HostPort: 8081}, runner)
	if err != nil {
		t.Fatal(err)
	}
	return delegate, runner
}

func TestStartIndependentContainerWithInitialRoute(t *testing.T) {
	delegate, runner := newTestDelegate(t)
	if err := delegate.Start(context.Background(), Route{Service: "frontend", Port: 3000}); err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) != 1 {
		t.Fatal("expected one Docker command")
	}
	args := runner.calls[0].args
	command := strings.Join(args, " ")
	for _, expected := range []string{"run --detach", "--name bluegreen-delegate", "--network app_default", "--publish 127.0.0.1:8081:8080"} {
		if !strings.Contains(command, expected) {
			t.Fatalf("missing %q in Docker command", expected)
		}
	}
	assertRoute(t, args[len(args)-1], "frontend:3000")
}

func TestSwitchRouteWithoutRestart(t *testing.T) {
	delegate, runner := newTestDelegate(t)
	for _, service := range []string{"frontend-green", "frontend"} {
		if err := delegate.SwitchRoute(context.Background(), Route{Service: service, Port: 3000}); err != nil {
			t.Fatal(err)
		}
	}
	expected := []string{"exec", "--interactive", "bluegreen-delegate", "caddy", "reload", "--config", "/dev/stdin", "--address", "127.0.0.1:2019"}
	if len(runner.calls) != 2 {
		t.Fatal("expected two reloads")
	}
	for index, call := range runner.calls {
		if !reflect.DeepEqual(call.args, expected) {
			t.Fatalf("unexpected reload command: %v", call.args)
		}
		assertRoute(t, call.input, []string{"frontend-green:3000", "frontend:3000"}[index])
	}
}

func TestInvalidRouteDoesNotExecuteDocker(t *testing.T) {
	delegate, runner := newTestDelegate(t)
	if err := delegate.SwitchRoute(context.Background(), Route{Service: "frontend", Port: 0}); err == nil {
		t.Fatal("invalid port must be rejected")
	}
	if len(runner.calls) != 0 {
		t.Fatal("invalid route must not execute Docker")
	}
}

func assertRoute(t *testing.T, config, upstream string) {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal([]byte(config), &decoded); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(config, "\"dial\":\""+upstream+"\"") {
		t.Fatalf("expected upstream %s in config", upstream)
	}
}

func TestManualDelegateCarriesProjectOwnership(t *testing.T) {
	runner := &recordingRunner{}
	proxy, err := New(Config{Project: "app", ContainerName: "manual", Network: "app_default", HostPort: 8081}, runner)
	if err != nil {
		t.Fatal(err)
	}
	if err := proxy.Start(context.Background(), Route{Service: "frontend", Port: 80}); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(runner.calls[0].args, " ")
	for _, expected := range []string{"io.bluegreen.project=app", "io.bluegreen.legacy=true", "io.bluegreen.routes="} {
		if !strings.Contains(args, expected) {
			t.Fatalf("missing ownership label %q", expected)
		}
	}
}
