package cli

import (
	"context"
	"fmt"

	"github.com/kehrwasser/bluegreen/internal/compose"

	"github.com/spf13/cobra"
)

type composePaths struct {
	current string
	target  string
	old     string
	new     string
}

func (paths *composePaths) bind(command *cobra.Command) {
	command.Flags().StringVar(&paths.current, "current", "", "Current Compose file")
	command.Flags().StringVar(&paths.target, "target", "", "Target Compose file")
	command.Flags().StringVar(&paths.old, "old", "", "Deprecated alias for --current")
	command.Flags().StringVar(&paths.new, "new", "", "Deprecated alias for --target")
}

func (paths *composePaths) validate(ctx context.Context) error {
	if paths.current != "" && paths.old != "" && paths.current != paths.old ||
		paths.target != "" && paths.new != "" && paths.target != paths.new {
		return fmt.Errorf("conflicting current or target Compose paths")
	}
	if paths.current == "" {
		paths.current = paths.old
	}
	if paths.target == "" {
		paths.target = paths.new
	}
	if paths.target == "" {
		return fmt.Errorf("--target is required")
	}
	if paths.current == "" {
		project, err := compose.DiscoverProject(ctx, "")
		if err != nil {
			return err
		}
		if len(project.ComposeFiles) != 1 {
			return fmt.Errorf("apply requires one current Compose source file; specify --current with a consolidated file")
		}
		paths.current = project.ComposeFiles[0]
	}
	return nil
}
