// Package cli handles command-line arguments and presentation.
package cli

import (
 "context"
 "fmt"
 "io"

 "github.com/kehrwasser/bluegreen/internal/compose"
 "github.com/spf13/cobra"
)

func Run(ctx context.Context, arguments []string, output, errorOutput io.Writer) error {
 rootCommand := &cobra.Command{
  Use: "bluegreen",
  Short: "Plan blue/green deployments for Docker Compose",
  SilenceErrors: true,
  SilenceUsage: true,
 }
 rootCommand.SetArgs(arguments)
 rootCommand.SetOut(output)
 rootCommand.SetErr(errorOutput)
 rootCommand.AddCommand(newPlanCommand())
 return rootCommand.ExecuteContext(ctx)
}

func newPlanCommand() *cobra.Command {
 var currentComposePath, targetComposePath string
 planCommand := &cobra.Command{
  Use: "plan",
  Short: "Compare current and target Compose service definitions",
  Args: cobra.NoArgs,
  RunE: func(command *cobra.Command, _ []string) error {
   return executePlanCommand(command.Context(), command.OutOrStdout(), currentComposePath, targetComposePath)
  },
 }
 planCommand.Flags().StringVar(&currentComposePath, "old", "", "Path to the current Compose file")
 planCommand.Flags().StringVar(&targetComposePath, "new", "", "Path to the target Compose file")
 _ = planCommand.MarkFlagRequired("old")
 _ = planCommand.MarkFlagRequired("new")
 return planCommand
}

func executePlanCommand(ctx context.Context, output io.Writer, currentComposePath, targetComposePath string) error {
 if currentComposePath == "" || targetComposePath == "" {
  return fmt.Errorf("--old and --new must be non-empty paths")
 }
 deploymentProjects, err := compose.LoadDeploymentProjects(ctx, currentComposePath, targetComposePath)
 if err != nil { return err }
 serviceChanges := compose.Diff(deploymentProjects.Current, deploymentProjects.Target)
 return printServiceChanges(output, serviceChanges)
}

func printServiceChanges(output io.Writer, serviceChanges compose.ServiceChanges) error {
 _, err := fmt.Fprintf(output, "Added (%d): %v\nRemoved (%d): %v\nModified (%d): %v\nUnchanged (%d): %v\n",
  len(serviceChanges.Added), serviceChanges.Added,
  len(serviceChanges.Removed), serviceChanges.Removed,
  len(serviceChanges.Modified), serviceChanges.Modified,
  len(serviceChanges.Unchanged), serviceChanges.Unchanged)
 return err
}
