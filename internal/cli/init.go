package cli

import (
	"fmt"

	"github.com/kehrwasser/bluegreen/internal/compose"
	"github.com/kehrwasser/bluegreen/internal/delegate"
	"github.com/kehrwasser/bluegreen/internal/recovery"
	"github.com/spf13/cobra"
)

func newInitCommand() *cobra.Command {
	var composeFile string
	var portOffset int
	command := &cobra.Command{
		Use:   "init",
		Short: "Initialize a Compose project and its delegate without updating existing services",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			ctx := command.Context()
			project, err := compose.DiscoverProject(ctx, composeFile)
			if err != nil {
				return err
			}
			directory, err := stateDirectory()
			if err != nil {
				return err
			}
			session, err := recovery.Open(directory, project.Name)
			if err != nil {
				return err
			}
			defer session.Close()
			pending, err := session.HasPending()
			if err != nil {
				return err
			}
			if pending {
				return fmt.Errorf("unfinished deployment: resume or roll back before initialization")
			}
			runner := delegate.DockerRunner{}
			exists, err := projectExists(ctx, runner, project.Name)
			if err != nil {
				return err
			}
			delegates, err := delegate.List(ctx, runner, project.Name)
			if err != nil {
				return err
			}
			if len(delegates) != 0 {
				if !exists {
					return fmt.Errorf("delegate exists without Compose project %q", project.Name)
				}
				if _, err := delegate.FindProjectDelegate(ctx, runner, project.Name); err != nil {
					return err
				}
				fmt.Fprintln(command.OutOrStdout(), "Already initialized")
				return nil
			}
			if !exists {
				if _, err := delegate.InitialProject(project, portOffset); err != nil {
					return err
				}
				args := []string{"compose", "--project-name", project.Name}
				for _, path := range project.ComposeFiles {
					args = append(args, "--file", path)
				}
				args = append(args, "up", "-d", "--wait")
				if err := runner.Run(ctx, nil, args...); err != nil {
					return err
				}
			}
			proxy, err := delegate.DiscoverProject(ctx, runner, project.WorkingDir, project.Name, portOffset)
			if err != nil {
				return err
			}
			if err := proxy.Start(ctx, runner); err != nil {
				return err
			}
			fmt.Fprintf(command.OutOrStdout(), "Initialized %s\n", project.Name)
			for _, route := range proxy.Routes {
				fmt.Fprintf(command.OutOrStdout(), "Delegate: http://127.0.0.1:%d -> %s:%d\n", route.ListenerPort, route.Service, route.UpstreamPort)
			}
			return nil
		},
	}
	command.Flags().StringVarP(&composeFile, "file", "f", "", "Compose file (default: automatic discovery)")
	command.Flags().IntVar(&portOffset, "port-offset", 10000, "Delegate listener offset")
	return command
}
