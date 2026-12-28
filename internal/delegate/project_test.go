package delegate

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestDiscoverPublishedPortsForSingleProject(t *testing.T) {
	network := map[string]json.RawMessage{"app_default": json.RawMessage("{}")}
	project, err := projectRoutes([]composeContainer{
		{Project: "app", Service: "frontend", Networks: network, Ports: map[string][]portBinding{
			"80/tcp": {{HostPort: "8080"}, {HostPort: "8080"}},
			"81/tcp": {{HostPort: "8081"}},
		}},
		{Project: "app", Service: "backend", Networks: network, Ports: map[string][]portBinding{"80/tcp": {{HostPort: "8082"}}}},
		{Project: "app", Service: "redis", Networks: network, Ports: map[string][]portBinding{"6379/tcp": nil}},
	}, 10000)
	if err != nil {
		t.Fatal(err)
	}
	if project.ContainerName != "bluegreen-app-delegate" || len(project.Routes) != 3 {
		t.Fatalf("unexpected delegate: %+v", project)
	}
	if project.Routes[0].ListenerPort != 18080 || project.Routes[0].UpstreamPort != 80 {
		t.Fatalf("unexpected mapping: %+v", project.Routes[0])
	}
	config, err := project.initialConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(config), "frontend:80") || !strings.Contains(string(config), "backend:80") || strings.Contains(string(config), "redis") {
		t.Fatalf("unexpected config: %s", config)
	}
}

func TestProjectSwitchPreservesOtherServiceAndUpdatesAllPorts(t *testing.T) {
	project := ProjectDelegate{Routes: []ProjectRoute{
		{"frontend", "app_default", 8080, 80, 18080},
		{"frontend", "app_default", 8081, 81, 18081},
		{"backend", "app_default", 8082, 80, 18082},
	}}
	config, err := project.initialConfig()
	if err != nil {
		t.Fatal(err)
	}
	backend := ProjectSwitcher{Project: project, Service: "backend"}
	config, err = backend.updatedConfig(config, "backend-green")
	if err != nil {
		t.Fatal(err)
	}
	frontend := ProjectSwitcher{Project: project, Service: "frontend"}
	config, err = frontend.updatedConfig(config, "frontend-green")
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"frontend-green:80", "frontend-green:81", "backend-green:80", ":18080", ":18081", ":18082"} {
		if !strings.Contains(string(config), expected) {
			t.Fatalf("missing %s: %s", expected, config)
		}
	}
	config, err = frontend.updatedConfig(config, "frontend")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(config), "frontend-green") || !strings.Contains(string(config), "backend-green:80") {
		t.Fatalf("switch back must preserve other service: %s", config)
	}
}

func TestProjectDiscoveryRejectsOverflowAndAmbiguousPorts(t *testing.T) {
	network := map[string]json.RawMessage{"app_default": json.RawMessage("{}")}
	one := composeContainer{Project: "app", Service: "one", Networks: network, Ports: map[string][]portBinding{"80/tcp": {{HostPort: "60000"}}}}
	if _, err := projectRoutes([]composeContainer{one}, 10000); err == nil {
		t.Fatal("overflowing listener must be rejected")
	}
	one.Ports["80/tcp"] = []portBinding{{HostPort: "8080"}}
	two := one
	two.Service = "two"
	if _, err := projectRoutes([]composeContainer{one, two}, 10000); err == nil {
		t.Fatal("ambiguous listener must be rejected")
	}
	two.Project = "other"
	if _, err := projectRoutes([]composeContainer{one, two}, 10000); err == nil {
		t.Fatal("multiple projects must be rejected")
	}
}

type projectRecordingRunner struct {
	recordingRunner
	live []byte
}

func (runner *projectRecordingRunner) Query(_ context.Context, _ ...string) ([]byte, error) {
	return runner.live, nil
}

func TestProjectSwitchUsesLiveCaddyConfig(t *testing.T) {
	project := ProjectDelegate{ContainerName: "bluegreen-app-delegate", Routes: []ProjectRoute{
		{"frontend", "app_default", 8080, 80, 18080},
		{"backend", "app_default", 8081, 80, 18081},
	}}
	config, err := project.initialConfig()
	if err != nil {
		t.Fatal(err)
	}
	runner := &projectRecordingRunner{live: config}
	switcher := ProjectSwitcher{Project: project, Service: "frontend", Runner: runner}
	if err := switcher.SwitchRoute(context.Background(), Route{Service: "frontend-green", Port: 80}); err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) != 1 || !strings.Contains(runner.calls[0].input, "frontend-green:80") || !strings.Contains(runner.calls[0].input, "backend:80") {
		t.Fatalf("unexpected reload: %+v", runner.calls)
	}
}


func TestLiveUpstreamsReadActualGreenRoute(t *testing.T) {
	project := ProjectDelegate{Routes: []ProjectRoute{
		{"frontend", "app_default", 8080, 80, 18080},
		{"backend", "app_default", 8081, 80, 18081},
	}}
	config, err := project.initialConfig()
	if err != nil {
		t.Fatal(err)
	}
	switcher := ProjectSwitcher{Project: project, Service: "frontend"}
	config, err = switcher.updatedConfig(config, "frontend-green")
	if err != nil {
		t.Fatal(err)
	}
	runner := &projectRecordingRunner{live: config}
	live, err := LiveUpstreams(context.Background(), runner, "proxy")
	if err != nil {
		t.Fatal(err)
	}
	if live[":18080"] != "frontend-green:80" || live[":18081"] != "backend:80" {
		t.Fatalf("unexpected live routes: %v", live)
	}
	runner.live = []byte("not JSON")
	if _, err := LiveUpstreams(context.Background(), runner, "proxy"); err == nil {
		t.Fatal("invalid routing must not be reported as verified")
	}
}
