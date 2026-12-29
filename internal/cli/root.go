// Package cli handles command-line arguments and presentation.
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/kehrwasser/bluegreen/internal/compose"
	"github.com/kehrwasser/bluegreen/internal/diff"
	"github.com/kehrwasser/bluegreen/internal/plan"
	"github.com/spf13/cobra"
)

func Run(ctx context.Context, arguments []string, output, errorOutput io.Writer) error {
	rootCommand := &cobra.Command{
		Use:           "bluegreen",
		Short:         "Plan blue/green deployments for Docker Compose",
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	rootCommand.SetArgs(arguments)
	rootCommand.SetOut(output)
	rootCommand.SetErr(errorOutput)
	rootCommand.AddCommand(newPlanCommand(), newApplyCommand(), newDelegateCommand())
	return rootCommand.ExecuteContext(ctx)
}

func newPlanCommand() *cobra.Command {
	var paths composePaths
	var services []string
	var jsonOutput bool
	planCommand := &cobra.Command{
		Use:   "plan",
		Short: "Compare current and target Compose service definitions",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if err := paths.validate(); err != nil {
				return err
			}
			return executePlanCommand(command.Context(), command.OutOrStdout(), paths.current, paths.target, jsonOutput, services)
		},
	}
	paths.bind(planCommand)
	planCommand.Flags().StringSliceVar(&services, "service", nil, "Plan only these services (repeatable)")
	planCommand.Flags().BoolVar(&jsonOutput, "json", false, "Output structured JSON")
	return planCommand
}

func executePlanCommand(ctx context.Context, output io.Writer, currentComposePath, targetComposePath string, jsonOutput bool, services []string) error {
	if currentComposePath == "" || targetComposePath == "" {
		return fmt.Errorf("--current and --target must be non-empty paths")
	}
	initial, err := currentMissing(currentComposePath)
	if err != nil {
		return err
	}
	if initial {
		if len(services) != 0 {
			return fmt.Errorf("initial deployment requires the full project")
		}
		target, err := compose.LoadProject(ctx, targetComposePath)
		if err != nil {
			return fmt.Errorf("target compose: %w", err)
		}
		if _, _, err := plan.GenerateInitial(target); err != nil {
			return err
		}
		result := diff.Compare(&types.Project{Name: target.Name}, target)
		if jsonOutput {
			return json.NewEncoder(output).Encode(struct {
				diff.Result
				Initial bool `json:"initial"`
			}{result, true})
		}
		fmt.Fprintln(output, "Initial deployment (Docker state will be checked by apply)")
		return printDiff(output, result)
	}
	deploymentProjects, err := compose.LoadDeploymentProjects(ctx, currentComposePath, targetComposePath)
	if err != nil {
		return err
	}
	target, skipped, err := plan.SelectTarget(deploymentProjects.Current, deploymentProjects.Target, services)
	if err != nil {
		return err
	}
	result := diff.Compare(deploymentProjects.Current, target)
	if jsonOutput {
		return json.NewEncoder(output).Encode(struct {
			diff.Result
			Skipped []string `json:"skipped,omitempty"`
		}{result, skipped})
	}
	if len(skipped) > 0 {
		fmt.Fprintf(output, "Skipped changes: %v\n", skipped)
	}
	return printDiff(output, result)
}

func printServiceChanges(output io.Writer, serviceChanges diff.Changes) error {
	_, err := fmt.Fprintf(output, "Added (%d): %v\nRemoved (%d): %v\nModified (%d): %v\nUnchanged (%d): %v\n",
		len(serviceChanges.Added), serviceChanges.Added,
		len(serviceChanges.Removed), serviceChanges.Removed,
		len(serviceChanges.Modified), serviceChanges.Modified,
		len(serviceChanges.Unchanged), serviceChanges.Unchanged)
	return err
}

func printDiff(output io.Writer, result diff.Result) error {
	if _, err := fmt.Fprintln(output, "Services"); err != nil {
		return err
	}
	if err := printServiceChanges(output, result.Services); err != nil {
		return err
	}
	for _, resource := range []struct {
		name    string
		changes diff.Changes
	}{
		{"Networks", result.Networks}, {"Volumes", result.Volumes}, {"Configs", result.Configs}, {"Secrets", result.Secrets},
	} {
		if len(resource.changes.Added)+len(resource.changes.Removed)+len(resource.changes.Modified) == 0 {
			continue
		}
		if _, err := fmt.Fprintf(output, "\n%s (shared resource changes)\n", resource.name); err != nil {
			return err
		}
		if err := printServiceChanges(output, resource.changes); err != nil {
			return err
		}
	}
	if result.ProjectNameChanged {
		if _, err := fmt.Fprintln(output, "\nWarning: Compose project name changed."); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintln(output, "\nDefinition comparison only. External file contents, running state and mutable image tags are not verified.")
	return err
}
