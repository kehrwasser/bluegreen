package plan

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/kehrwasser/bluegreen/internal/compose"
)

func loadProject(t *testing.T, version string) *types.Project {
	t.Helper()
	path := filepath.Join(t.TempDir(), "compose.yml")
	content := "name: example\nservices:\n  api:\n    image: api:" + version + "\n    depends_on: [worker]\n  worker:\n    image: worker:" + version + "\n  unchanged:\n    image: unchanged:1\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	project, err := compose.LoadProject(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return project
}

func TestGenerateDependencyOrderAndActions(t *testing.T) {
	current, target := loadProject(t, "1"), loadProject(t, "2")
	result, err := Generate(current, target)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.ServiceOrder, []string{"worker", "api"}) {
		t.Fatalf("unexpected order: %v", result.ServiceOrder)
	}
	expected := []ActionKind{Expand, WaitReady, SwitchTraffic, Drain, Consolidate, WaitReady, SwitchTraffic, Drain, RemoveGreen}
	if len(result.Actions) != 18 {
		t.Fatalf("expected 18 actions, got %d", len(result.Actions))
	}
	for index, action := range result.Actions {
		if action.Kind != expected[index%9] {
			t.Fatalf("action %d: unexpected kind %s", index, action.Kind)
		}
		if action.Service != result.ServiceOrder[index/9] {
			t.Fatalf("action %d: unexpected service %s", index, action.Service)
		}
	}
	if result.Actions[2].Instance != "worker-green" || result.Actions[6].Instance != "worker" {
		t.Fatal("traffic must switch to green and then back to original")
	}
	secondExpansion := result.Actions[9].Project
	if secondExpansion.Services["worker"].Image != "worker:2" || secondExpansion.Services["api"].Image != "api:1" {
		t.Fatal("second iteration must build on first result")
	}
	if _, exists := secondExpansion.Services["worker-green"]; exists {
		t.Fatal("previous green must be removed")
	}
	if !reflect.DeepEqual(result.ResultingProject.Services, target.Services) {
		t.Fatal("final services must match target")
	}
	if current.Services["worker"].Image != "worker:1" {
		t.Fatal("current project must remain unchanged")
	}
	again, err := Generate(current, target)
	if err != nil || !reflect.DeepEqual(result, again) {
		t.Fatal("plan must be deterministic")
	}
}

func TestGenerateRejectsUnsupportedChanges(t *testing.T) {
	current, target := loadProject(t, "1"), loadProject(t, "2")
	delete(target.Services, "unchanged")
	if _, err := Generate(current, target); err == nil {
		t.Fatal("removed service must be rejected")
	}
	target = loadProject(t, "2")
	target.Name = "different"
	if _, err := Generate(current, target); err == nil {
		t.Fatal("project rename must be rejected")
	}
}

func TestGenerateNoChanges(t *testing.T) {
	current := loadProject(t, "1")
	result, err := Generate(current, current)
	if err != nil || len(result.Actions) != 0 {
		t.Fatalf("expected empty plan, got %v", err)
	}
}
