package compose

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fixture(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadPair(t *testing.T) {
	dir := t.TempDir()
	old := fixture(t, dir, "old.yml", "services: {}")
	newPath := fixture(t, dir, "new.yml", "services: {}")
	var calls []string
	run := func(_ context.Context, path string) ([]byte, error) {
		calls = append(calls, path)
		if path == old {
			return []byte(`{"services":{"web":{"image":"web:1"}},"networks":{"default":{}}}`), nil
		}
		return []byte(`{"services":{"web":{"image":"web:2"},"api":{"image":"api:1"}}}`), nil
	}
	pair, err := loadPair(context.Background(), old, newPath, run)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []string{old, newPath}) {
		t.Fatalf("unexpected calls: %v", calls)
	}
	if pair.Old.Path != old || pair.New.Path != newPath {
		t.Fatal("source paths not retained")
	}
	if !reflect.DeepEqual(pair.New.ServiceNames(), []string{"api", "web"}) {
		t.Fatalf("unexpected names: %v", pair.New.ServiceNames())
	}
	if string(pair.Old.Services["web"]) != `{"image":"web:1"}` ||
		string(pair.New.Services["web"]) != `{"image":"web:2"}` ||
		!strings.Contains(string(pair.Old.Document), "networks") {
		t.Fatal("independent models or document fields not retained")
	}
}

func TestLoadFailures(t *testing.T) {
	dir := t.TempDir()
	path := fixture(t, dir, "compose.yml", "services: {}")
	for _, tc := range []struct {
		name, path, output, message string
		runErr                      error
	}{
		{name: "missing", path: filepath.Join(dir, "missing.yml"), message: "read compose"},
		{name: "empty path", message: "path is required"},
		{name: "directory", path: dir, message: "not a regular file"},
		{name: "compose error", path: path, runErr: errors.New("invalid YAML"), message: "invalid YAML"},
		{name: "malformed output", path: path, output: "{", message: "decode compose"},
		{name: "no services", path: path, output: `{"services":{}}`, message: "no services"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := load(context.Background(), tc.path, func(context.Context, string) ([]byte, error) {
				return []byte(tc.output), tc.runErr
			})
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("expected %q, got %v", tc.message, err)
			}
		})
	}
}

func TestLoadPairErrorsIdentifyInput(t *testing.T) {
	dir := t.TempDir()
	valid := fixture(t, dir, "valid.yml", "")
	invalid := filepath.Join(dir, "missing.yml")
	run := func(context.Context, string) ([]byte, error) {
		return []byte(`{"services":{"web":{}}}`), nil
	}
	for _, tc := range []struct{ old, newPath, want string }{
		{invalid, valid, "old compose:"},
		{valid, invalid, "new compose:"},
	} {
		pair, err := loadPair(context.Background(), tc.old, tc.newPath, run)
		if err == nil || !strings.Contains(err.Error(), tc.want) || pair.Old.Path != "" || pair.New.Path != "" {
			t.Fatalf("expected empty pair and %q, got %v", tc.want, err)
		}
	}
}

// Exercises real Compose normalization, including profiles and interpolation.
// It needs the Compose v2 CLI but does not require a running Docker daemon.
func TestLoadPairWithDockerCompose(t *testing.T) {
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("Docker Compose v2 not installed")
	}
	dir := t.TempDir()
	t.Setenv("BLUEGREEN_TEST_TAG", "2")
	old := fixture(t, dir, "old.yml", "services:\n  web:\n    image: nginx:1\n    ports: ['8080:80']\n")
	newPath := fixture(t, dir, "new.yml", "services:\n  web:\n    image: nginx:${BLUEGREEN_TEST_TAG}\n    ports: ['8080:80']\n  api:\n    image: nginx:3\n    profiles: ['optional']\n")
	pair, err := LoadPair(context.Background(), old, newPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pair.Old.ServiceNames(), []string{"web"}) ||
		!reflect.DeepEqual(pair.New.ServiceNames(), []string{"api", "web"}) {
		t.Fatalf("unexpected service sets: %v, %v", pair.Old.ServiceNames(), pair.New.ServiceNames())
	}
	var service struct {
		Image string `json:"image"`
		Ports []struct {
			Target    int    `json:"target"`
			Published string `json:"published"`
		} `json:"ports"`
	}
	if err := json.Unmarshal(pair.New.Services["web"], &service); err != nil {
		t.Fatal(err)
	}
	if service.Image != "nginx:2" || len(service.Ports) != 1 ||
		service.Ports[0].Target != 80 || service.Ports[0].Published != "8080" {
		t.Fatalf("unexpected normalized configuration: %+v", service)
	}
	for _, tc := range []struct{ name, content string }{
		{"syntax", "services: ["},
		{"schema", "services:\n  web:\n    image: nginx\n    not_a_compose_property: true\n"},
		{"dependency", "services:\n  web:\n    image: nginx\n    depends_on: [missing]\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invalid := fixture(t, dir, tc.name+".yml", tc.content)
			if _, err := LoadPair(context.Background(), old, invalid); err == nil || !strings.Contains(err.Error(), "new compose:") {
				t.Fatalf("expected validation failure, got %v", err)
			}
		})
	}
}
