package deployment

import (
	"context"
	"fmt"
	"io"
	"os"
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
	Port     int
}

type DockerRuntime struct {
	Runner delegate.Runner
	Routes map[string]ServiceRoute

	Timeout              time.Duration
	AcceptNoHealthchecks bool
	Warnings             io.Writer
}

func (runtime DockerRuntime) Validate(deploymentPlan plan.Result) error {
	if len(deploymentPlan.Actions) == 0 {
		return nil
	}
	if runtime.Runner == nil || runtime.Timeout < time.Second {
		return fmt.Errorf("Docker runner and positive timeout are required")
	}
	warned := map[string]bool{}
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
			if !exists {
				return fmt.Errorf("missing Compose service %q", action.Instance)
			}
			if !HasHealthcheck(service) {
				if !runtime.AcceptNoHealthchecks {
					return fmt.Errorf("service %q has no explicit enabled healthcheck; define one or use --accept-no-healthchecks", action.Service)
				}
				if !warned[action.Service] && runtime.Warnings != nil {
					fmt.Fprintf(runtime.Warnings, "Warning: %s has no explicit enabled healthcheck; Compose readiness may only mean running.\n", action.Service)
					warned[action.Service] = true
				}
			}
			if _, err := action.Project.MarshalYAML(); err != nil {
				return fmt.Errorf("invalid Compose state: %w", err)
			}
		case plan.RemoveGreen:
			if action.Project == nil {
				return fmt.Errorf("missing resulting Compose state")
			}
		case plan.SwitchTraffic:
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
		// Compose owns readiness and graceful shutdown.
		return runtime.compose(ctx, action.Project, "up", "--detach", "--no-deps",
			"--wait", action.Instance)
	case plan.SwitchTraffic:
		route := runtime.Routes[action.Service]
		return route.Delegate.SwitchRoute(ctx, delegate.Route{Service: action.Instance, Port: route.Port})
	case plan.RemoveGreen:
		// Use the actual green definition, preserving its stop configuration.
		if err := runtime.compose(ctx, action.Project, "stop", action.Instance); err != nil {
			return err
		}
		return runtime.compose(ctx, action.Project, "rm", "--force", action.Instance)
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
	err = runtime.Runner.Run(ctx, nil, append(command, args...)...)
	if err != nil && ctx.Err() != nil {
		return fmt.Errorf("compose %s interrupted (%w): %v", args[0], ctx.Err(), err)
	}
	return err
}

func HasHealthcheck(service types.ServiceConfig) bool {
	check := service.HealthCheck
	return check != nil && !check.Disable && len(check.Test) > 0 && check.Test[0] != "NONE"
}
