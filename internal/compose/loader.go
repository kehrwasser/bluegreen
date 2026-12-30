// Package compose loads normalized Compose projects without changing Docker state.
package compose

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	composecli "github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/types"
)

// DeploymentProjects contains the current and target Compose projects.
type DeploymentProjects struct {
	Current *types.Project
	Target  *types.Project
}

// LoadProject reads and validates a local Compose file.
func LoadProject(ctx context.Context, composePath string) (*types.Project, error) {
	absoluteComposePath, err := resolveComposePath(composePath)
	if err != nil {
		return nil, err
	}
	projectOptions, err := createProjectOptions(absoluteComposePath)
	if err != nil {
		return nil, err
	}
	return loadAndValidateProject(ctx, projectOptions, absoluteComposePath)
}

func resolveComposePath(composePath string) (string, error) {
	if composePath == "" {
		return "", fmt.Errorf("compose file path is required")
	}
	absoluteComposePath, err := filepath.Abs(composePath)
	if err != nil {
		return "", fmt.Errorf("resolve compose path %q: %w", composePath, err)
	}
	fileInfo, err := os.Stat(absoluteComposePath)
	if err != nil {
		return "", fmt.Errorf("read compose file %q: %w", absoluteComposePath, err)
	}
	if !fileInfo.Mode().IsRegular() {
		return "", fmt.Errorf("compose file %q is not a regular file", absoluteComposePath)
	}
	return absoluteComposePath, nil
}

func createProjectOptions(absoluteComposePath string) (*composecli.ProjectOptions, error) {
	projectOptions, err := composecli.NewProjectOptions(
		[]string{absoluteComposePath},
		composecli.WithWorkingDirectory(filepath.Dir(absoluteComposePath)),
		composecli.WithOsEnv,
		composecli.WithEnvFiles(),
		composecli.WithDotEnv,
		composecli.WithProfiles([]string{"*"}),
		composecli.WithResolvedPaths(true),
		composecli.WithNormalization(true),
		composecli.WithConsistency(true),
	)
	if err != nil {
		return nil, fmt.Errorf("configure compose file %q: %w", absoluteComposePath, err)
	}
	return projectOptions, nil
}

func loadAndValidateProject(ctx context.Context, projectOptions *composecli.ProjectOptions, absoluteComposePath string) (*types.Project, error) {
	composeProject, err := projectOptions.LoadProject(ctx)
	if err != nil {
		return nil, fmt.Errorf("validate compose file %q: %w", absoluteComposePath, err)
	}
	if len(composeProject.Services) == 0 {
		return nil, fmt.Errorf("compose file %q contains no services", absoluteComposePath)
	}
	return composeProject, nil
}

// LoadDeploymentProjects loads both files independently.
func LoadDeploymentProjects(ctx context.Context, currentComposePath, targetComposePath string) (DeploymentProjects, error) {
	currentProject, err := LoadProject(ctx, currentComposePath)
	if err != nil {
		return DeploymentProjects{}, fmt.Errorf("current compose: %w", err)
	}
	targetProject, err := LoadProject(ctx, targetComposePath)
	if err != nil {
		return DeploymentProjects{}, fmt.Errorf("target compose: %w", err)
	}
	return DeploymentProjects{Current: currentProject, Target: targetProject}, nil
}

// DiscoverProject uses Compose's own environment and default file discovery.
func DiscoverProject(ctx context.Context, path string) (*types.Project, error) {
	if path != "" {
		return LoadProject(ctx, path)
	}
	options, err := discoveryOptions()
	if err != nil {
		return nil, err
	}
	return loadAndValidateProject(ctx, options, "default Compose files")
}

// DiscoverFiles returns the Compose file paths selected by native discovery.
func DiscoverFiles() ([]string, error) {
	options, err := discoveryOptions()
	if err != nil {
		return nil, err
	}
	return options.ConfigPaths, nil
}

func discoveryOptions() (*composecli.ProjectOptions, error) {
	return composecli.NewProjectOptions(nil,
		composecli.WithOsEnv,
		composecli.WithEnvFiles(),
		composecli.WithDotEnv,
		composecli.WithConfigFileEnv,
		composecli.WithDefaultConfigPath,
		composecli.WithEnvFiles(),
		composecli.WithDotEnv,
		composecli.WithProfiles([]string{"*"}),
		composecli.WithResolvedPaths(true),
		composecli.WithNormalization(true),
		composecli.WithConsistency(true),
	)
}
