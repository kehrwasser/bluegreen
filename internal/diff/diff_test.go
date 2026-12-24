package diff

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/kehrwasser/bluegreen/internal/compose"
)

func loadTestProject(t *testing.T, directory, fileName, content string) *types.Project {
	t.Helper()
	composePath := filepath.Join(directory, fileName)
	if err := os.WriteFile(composePath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	project, err := compose.LoadProject(context.Background(), composePath)
	if err != nil {
		t.Fatal(err)
	}
	return project
}

func TestCompareClassifiesNormalizedServices(t *testing.T) {
	directory := t.TempDir()
	currentProject := loadTestProject(t, directory, "old.yml", "services:\n  z:\n    image: nginx:1\n  a:\n    image: nginx:1\n  removed:\n    image: redis\n  stable:\n    image: nginx\n    environment: [A=1, B=2]\n")
	targetProject := loadTestProject(t, directory, "new.yml", "services:\n  a:\n    image: nginx:2\n  z:\n    image: nginx:2\n  added:\n    image: redis\n  stable:\n    environment: {B: '2', A: '1'}\n    image: nginx\n")
	expectedChanges := Changes{Added: []string{"added"}, Removed: []string{"removed"}, Modified: []string{"a", "z"}, Unchanged: []string{"stable"}}
	if actualChanges := Compare(currentProject, targetProject).Services; !reflect.DeepEqual(actualChanges, expectedChanges) {
		t.Fatalf("expected %+v, got %+v", expectedChanges, actualChanges)
	}
}

func TestCompareReportsSharedResourceChanges(t *testing.T) {
	currentProject := &types.Project{
		Name: "current",
		Networks: types.Networks{"internal": {Driver: "bridge"}},
		Volumes: types.Volumes{"data": {Driver: "local"}},
		Configs: types.Configs{"settings": {}},
		Secrets: types.Secrets{"password": {}},
	}
	targetProject := &types.Project{
		Name: "target",
		Networks: types.Networks{"internal": {Driver: "overlay"}},
		Volumes: types.Volumes{"data": {Driver: "other"}},
		Configs: types.Configs{"replacement": {}},
		Secrets: types.Secrets{},
	}
	result := Compare(currentProject, targetProject)
	for _, testCase := range []struct {
		name string
		actual []string
		expected []string
	}{
		{"modified network", result.Networks.Modified, []string{"internal"}},
		{"modified volume", result.Volumes.Modified, []string{"data"}},
		{"added config", result.Configs.Added, []string{"replacement"}},
		{"removed config", result.Configs.Removed, []string{"settings"}},
		{"removed secret", result.Secrets.Removed, []string{"password"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if !reflect.DeepEqual(testCase.actual, testCase.expected) {
				t.Fatalf("expected %v, got %v", testCase.expected, testCase.actual)
			}
		})
	}
	if !result.ProjectNameChanged {
		t.Fatal("expected project name change")
	}
}
