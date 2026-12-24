package intermediate

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kehrwasser/bluegreen/internal/compose"
)

func TestGenerateThreeComposeStates(t *testing.T) {
	dir := t.TempDir()
	load := func(filename, version string) string {
		t.Helper()
		path := filepath.Join(dir, filename)
		content := "name: example\nservices:\n  frontend:\n    image: frontend:" + version + "\n    ports: ['8080:80']\n  backend:\n    image: backend:1\n"
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	current, err := compose.LoadProject(context.Background(), load("old.yml", "1"))
	if err != nil {
		t.Fatal(err)
	}
	target, err := compose.LoadProject(context.Background(), load("new.yml", "2"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := Generate(current, target, "frontend")
	if err != nil {
		t.Fatal(err)
	}
	if result.ExpansionProject.Services["frontend"].Image != "frontend:1" ||
		result.ExpansionProject.Services["frontend-green"].Image != "frontend:2" {
		t.Fatal("expansion must retain original and add target green")
	}
	if len(result.ExpansionProject.Services["frontend-green"].Ports) != 0 {
		t.Fatal("green must not bind original host ports")
	}
	if result.ConsolidationProject.Services["frontend"].Image != "frontend:2" ||
		result.ConsolidationProject.Services["frontend-green"].Image != "frontend:2" {
		t.Fatal("consolidation must contain both target versions")
	}
	if _, exists := result.ResultingProject.Services["frontend-green"]; exists {
		t.Fatal("result must not contain green")
	}
	if !reflect.DeepEqual(result.ResultingProject.Services, target.Services) {
		t.Fatal("resulting services must match target")
	}
	if current.Services["frontend"].Image != "frontend:1" || len(current.Services) != 2 || len(target.Services) != 2 {
		t.Fatal("inputs must remain unchanged")
	}
	if _, err := Generate(current, target, "missing"); err == nil {
		t.Fatal("missing service must be rejected")
	}
}
