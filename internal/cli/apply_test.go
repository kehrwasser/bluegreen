package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kehrwasser/bluegreen/internal/compose"
	"github.com/kehrwasser/bluegreen/internal/delegate"
	"github.com/kehrwasser/bluegreen/internal/deployment"
	"github.com/kehrwasser/bluegreen/internal/plan"
)

func TestApplyRequiresTarget(t *testing.T) {
	var output bytes.Buffer
	err := Run(context.Background(), []string{"apply", "--current", "old.yml"}, &output, &output)
	if err == nil || err.Error() != "--target is required" {
		t.Fatalf("expected missing paths error, got %v", err)
	}
}

func TestParseRoutesRejectsSharedDelegate(t *testing.T) {
	_, err := parseRoutes([]string{"frontend=proxy,app_default,8081,80", "backend=proxy,app_default,8081,80"}, delegate.DockerRunner{})
	if err == nil {
		t.Fatal("shared delegate must be rejected")
	}
}

func TestManagedRoutesUseNormalizedComposePortsWithoutHealthcheck(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "compose.old.yml")
	newPath := filepath.Join(dir, "compose.new.yml")
	for path, image := range map[string]string{oldPath: "nginx:1.26", newPath: "nginx:1.27"} {
		content := "name: example\nservices:\n  frontend:\n    image: " + image + "\n    ports: ['8080:80']\n  backend:\n    image: redis:7\n"
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	projects, err := compose.LoadDeploymentProjects(context.Background(), oldPath, newPath)
	if err != nil {
		t.Fatal(err)
	}
	project := delegate.ProjectDelegate{Project: "example", ContainerName: "bluegreen-example-delegate", Routes: []delegate.ProjectRoute{
		{Service: "frontend", Network: "example_default", PublishedPort: 8080, UpstreamPort: 80, ListenerPort: 18080},
	}}
	routes, specs, err := managedRoutes(project, delegate.DockerRunner{}, projects, []string{"frontend"})
	if err != nil {
		t.Fatal(err)
	}
	if len(routes) != 1 || routes["frontend"].Port != 80 || len(specs) != 1 || specs[0] != "frontend=bluegreen-example-delegate,example_default,18080,80" {
		t.Fatalf("unexpected routes: %v %v", routes, specs)
	}
	deploymentPlan, err := plan.Generate(projects.Current, projects.Target)
	if err != nil {
		t.Fatal(err)
	}
	runtime := deployment.DockerRuntime{Runner: delegate.DockerRunner{}, Routes: routes, Timeout: time.Minute}
	if err := runtime.Validate(deploymentPlan); err == nil {
		t.Fatal("missing explicit healthcheck must fail preflight")
	}
	runtime.AcceptNoHealthchecks = true
	if err := runtime.Validate(deploymentPlan); err != nil {
		t.Fatalf("explicit healthcheck override must pass preflight: %v", err)
	}
	if _, _, err := managedRoutes(project, delegate.DockerRunner{}, projects, []string{"backend"}); err == nil {
		t.Fatal("modified unpublished service must not be deployed without an explicit route")
	}
}

func TestApplyDiscoversCurrentComposeFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(path, []byte("name: example\nservices:\n  frontend:\n    image: nginx:1.26\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COMPOSE_FILE", path)
	paths := composePaths{target: "next.yml"}
	if err := paths.validate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if paths.current != path {
		t.Fatalf("expected discovered current file %q, got %q", path, paths.current)
	}
}
