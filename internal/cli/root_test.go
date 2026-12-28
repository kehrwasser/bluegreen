package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestComposeFile(t *testing.T, directory, fileName, content string) string {
	t.Helper()
	composePath := filepath.Join(directory, fileName)
	if err := os.WriteFile(composePath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return composePath
}

func TestPlanReportsServiceChangesWithoutSecrets(t *testing.T) {
	directory := t.TempDir()
	currentComposePath := writeTestComposeFile(t, directory, "old.yml", "services:\n  web:\n    image: nginx:1\n  removed:\n    image: redis\n  stable:\n    image: redis\n")
	targetComposePath := writeTestComposeFile(t, directory, "new.yml", "services:\n  web:\n    image: nginx:2\n    environment:\n      SECRET: never-print\n  added:\n    image: redis\n  stable:\n    image: redis\n")
	var output, errorOutput bytes.Buffer
	err := Run(context.Background(), []string{"plan", "--current", currentComposePath, "--target", targetComposePath}, &output, &errorOutput)
	if err != nil {
		t.Fatal(err)
	}
	for _, expectedLine := range []string{"Added (1): [added]", "Removed (1): [removed]", "Modified (1): [web]", "Unchanged (1): [stable]"} {
		if !strings.Contains(output.String(), expectedLine) {
			t.Errorf("missing %q in %s", expectedLine, output.String())
		}
	}
	if strings.Contains(output.String(), "never-print") {
		t.Fatal("output contains a secret")
	}
}

func TestPlanRejectsInvalidArguments(t *testing.T) {
	for _, arguments := range [][]string{
		{"plan", "--current", "old.yml"},
		{"plan", "--current=", "--target=new.yml"},
		{"plan", "--current=old.yml", "--target=new.yml", "extra"},
		{"plan", "--current=old.yml", "--target=new.yml", "--unknown"},
	} {
		var output bytes.Buffer
		if err := Run(context.Background(), arguments, &output, &output); err == nil {
			t.Errorf("expected usage error for %v", arguments)
		}
	}
}

func TestPlanPropagatesLoadError(t *testing.T) {
	directory := t.TempDir()
	currentComposePath := writeTestComposeFile(t, directory, "old.yml", "services:\n  web:\n    image: nginx\n")
	var output, errorOutput bytes.Buffer
	err := Run(context.Background(), []string{"plan", "--current", currentComposePath, "--target", filepath.Join(directory, "missing.yml")}, &output, &errorOutput)
	if err == nil || !strings.Contains(err.Error(), "target compose:") {
		t.Fatalf("expected target load error, got %v", err)
	}
	if output.Len() != 0 {
		t.Fatal("unexpected output after load failure")
	}
}
