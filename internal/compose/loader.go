// Package compose loads normalized Compose projects without changing Docker state.
package compose

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
)

// Project retains the entire normalized document for subsequent deployment phases.
// Services provides convenient access without discarding unknown Compose fields.
type Project struct {
	Path     string
	Document json.RawMessage
	Services map[string]json.RawMessage
}

func (p Project) ServiceNames() []string {
	names := make([]string, 0, len(p.Services))
	for name := range p.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Pair contains the independently loaded old and new Compose projects.
type Pair struct {
	Old Project
	New Project
}

type runner func(ctx context.Context, path string) ([]byte, error)

// Load loads and validates a single local Compose file using Docker Compose v2.
func Load(ctx context.Context, path string) (Project, error) {
	return load(ctx, path, composeConfig)
}

// LoadPair loads both files independently. No pair is returned if either fails.
func LoadPair(ctx context.Context, oldPath, newPath string) (Pair, error) {
	return loadPair(ctx, oldPath, newPath, composeConfig)
}

func loadPair(ctx context.Context, oldPath, newPath string, run runner) (Pair, error) {
	old, err := load(ctx, oldPath, run)
	if err != nil {
		return Pair{}, fmt.Errorf("old compose: %w", err)
	}
	newProject, err := load(ctx, newPath, run)
	if err != nil {
		return Pair{}, fmt.Errorf("new compose: %w", err)
	}
	return Pair{Old: old, New: newProject}, nil
}

func load(ctx context.Context, path string, run runner) (Project, error) {
	if path == "" {
		return Project{}, fmt.Errorf("compose file path is required")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return Project{}, fmt.Errorf("resolve compose path %q: %w", path, err)
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return Project{}, fmt.Errorf("read compose file %q: %w", absolute, err)
	}
	if !info.Mode().IsRegular() {
		return Project{}, fmt.Errorf("compose file %q is not a regular file", absolute)
	}

	output, err := run(ctx, absolute)
	if err != nil {
		return Project{}, fmt.Errorf("validate compose file %q: %w", absolute, err)
	}

	var document struct {
		Services map[string]json.RawMessage `json:"services"`
	}
	if err := json.Unmarshal(output, &document); err != nil {
		return Project{}, fmt.Errorf("decode compose file %q: %w", absolute, err)
	}
	if len(document.Services) == 0 {
		return Project{}, fmt.Errorf("compose file %q contains no services", absolute)
	}
	return Project{Path: absolute, Document: output, Services: document.Services}, nil
}

func composeConfig(ctx context.Context, path string) ([]byte, error) {
	// All profiles are enabled so no services are omitted from the model.
	// Use the file's directory for relative paths and .env resolution.
	cmd := exec.CommandContext(ctx, "docker", "compose", "--project-directory", filepath.Dir(path),
		"--profile", "*", "--file", path, "config", "--format", "json")
	cmd.Dir = filepath.Dir(path)
	cmd.Stderr = os.Stderr
	return cmd.Output()
}
