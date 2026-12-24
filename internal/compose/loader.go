// Package compose loads normalized Compose projects without changing Docker state.
package compose

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/types"
)

// Pair contains two independently loaded, typed Compose projects.
type Pair struct {
	Old *types.Project
	New *types.Project
}

// Load reads and validates a local Compose file using the reference library.
func Load(ctx context.Context, path string) (*types.Project, error) {
	if path == "" {
		return nil, fmt.Errorf("compose file path is required")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve compose path %q: %w", path, err)
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return nil, fmt.Errorf("read compose file %q: %w", absolute, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("compose file %q is not a regular file", absolute)
	}

	options, err := cli.NewProjectOptions(
		[]string{absolute},
		cli.WithWorkingDirectory(filepath.Dir(absolute)),
		cli.WithOsEnv,
		cli.WithEnvFiles(),
		cli.WithDotEnv,
		cli.WithProfiles([]string{"*"}),
		cli.WithResolvedPaths(true),
		cli.WithNormalization(true),
		cli.WithConsistency(true),
	)
	if err != nil {
		return nil, fmt.Errorf("configure compose file %q: %w", absolute, err)
	}
	project, err := options.LoadProject(ctx)
	if err != nil {
		return nil, fmt.Errorf("validate compose file %q: %w", absolute, err)
	}
	if len(project.Services) == 0 {
		return nil, fmt.Errorf("compose file %q contains no services", absolute)
	}
	return project, nil
}

// LoadPair loads both files independently. No pair is returned if either fails.
func LoadPair(ctx context.Context, oldPath, newPath string) (Pair, error) {
	old, err := Load(ctx, oldPath)
	if err != nil {
		return Pair{}, fmt.Errorf("old compose: %w", err)
	}
	newProject, err := Load(ctx, newPath)
	if err != nil {
		return Pair{}, fmt.Errorf("new compose: %w", err)
	}
	return Pair{Old: old, New: newProject}, nil
}
