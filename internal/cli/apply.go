package cli

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/kehrwasser/bluegreen/internal/compose"
	"github.com/kehrwasser/bluegreen/internal/delegate"
	"github.com/kehrwasser/bluegreen/internal/deployment"
	"github.com/kehrwasser/bluegreen/internal/plan"
	"github.com/spf13/cobra"
)

func newApplyCommand() *cobra.Command {
	var oldPath, newPath, drainExecutable string
	var routeSpecs []string
	var timeout time.Duration
	var confirmed bool
	command := &cobra.Command{
		Use: "apply",
		Short: "Execute a blue/green deployment using existing delegates",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if !confirmed {
				return fmt.Errorf("--yes is required to execute a deployment")
			}
			projects, err := compose.LoadDeploymentProjects(command.Context(), oldPath, newPath)
			if err != nil {
				return err
			}
			deploymentPlan, err := plan.Generate(projects.Current, projects.Target)
			if err != nil {
				return err
			}
			if len(deploymentPlan.Actions) == 0 {
				_, err := fmt.Fprintln(command.OutOrStdout(), "No changes")
				return err
			}
			executable, err := exec.LookPath(drainExecutable)
			if err != nil {
				return fmt.Errorf("drain checker: %w", err)
			}
			runner := delegate.DockerRunner{}
			routes, err := parseRoutes(routeSpecs, runner)
			if err != nil {
				return err
			}
			runtime := deployment.DockerRuntime{
				Runner: runner, Routes: routes,
				DrainChecker: deployment.CommandDrainChecker{Executable: executable},
				Timeout: timeout,
			}
			if err := deployment.Execute(command.Context(), deploymentPlan, runtime); err != nil {
				return err
			}
			_, err = fmt.Fprintln(command.OutOrStdout(), "Deployment completed")
			return err
		},
	}
	command.Flags().StringVar(&oldPath, "old", "", "Current Compose file")
	command.Flags().StringVar(&newPath, "new", "", "Target Compose file")
	command.Flags().StringArrayVar(&routeSpecs, "route", nil, "service=delegate-container,network,host-port,upstream-port (repeatable)")
	command.Flags().StringVar(&drainExecutable, "drain-checker", "", "Executable verifying that the old instance has drained")
	command.Flags().DurationVar(&timeout, "timeout", 2*time.Minute, "Timeout per action")
	command.Flags().BoolVar(&confirmed, "yes", false, "Confirm deployment")
	for _, flag := range []string{"old", "new", "route", "drain-checker"} {
		_ = command.MarkFlagRequired(flag)
	}
	return command
}

func parseRoutes(specs []string, runner delegate.Runner) (map[string]deployment.ServiceRoute, error) {
	routes := map[string]deployment.ServiceRoute{}
	containers := map[string]bool{}
	for _, spec := range specs {
		service, value, ok := strings.Cut(spec, "=")
		fields := strings.Split(value, ",")
		if !ok || service == "" || len(fields) != 4 {
			return nil, fmt.Errorf("invalid route: expected service=container,network,host-port,upstream-port")
		}
		hostPort, hostErr := strconv.Atoi(fields[2])
		upstreamPort, upstreamErr := strconv.Atoi(fields[3])
		if hostErr != nil || upstreamErr != nil || upstreamPort < 1 || upstreamPort > 65535 {
			return nil, fmt.Errorf("invalid route ports for %q", service)
		}
		if _, exists := routes[service]; exists || containers[fields[0]] {
			return nil, fmt.Errorf("each service requires a distinct delegate")
		}
		proxy, err := delegate.New(delegate.Config{ContainerName: fields[0], Network: fields[1], HostPort: hostPort}, runner)
		if err != nil {
			return nil, err
		}
		routes[service] = deployment.ServiceRoute{Delegate: proxy, Port: upstreamPort}
		containers[fields[0]] = true
	}
	return routes, nil
}

func newDelegateCommand() *cobra.Command {
	var config delegate.Config
	var route delegate.Route
	parent := &cobra.Command{Use: "delegate", Short: "Manage independent Caddy delegates"}
	up := &cobra.Command{
		Use: "up",
		Short: "Start a delegate with its initial route",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			proxy, err := delegate.New(config, delegate.DockerRunner{})
			if err != nil {
				return err
			}
			return proxy.Start(command.Context(), route)
		},
	}
	up.Flags().StringVar(&config.ContainerName, "name", "", "Delegate container name")
	up.Flags().StringVar(&config.Network, "network", "", "Existing Docker network")
	up.Flags().IntVar(&config.HostPort, "host-port", 0, "Local proxy port")
	up.Flags().StringVar(&route.Service, "service", "", "Initial upstream service")
	up.Flags().IntVar(&route.Port, "port", 0, "Upstream internal port")
	for _, flag := range []string{"name", "network", "host-port", "service", "port"} {
		_ = up.MarkFlagRequired(flag)
	}
	parent.AddCommand(up)
	return parent
}
