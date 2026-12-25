package deployment

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/kehrwasser/bluegreen/internal/delegate"
	"github.com/kehrwasser/bluegreen/internal/plan"
)

type RouteSwitcher interface {
	SwitchRoute(context.Context, delegate.Route) error
}

type ServiceRoute struct {
	Delegate RouteSwitcher
	Port int
}

// DrainChecker must return nil only after all traffic to the instance has drained.
// A fixed sleep is not proof of draining.
type DrainChecker interface {
	WaitDrained(context.Context, string, string) error
}

type DockerRuntime struct {
	Runner delegate.Runner
	Routes map[string]ServiceRoute
	DrainChecker DrainChecker
	Timeout time.Duration
}

func (runtime DockerRuntime) Validate(deploymentPlan plan.Result) error {
	if len(deploymentPlan.Actions) == 0 {
		return nil
	}
	if runtime.Runner == nil || runtime.DrainChecker == nil || runtime.Timeout < time.Second {
		return fmt.Errorf("Docker runner, drain checker and positive timeout are required")
	}
	for _, action := range deploymentPlan.Actions {
		route, exists := runtime.Routes[action.Service]
		if !exists || route.Delegate == nil || route.Port < 1 || route.Port > 65535 {
			return fmt.Errorf("missing valid delegate route for %q", action.Service)
		}
		switch action.Kind {
		case plan.Expand, plan.Consolidate:
			if action.Project == nil {
				return fmt.Errorf("missing Compose state for %q", action.Instance)
			}
			service, exists := action.Project.Services[action.Instance]
			if !exists || service.HealthCheck == nil || service.HealthCheck.Disable ||
				len(service.HealthCheck.Test) == 0 || service.HealthCheck.Test[0] == "NONE" {
				return fmt.Errorf("explicit enabled healthcheck required for %q", action.Instance)
			}
			if _, err := action.Project.MarshalYAML(); err != nil {
				return fmt.Errorf("invalid Compose state: %w", err)
			}
		case plan.RemoveGreen:
			if action.Project == nil {
				return fmt.Errorf("missing resulting Compose state")
			}
		case plan.WaitReady, plan.SwitchTraffic, plan.Drain:
		default:
			return fmt.Errorf("unsupported action %q", action.Kind)
		}
	}
	return nil
}

func (runtime DockerRuntime) Execute(ctx context.Context, action plan.Action) error {
	ctx, cancel := context.WithTimeout(ctx, runtime.Timeout)
	defer cancel()
	switch action.Kind {
	case plan.Expand, plan.Consolidate:
		// Compose waits for health before returning. The separate WaitReady
		// action is therefore already satisfied by the preceding up command.
		return runtime.compose(ctx, action.Project, "up", "--detach", "--no-deps",
			"--wait", "--wait-timeout", strconv.Itoa(int(runtime.Timeout/time.Second)),
			"--force-recreate", action.Instance)
	case plan.WaitReady:
		return nil
	case plan.SwitchTraffic:
		route := runtime.Routes[action.Service]
		return route.Delegate.SwitchRoute(ctx, delegate.Route{Service: action.Instance, Port: route.Port})
	case plan.Drain:
		return runtime.DrainChecker.WaitDrained(ctx, action.Service, action.Instance)
	case plan.RemoveGreen:
		// The resulting project excludes green, so use a temporary definition
		// containing only its name to address the existing Compose container.
		greenService := types.ServiceConfig{Name: action.Instance}
		greenService.Image = "scratch"
		project := &types.Project{
			Name: action.Project.Name,
			WorkingDir: action.Project.WorkingDir,
			Services: types.Services{action.Instance: greenService},
		}
		return runtime.compose(ctx, project, "rm", "--stop", "--force", action.Instance)
	default:
		return fmt.Errorf("unsupported action %q", action.Kind)
	}
}

func (runtime DockerRuntime) compose(ctx context.Context, project *types.Project, args ...string) error {
	content, err := project.MarshalYAML()
	if err != nil {
		return err
	}
	// Resolved Compose files can contain secrets. Use a private temporary file
	// and remove it after the command, without logging its contents.
	file, err := os.CreateTemp("", "bluegreen-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(content); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	command := []string{"compose", "--project-name", project.Name, "--project-directory", project.WorkingDir, "--file", file.Name()}
	return runtime.Runner.Run(ctx, nil, append(command, args...)...)
}

// CommandDrainChecker invokes an operator-provided executable. It receives
// logical service and instance as separate arguments and must verify draining.
type CommandDrainChecker struct {
	Executable string
}

func (checker CommandDrainChecker) WaitDrained(ctx context.Context, service, instance string) error {
	if checker.Executable == "" {
		return fmt.Errorf("drain checker executable is required")
	}
	if err := exec.CommandContext(ctx, checker.Executable, service, instance).Run(); err != nil {
		return fmt.Errorf("drain check failed for %q: %w", instance, err)
	}
	return nil
}
