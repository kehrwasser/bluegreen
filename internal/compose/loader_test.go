package compose

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, directory, name, content string) string {
	t.Helper()
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadPair(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("BLUEGREEN_TEST_TAG", "2")
	currentComposePath := writeTestFile(t, directory, "old.yml", "services:\n  web:\n    image: nginx:1\n    ports: ['8080:80']\n")
	targetComposePath := writeTestFile(t, directory, "new.yml", "services:\n  web:\n    image: nginx:${BLUEGREEN_TEST_TAG}\n    ports: ['8080:80']\n  api:\n    image: nginx:3\n    profiles: ['optional']\n")
	deploymentProjects, err := LoadDeploymentProjects(context.Background(), currentComposePath, targetComposePath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(deploymentProjects.Current.ServiceNames(), []string{"web"}) ||
		!reflect.DeepEqual(deploymentProjects.Target.ServiceNames(), []string{"api", "web"}) {
		t.Fatalf("unexpected service sets: %v, %v", deploymentProjects.Current.ServiceNames(), deploymentProjects.Target.ServiceNames())
	}
	if deploymentProjects.Current.Services["web"].Image != "nginx:1" || deploymentProjects.Target.Services["web"].Image != "nginx:2" {
		t.Fatal("old and new service images were not loaded independently")
	}
	ports := deploymentProjects.Target.Services["web"].Ports
	if len(ports) != 1 || ports[0].Target != 80 || ports[0].Published != "8080" {
		t.Fatalf("unexpected normalized ports: %+v", ports)
	}
	if !reflect.DeepEqual(deploymentProjects.Current.ComposeFiles, []string{currentComposePath}) ||
		!reflect.DeepEqual(deploymentProjects.Target.ComposeFiles, []string{targetComposePath}) {
		t.Fatalf("unexpected compose files: %v, %v", deploymentProjects.Current.ComposeFiles, deploymentProjects.Target.ComposeFiles)
	}
}

func TestLoadResolvesLocalEnvironmentAndPaths(t *testing.T) {
	t.Setenv("COMPOSE_DISABLE_ENV_FILE", "false")
	t.Setenv("BLUEGREEN_TEST_OVERRIDE", "process")
	currentProjectDirectory, targetProjectDirectory := t.TempDir(), t.TempDir()
	const content = "services:\n  web:\n    image: nginx:${BLUEGREEN_LOCAL_TAG:?required}\n    environment:\n      OVERRIDE: ${BLUEGREEN_TEST_OVERRIDE}\n    volumes: ['./data:/data']\n"
	writeTestFile(t, currentProjectDirectory, ".env", "BLUEGREEN_LOCAL_TAG=old\nBLUEGREEN_TEST_OVERRIDE=file\n")
	writeTestFile(t, targetProjectDirectory, ".env", "BLUEGREEN_LOCAL_TAG=new\nBLUEGREEN_TEST_OVERRIDE=file\n")
	currentComposePath := writeTestFile(t, currentProjectDirectory, "compose.yml", content)
	targetComposePath := writeTestFile(t, targetProjectDirectory, "compose.yml", content)
	deploymentProjects, err := LoadDeploymentProjects(context.Background(), currentComposePath, targetComposePath)
	if err != nil {
		t.Fatal(err)
	}
	for i, project := range []struct {
		directory, tag string
	}{
		{currentProjectDirectory, "old"}, {targetProjectDirectory, "new"},
	} {
		composeProject := deploymentProjects.Current
		if i == 1 {
			composeProject = deploymentProjects.Target
		}
		service := composeProject.Services["web"]
		if service.Image != "nginx:"+project.tag || len(service.Volumes) != 1 ||
			service.Volumes[0].Source != filepath.Join(project.directory, "data") ||
			service.Environment["OVERRIDE"] == nil || *service.Environment["OVERRIDE"] != "process" {
			t.Fatalf("unexpected environment or bind mount for %s", project.tag)
		}
	}
}

func TestLoadFailures(t *testing.T) {
	directory := t.TempDir()
	for _, testCase := range []struct{ name, path, message string }{
		{"missing", filepath.Join(directory, "missing.yml"), "read compose"},
		{"empty path", "", "path is required"},
		{"directory", directory, "not a regular file"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			composeProject, err := LoadProject(context.Background(), testCase.path)
			if composeProject != nil || err == nil || !strings.Contains(err.Error(), testCase.message) {
				t.Fatalf("expected %q, got %v", testCase.message, err)
			}
		})
	}
	for _, testCase := range []struct{ name, content string }{
		{"syntax", "services: ["},
		{"schema", "services:\n  web:\n    image: nginx\n    not_a_compose_property: true\n"},
		{"dependency", "services:\n  web:\n    image: nginx\n    depends_on: [missing]\n"},
		{"empty services", "services: {}\n"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			path := writeTestFile(t, directory, "invalid.yml", testCase.content)
			if project, err := LoadProject(context.Background(), path); project != nil || err == nil {
				t.Fatalf("expected validation failure, got %v", err)
			}
		})
	}
}

func TestLoadPairErrorsIdentifyInput(t *testing.T) {
	directory := t.TempDir()
	valid := writeTestFile(t, directory, "valid.yml", "services:\n  web:\n    image: nginx\n")
	invalid := filepath.Join(directory, "missing.yml")
	for _, testCase := range []struct{ old, targetComposePath, expectedError string }{
		{invalid, valid, "current compose:"},
		{valid, invalid, "target compose:"},
	} {
		deploymentProjects, err := LoadDeploymentProjects(context.Background(), testCase.old, testCase.targetComposePath)
		if err == nil || !strings.Contains(err.Error(), testCase.expectedError) || deploymentProjects.Current != nil || deploymentProjects.Target != nil {
			t.Fatalf("expected empty deploymentProjects and %q, got %v", testCase.expectedError, err)
		}
	}
}
