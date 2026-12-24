// Package cli handles command-line arguments and presentation.
package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/kehrwasser/bluegreen/internal/compose"
	"github.com/spf13/cobra"
)

type pairLoader func(context.Context, string, string) (compose.Pair, error)

func Run(ctx context.Context, args []string, out, errOut io.Writer) error {
	return run(ctx, args, out, errOut, compose.LoadPair)
}

func run(ctx context.Context, args []string, out, errOut io.Writer, load pairLoader) error {
	root := &cobra.Command{
		Use:           "bluegreen",
		Short:         "Plan blue/green deployments for Docker Compose",
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	root.SetArgs(args)
	root.SetOut(out)
	root.SetErr(errOut)
	root.AddCommand(newPlanCommand(load))
	return root.ExecuteContext(ctx)
}

func newPlanCommand(load pairLoader) *cobra.Command {
	var oldPath, newPath string
	cmd := &cobra.Command{
		Use:   "plan",
		Short: "Load and validate old and new Compose files",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if oldPath == "" || newPath == "" {
				return fmt.Errorf("--old and --new must be non-empty paths")
			}
			pair, err := load(cmd.Context(), oldPath, newPath)
			if err != nil {
				return err
			}
			// Do not print normalized Compose values, which may contain secrets.
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Old services (%d): %v\n", len(pair.Old.Services), pair.Old.ServiceNames())
			fmt.Fprintf(out, "New services (%d): %v\n", len(pair.New.Services), pair.New.ServiceNames())
			fmt.Fprintln(out, "Both Compose files loaded and validated. Deployment planning is not implemented yet.")
			return nil
		},
	}
	cmd.Flags().StringVar(&oldPath, "old", "", "Path to the old Compose file")
	cmd.Flags().StringVar(&newPath, "new", "", "Path to the new Compose file")
	_ = cmd.MarkFlagRequired("old")
	_ = cmd.MarkFlagRequired("new")
	return cmd
}
