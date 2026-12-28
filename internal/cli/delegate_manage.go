package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/kehrwasser/bluegreen/internal/delegate"
	"github.com/kehrwasser/bluegreen/internal/recovery"
	"github.com/spf13/cobra"
)

func newDelegateListCommand() *cobra.Command {
	var project string
	var jsonOutput bool
	command := &cobra.Command{
		Use:   "list",
		Short: "List managed delegates and live Caddy routing",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			delegates, err := delegate.List(command.Context(), delegate.DockerRunner{}, project)
			if err != nil {
				return err
			}
			output := command.OutOrStdout()
			if jsonOutput {
				return json.NewEncoder(output).Encode(delegates)
			}
			if len(delegates) == 0 {
				fmt.Fprintln(output, "No managed delegates")
			}
			for _, proxy := range delegates {
				fmt.Fprintf(output, "%s | project %s | %s\n", proxy.ContainerName, proxy.Project, proxy.State)
				for _, route := range proxy.Routes {
					upstream := route.Upstream
					if upstream == "" {
						upstream = "Unknown (live routing unavailable)"
					}
					fmt.Fprintf(output, "  %s | http://127.0.0.1:%d -> %s\n  Network: %s | http://%s:%d\n",
						route.Service, route.ListenerPort, upstream, route.Network, proxy.ContainerName, route.NetworkPort)
				}
			}
			return nil
		},
	}
	command.Flags().StringVar(&project, "project", "", "Filter by Compose project")
	command.Flags().BoolVar(&jsonOutput, "json", false, "Output structured JSON")
	return command
}

func newDelegateDownCommand() *cobra.Command {
	var project, service string
	var redirected bool
	command := &cobra.Command{
		Use:   "down",
		Short: "Remove a managed delegate after redirecting the outer proxy",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if !redirected {
				return fmt.Errorf("redirect the outer proxy to the original services first, then use --confirm-proxy-redirected")
			}
			runner := delegate.DockerRunner{}
			delegates, err := delegate.List(command.Context(), runner, project)
			if err != nil {
				return err
			}
			if service != "" {
				var matching []delegate.Status
				for _, proxy := range delegates {
					for _, route := range proxy.Routes {
						if route.Service == service {
							matching = append(matching, proxy)
							break
						}
					}
				}
				delegates = matching
			}
			if len(delegates) != 1 {
				return fmt.Errorf("expected exactly one managed delegate; use --project and optionally --service to select it")
			}
			proxy := delegates[0]
			directory, err := os.UserConfigDir()
			if err != nil {
				return err
			}
			session, err := recovery.Open(filepath.Join(directory, "bluegreen", "deployments"), proxy.Project)
			if err != nil {
				return err
			}
			defer session.Close()
			pending, err := session.HasPending()
			if err != nil {
				return err
			}
			if pending {
				return fmt.Errorf("unfinished deployment: resume or roll back before removing the delegate")
			}
			if err := runner.Run(command.Context(), nil, "rm", "-fv", proxy.ID); err != nil {
				return err
			}
			fmt.Fprintf(command.OutOrStdout(), "Removed delegate %s; Compose services and network unchanged.\n", proxy.ContainerName)
			return nil
		},
	}
	command.Flags().StringVar(&project, "project", "", "Compose project (required if multiple delegates exist)")
	command.Flags().StringVar(&service, "service", "", "Select delegate serving this service; removes the whole delegate")
	command.Flags().BoolVar(&redirected, "confirm-proxy-redirected", false, "Confirm outer proxy no longer uses this delegate")
	return command
}
