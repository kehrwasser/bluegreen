package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kehrwasser/bluegreen/internal/compose"
	"github.com/kehrwasser/bluegreen/internal/delegate"
	"github.com/kehrwasser/bluegreen/internal/deployment"
	"github.com/kehrwasser/bluegreen/internal/logging"
	"github.com/kehrwasser/bluegreen/internal/plan"
	"github.com/kehrwasser/bluegreen/internal/recovery"
	"github.com/spf13/cobra"
)

func newApplyCommand() *cobra.Command {
	var paths composePaths
	var services []string
	var routeSpecs []string
	var timeout time.Duration
	var resultPath string
	var initialPortOffset int
	var confirmed, verbose, plain, resume, rollback, acceptNoHealthchecks bool
	command := &cobra.Command{
		Use:   "apply",
		Short: "Execute a blue/green deployment using existing delegates",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if err := paths.validate(); err != nil {
				return err
			}
			if resume && rollback {
				return fmt.Errorf("--resume and --rollback are mutually exclusive")
			}
			mode := "apply"
			if resume {
				mode = "resume"
			}
			if rollback {
				mode = "rollback"
			}
			initial, err := currentMissing(paths.current)
			if err != nil {
				return err
			}
			targetProject, err := compose.LoadProject(command.Context(), paths.target)
			if err != nil {
				return fmt.Errorf("target compose: %w", err)
			}
			directory, err := stateDirectory()
			if err != nil {
				return err
			}
			session, err := recovery.Open(directory, targetProject.Name)
			if err != nil {
				return err
			}
			defer session.Close()
			runner := delegate.DockerRunner{}
			if verbose {
				runner.Output = command.ErrOrStderr()
			}
			if err := deploymentState(command.Context(), runner, session, targetProject.Name, initial, resume || rollback); err != nil {
				return err
			}
			if initial {
				if len(services) != 0 || len(routeSpecs) != 0 {
					return fmt.Errorf("initial deployment requires the full project and automatic delegate routes")
				}
				return applyInitial(command.Context(), command.OutOrStdout(), command.ErrOrStderr(), paths, targetProject, runner, session, mode, resultPath, timeout, initialPortOffset, acceptNoHealthchecks)
			}
			currentProject, err := compose.LoadProject(command.Context(), paths.current)
			if err != nil {
				return fmt.Errorf("current compose: %w", err)
			}
			projects := compose.DeploymentProjects{Current: currentProject, Target: targetProject}
			target, skipped, err := plan.SelectTarget(projects.Current, projects.Target, services)
			if err != nil {
				return err
			}
			projects.Target = target
			deploymentPlan, err := plan.Generate(projects.Current, projects.Target)
			if err != nil {
				return err
			}
			var publish func() error
			if !rollback {
				var cleanup func()
				publish, cleanup, err = compose.PrepareResult(command.Context(), paths.current, paths.target, resultPath, services, target)
				if err != nil {
					return err
				}
				defer cleanup()
			}
			if len(deploymentPlan.Actions) == 0 && (resume || rollback) {
				return fmt.Errorf("no selected changes for recovery")
			}
			if len(deploymentPlan.Actions) == 0 {
				if len(skipped) > 0 {
					fmt.Fprintf(command.OutOrStdout(), "Skipped changes: %v\n", skipped)
				}
				if publish != nil {
					if err := publish(); err != nil {
						return err
					}
				}
				_, err := fmt.Fprintln(command.OutOrStdout(), "No changes")
				return err
			}
			var routes map[string]deployment.ServiceRoute
			if len(routeSpecs) == 0 {
				project, err := delegate.FindProjectDelegate(command.Context(), runner, projects.Current.Name)
				if err != nil {
					return err
				}
				routes, routeSpecs, err = managedRoutes(project, runner, projects, deploymentPlan.ServiceOrder)
				if err != nil {
					return err
				}
			} else {
				routes, err = parseRoutes(routeSpecs, runner)
				if err != nil {
					return err
				}
			}
			runtime := deployment.DockerRuntime{
				Runner: runner, Routes: routes,

				Timeout: timeout, AcceptNoHealthchecks: acceptNoHealthchecks, Warnings: command.ErrOrStderr(),
			}
			reversePlan, err := plan.Generate(projects.Target, projects.Current)
			if err != nil {
				return err
			}
			sort.Strings(routeSpecs)
			fingerprint, err := recovery.Fingerprint(deploymentPlan, reversePlan, routeSpecs)
			if err != nil {
				return err
			}
			progress := logging.New(runtime, command.OutOrStdout(), deploymentPlan.ServiceOrder, routeSpecs, verbose || plain)
			progress.Configure(projects.Current, projects.Target, skipped, runner, verbose)
			if err := session.RunWithResult(command.Context(), deploymentPlan, reversePlan, progress, fingerprint, mode, publish); err != nil {
				return err
			}
			progress.Complete()
			return nil
		},
	}
	paths.bind(command)
	command.Flags().StringVar(&resultPath, "output", "", "Write resulting Compose file after success (never overwrite)")
	command.Flags().IntVar(&initialPortOffset, "port-offset", 10000, "Delegate listener offset for initial deployment")
	command.Flags().StringSliceVar(&services, "service", nil, "Deploy only these services (repeatable)")
	command.Flags().BoolVar(&acceptNoHealthchecks, "accept-no-healthchecks", false, "Allow services without an explicit enabled healthcheck")
	command.Flags().StringArrayVar(&routeSpecs, "route", nil, "service=delegate-container,network,host-port,upstream-port (repeatable)")

	command.Flags().DurationVar(&timeout, "timeout", 2*time.Minute, "Timeout per action")
	command.Flags().BoolVar(&plain, "plain", false, "Print timestamped deployment events without animation")
	command.Flags().BoolVarP(&verbose, "verbose", "v", false, "Stream Docker command output")
	command.Flags().BoolVar(&resume, "resume", false, "Resume an unfinished deployment")
	command.Flags().BoolVar(&rollback, "rollback", false, "Restore original definitions without completing failed rollout")
	command.Flags().BoolVar(&confirmed, "yes", false, "Confirm deployment")
	_ = command.Flags().MarkHidden("yes")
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
	var verbose, jsonOutput bool
	var projectName string
	var portOffset int
	parent := &cobra.Command{Use: "delegate", Short: "Manage independent Caddy delegates"}
	up := &cobra.Command{
		Use:   "up",
		Short: "Start one HTTP delegate for the running Compose project",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			runner := delegate.DockerRunner{}
			if verbose {
				runner.Output = command.ErrOrStderr()
			}
			if config.ContainerName == "" && config.Network == "" && config.HostPort == 0 && route.Service == "" && route.Port == 0 {
				directory, err := os.Getwd()
				if err != nil {
					return err
				}
				project, err := delegate.DiscoverProject(command.Context(), runner, directory, projectName, portOffset)
				if err != nil {
					return err
				}
				configDirectory, err := stateDirectory()
				if err != nil {
					return err
				}
				session, err := recovery.Open(configDirectory, project.Project)
				if err != nil {
					return err
				}
				defer session.Close()
				if pending, err := session.HasPending(); err != nil {
					return err
				} else if pending {
					return fmt.Errorf("unfinished deployment: resume or roll back before changing the delegate")
				}
				if err := project.Start(command.Context(), runner); err != nil {
					return err
				}
				output := command.OutOrStdout()
				if jsonOutput {
					return json.NewEncoder(output).Encode(project)
				}
				fmt.Fprintf(output, "Delegate: %s (project %s)\n", project.ContainerName, project.Project)
				for _, endpoint := range project.Routes {
					fmt.Fprintf(output, "  Published port %d -> %s:%d\n    Host proxy: http://127.0.0.1:%d\n    Network proxy: http://%s:%d (network %s)\n",
						endpoint.PublishedPort, endpoint.Service, endpoint.UpstreamPort,
						endpoint.ListenerPort, project.ContainerName, endpoint.ListenerPort, endpoint.Network)
				}
				fmt.Fprintln(output, "Point your existing reverse proxy at these HTTP endpoints before applying. Original ports are unchanged.")
				return nil
			}
			if command.Flags().Changed("port-offset") || jsonOutput {
				return fmt.Errorf("--port-offset and --json are only supported in automatic mode")
			}
			label, err := runner.Query(command.Context(), "network", "inspect", "--format", `{{index .Labels "com.docker.compose.project"}}`, config.Network)
			if err != nil {
				return fmt.Errorf("identify the Compose project for the manual delegate: %w", err)
			}
			networkProject := strings.TrimSpace(string(label))
			if networkProject == "<no value>" {
				networkProject = ""
			}
			if projectName == "" {
				projectName = networkProject
			} else if networkProject != "" && projectName != networkProject {
				return fmt.Errorf("--project does not match the Compose network owner %q", networkProject)
			}
			if projectName == "" {
				return fmt.Errorf("manual delegate on a non-Compose network requires --project for safe discovery and removal")
			}
			config.Project = projectName
			configDirectory, err := stateDirectory()
			if err != nil {
				return err
			}
			session, err := recovery.Open(configDirectory, config.Project)
			if err != nil {
				return err
			}
			defer session.Close()
			if pending, err := session.HasPending(); err != nil {
				return err
			} else if pending {
				return fmt.Errorf("unfinished deployment: resume or roll back before changing the delegate")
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
	up.Flags().StringVar(&projectName, "project", "", "Running Compose project (default: current directory)")
	up.Flags().IntVar(&portOffset, "port-offset", 10000, "Add this offset to each published port")
	up.Flags().BoolVar(&jsonOutput, "json", false, "Output managed endpoints as JSON")
	parent.AddCommand(up, newDelegateListCommand(), newDelegateDownCommand())
	return parent
}

func managedRoutes(project delegate.ProjectDelegate, runner delegate.QueryRunner, projects compose.DeploymentProjects, order []string) (map[string]deployment.ServiceRoute, []string, error) {
	routes := map[string]deployment.ServiceRoute{}
	var specs []string
	for _, service := range order {
		current := projects.Current.Services[service]
		target := projects.Target.Services[service]
		if !reflect.DeepEqual(current.Ports, target.Ports) || !reflect.DeepEqual(current.Networks, target.Networks) {
			return nil, nil, fmt.Errorf("managed delegate requires unchanged ports and networks for %s", service)
		}
		for _, endpoint := range project.Routes {
			if endpoint.Service != service {
				continue
			}
			matchingNetwork := false
			for key := range current.Networks {
				if projects.Current.Networks[key].Name == endpoint.Network {
					matchingNetwork = true
				}
			}
			matchingPort := false
			for _, port := range current.Ports {
				if int(port.Target) == endpoint.UpstreamPort && port.Published == strconv.Itoa(endpoint.PublishedPort) && (port.Protocol == "tcp" || port.Protocol == "") {
					matchingPort = true
				}
			}
			if !matchingNetwork || !matchingPort {
				return nil, nil, fmt.Errorf("delegate endpoint for %s does not match Compose ports/network; verify the delegate configuration", service)
			}
			routes[service] = deployment.ServiceRoute{
				Delegate: delegate.ProjectSwitcher{Project: project, Service: service, Runner: runner},
				Port:     endpoint.UpstreamPort,
			}
			specs = append(specs, fmt.Sprintf("%s=%s,%s,%d,%d", service, project.ContainerName, endpoint.Network, endpoint.ListenerPort, endpoint.UpstreamPort))
		}
		if _, exists := routes[service]; !exists {
			return nil, nil, fmt.Errorf("no delegated HTTP endpoint for modified service %s; configure an explicit route", service)
		}
		for _, port := range current.Ports {
			if port.Protocol != "" && port.Protocol != "tcp" {
				return nil, nil, fmt.Errorf("non-TCP published port on %s cannot be delegated by Caddy HTTP", service)
			}
			found := false
			for _, endpoint := range project.Routes {
				if endpoint.Service == service && endpoint.UpstreamPort == int(port.Target) && strconv.Itoa(endpoint.PublishedPort) == port.Published {
					found = true
				}
			}
			if !found {
				return nil, nil, fmt.Errorf("published port %s:%d on %s is not delegated", port.Published, port.Target, service)
			}
		}
	}
	return routes, specs, nil
}
