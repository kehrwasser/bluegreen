package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"github.com/kehrwasser/bluegreen/internal/recovery"
	"strconv"
	"strings"
	"time"

	"github.com/kehrwasser/bluegreen/internal/compose"
	"github.com/kehrwasser/bluegreen/internal/delegate"
	"github.com/kehrwasser/bluegreen/internal/deployment"
	"github.com/kehrwasser/bluegreen/internal/plan"
	"github.com/kehrwasser/bluegreen/internal/logging"
	"github.com/spf13/cobra"
)

func newApplyCommand() *cobra.Command {
	var oldPath, newPath string
	var routeSpecs []string
	var timeout time.Duration
	var confirmed, verbose, plain, resume, rollback bool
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
			if resume && rollback { return fmt.Errorf("--resume and --rollback are mutually exclusive") }
			if len(deploymentPlan.Actions) == 0 {
				_, err := fmt.Fprintln(command.OutOrStdout(), "No changes")
				return err
			}
			runner := delegate.DockerRunner{}
			if verbose {
				runner.Output = command.ErrOrStderr()
			}
			routes, err := parseRoutes(routeSpecs, runner)
			if err != nil {
				return err
			}
			runtime := deployment.DockerRuntime{
				Runner: runner, Routes: routes,

				Timeout: timeout,
			}
			reversePlan, err := plan.Generate(projects.Target, projects.Current)
			if err != nil { return err }
			sort.Strings(routeSpecs)
			fingerprint, err := recovery.Fingerprint(deploymentPlan, reversePlan, routeSpecs)
			if err != nil { return err }
			directory, err := os.UserConfigDir()
			if err != nil { return err }
			session, err := recovery.Open(filepath.Join(directory, "bluegreen", "deployments"), projects.Current.Name)
			if err != nil { return err }
			defer session.Close()
			mode := "apply"
			if resume { mode = "resume" }
			if rollback { mode = "rollback" }
			if err := session.Run(command.Context(), deploymentPlan, reversePlan, logging.New(runtime, command.OutOrStdout(), deploymentPlan.ServiceOrder, routeSpecs, verbose || plain), fingerprint, mode); err != nil {
				return err
			}
			_, err = fmt.Fprintln(command.OutOrStdout(), "Deployment completed")
			return err
		},
	}
	command.Flags().StringVar(&oldPath, "old", "", "Current Compose file")
	command.Flags().StringVar(&newPath, "new", "", "Target Compose file")
	command.Flags().StringArrayVar(&routeSpecs, "route", nil, "service=delegate-container,network,host-port,upstream-port (repeatable)")

	command.Flags().DurationVar(&timeout, "timeout", 2*time.Minute, "Timeout per action")
	command.Flags().BoolVar(&plain, "plain", false, "Print timestamped deployment events without animation")
	command.Flags().BoolVarP(&verbose, "verbose", "v", false, "Stream Docker command output")
	command.Flags().BoolVar(&resume, "resume", false, "Resume an unfinished deployment")
	command.Flags().BoolVar(&rollback, "rollback", false, "Restore original definitions (complete interrupted forward rollout first)")
	command.Flags().BoolVar(&confirmed, "yes", false, "Confirm deployment")
	for _, flag := range []string{"old", "new", "route"} {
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
	var verbose bool
	parent := &cobra.Command{Use: "delegate", Short: "Manage independent Caddy delegates"}
	up := &cobra.Command{
		Use: "up",
		Short: "Start a delegate with its initial route",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			runner := delegate.DockerRunner{}
			if verbose {
				runner.Output = command.ErrOrStderr()
			}
			proxy, err := delegate.New(config, runner)
			if err != nil {
				return err
			}
			output := command.OutOrStdout()
			fmt.Fprintln(output, logging.Colored(logging.SupportsColor(output), "36", "Starting delegate "+config.ContainerName))
			if err := proxy.Start(command.Context(), route); err != nil {
				fmt.Fprintln(output, logging.Colored(logging.SupportsColor(output), "31", "FAIL: delegate startup"))
				return err
			}
			_, err = fmt.Fprintln(output, logging.Colored(logging.SupportsColor(output), "32", fmt.Sprintf("OK: delegate started | http://127.0.0.1:%d -> %s:%d | network %s", config.HostPort, route.Service, route.Port, config.Network)))
			return err
		},
	}
	up.Flags().BoolVarP(&verbose, "verbose", "v", false, "Stream Docker command output")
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
