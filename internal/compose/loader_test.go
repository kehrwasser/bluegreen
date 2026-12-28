package compose

import (
	"context"
	"os"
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
	t.Setenv("BLUEGREEN_TEST_TAG", "2")
	oldPath := fixture(t, dir, "old.yml", "services:\n  web:\n    image: nginx:1\n    ports: ['8080:80']\n")
	newPath := fixture(t, dir, "new.yml", "services:\n  web:\n    image: nginx:${BLUEGREEN_TEST_TAG}\n    ports: ['8080:80']\n  api:\n    image: nginx:3\n    profiles: ['optional']\n")
	pair, err := LoadPair(context.Background(), oldPath, newPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pair.Old.ServiceNames(), []string{"web"}) ||
		!reflect.DeepEqual(pair.New.ServiceNames(), []string{"api", "web"}) {
		t.Fatalf("unexpected service sets: %v, %v", pair.Old.ServiceNames(), pair.New.ServiceNames())
	}
	if pair.Old.Services["web"].Image != "nginx:1" || pair.New.Services["web"].Image != "nginx:2" {
		t.Fatal("old and new service images were not loaded independently")
	}
	ports := pair.New.Services["web"].Ports
	if len(ports) != 1 || ports[0].Target != 80 || ports[0].Published != "8080" {
		t.Fatalf("unexpected normalized ports: %+v", ports)
	}
	if !reflect.DeepEqual(pair.Old.ComposeFiles, []string{oldPath}) ||
		!reflect.DeepEqual(pair.New.ComposeFiles, []string{newPath}) {
		t.Fatalf("unexpected compose files: %v, %v", pair.Old.ComposeFiles, pair.New.ComposeFiles)
	}
}

func TestLoadResolvesLocalEnvironmentAndPaths(t *testing.T) {
	t.Setenv("COMPOSE_DISABLE_ENV_FILE", "false")
	t.Setenv("BLUEGREEN_TEST_OVERRIDE", "process")
	dir1, dir2 := t.TempDir(), t.TempDir()
	const content = "services:\n  web:\n    image: nginx:${BLUEGREEN_LOCAL_TAG:?required}\n    environment:\n      OVERRIDE: ${BLUEGREEN_TEST_OVERRIDE}\n    volumes: ['./data:/data']\n"
	fixture(t, dir1, ".env", "BLUEGREEN_LOCAL_TAG=old\nBLUEGREEN_TEST_OVERRIDE=file\n")
	fixture(t, dir2, ".env", "BLUEGREEN_LOCAL_TAG=new\nBLUEGREEN_TEST_OVERRIDE=file\n")
	oldPath := fixture(t, dir1, "compose.yml", content)
	newPath := fixture(t, dir2, "compose.yml", content)
	pair, err := LoadPair(context.Background(), oldPath, newPath)
	if err != nil {
		t.Fatal(err)
	}
	for i, project := range []struct {
		dir, tag string
	}{
		{dir1, "old"}, {dir2, "new"},
	} {
		p := pair.Old
		if i == 1 {
			p = pair.New
		}
		service := p.Services["web"]
		if service.Image != "nginx:"+project.tag || len(service.Volumes) != 1 ||
			service.Volumes[0].Source != filepath.Join(project.dir, "data") ||
			service.Environment["OVERRIDE"] == nil || *service.Environment["OVERRIDE"] != "process" {
			t.Fatalf("unexpected environment or bind mount for %s", project.tag)
		}
	}
}

func TestLoadFailures(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ name, path, message string }{
		{"missing", filepath.Join(dir, "missing.yml"), "read compose"},
		{"empty path", "", "path is required"},
		{"directory", dir, "not a regular file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := Load(context.Background(), tc.path)
			if p != nil || err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("expected %q, got %v", tc.message, err)
			}
		})
	}
	for _, tc := range []struct{ name, content string }{
		{"syntax", "services: ["},
		{"schema", "services:\n  web:\n    image: nginx\n    not_a_compose_property: true\n"},
		{"dependency", "services:\n  web:\n    image: nginx\n    depends_on: [missing]\n"},
		{"empty services", "services: {}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := fixture(t, dir, "invalid.yml", tc.content)
			if project, err := Load(context.Background(), path); project != nil || err == nil {
				t.Fatalf("expected validation failure, got %v", err)
			}
		})
	}
}

func TestLoadPairErrorsIdentifyInput(t *testing.T) {
	dir := t.TempDir()
	valid := fixture(t, dir, "valid.yml", "services:\n  web:\n    image: nginx\n")
	invalid := filepath.Join(dir, "missing.yml")
	for _, tc := range []struct{ old, newPath, want string }{
		{invalid, valid, "current compose:"},
		{valid, invalid, "target compose:"},
	} {
		pair, err := LoadPair(context.Background(), tc.old, tc.newPath)
		if err == nil || !strings.Contains(err.Error(), tc.want) || pair.Old != nil || pair.New != nil {
			t.Fatalf("expected empty pair and %q, got %v", tc.want, err)
		}
	}
}
