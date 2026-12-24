// Package plan generates deployment actions without executing them.
package plan

import (
	"fmt"
	"reflect"
	"sort"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/kehrwasser/bluegreen/internal/diff"
	"github.com/kehrwasser/bluegreen/internal/intermediate"
)

type ActionKind string

const (
	Expand ActionKind = "expand"
	WaitReady ActionKind = "wait-ready"
	SwitchTraffic ActionKind = "switch-traffic"
	Drain ActionKind = "drain"
	Consolidate ActionKind = "consolidate"
	RemoveGreen ActionKind = "remove-green"
)

// Action identifies the logical service and the instance affected by the action.
// Project is set only for Compose state transitions.
type Action struct {
	Kind ActionKind
	Service string
	Instance string
	Project *types.Project
}

type Result struct {
	ServiceOrder []string
	Actions []Action
	ResultingProject *types.Project
}

func Generate(current, target *types.Project) (Result, error) {
	if current == nil || target == nil {
		return Result{}, fmt.Errorf("current and target projects are required")
	}
	changes := diff.Compare(current, target)
	if len(changes.Services.Added) != 0 || len(changes.Services.Removed) != 0 {
		return Result{}, fmt.Errorf("adding or removing services is not supported")
	}
	if changes.ProjectNameChanged || hasChanges(changes.Networks) ||
		hasChanges(changes.Volumes) || hasChanges(changes.Configs) || hasChanges(changes.Secrets) {
		return Result{}, fmt.Errorf("project name and shared resource changes are not supported")
	}
	order, err := serviceOrder(target, changes.Services.Modified)
	if err != nil {
		return Result{}, err
	}
	result := Result{ServiceOrder: order, Actions: []Action{}, ResultingProject: current}
	for _, service := range order {
		states, err := intermediate.Generate(result.ResultingProject, target, service)
		if err != nil {
			return Result{}, fmt.Errorf("plan service %q: %w", service, err)
		}
		green := service + "-green"
		result.Actions = append(result.Actions,
			Action{Kind: Expand, Service: service, Instance: green, Project: states.ExpansionProject},
			Action{Kind: WaitReady, Service: service, Instance: green},
			Action{Kind: SwitchTraffic, Service: service, Instance: green},
			Action{Kind: Drain, Service: service, Instance: service},
			Action{Kind: Consolidate, Service: service, Instance: service, Project: states.ConsolidationProject},
			Action{Kind: WaitReady, Service: service, Instance: service},
			Action{Kind: SwitchTraffic, Service: service, Instance: service},
			Action{Kind: Drain, Service: service, Instance: green},
			Action{Kind: RemoveGreen, Service: service, Instance: green, Project: states.ResultingProject},
		)
		result.ResultingProject = states.ResultingProject
	}
	if !reflect.DeepEqual(result.ResultingProject.Services, target.Services) {
		return Result{}, fmt.Errorf("planned services do not match target")
	}
	return result, nil
}

func hasChanges(changes diff.Changes) bool {
	return len(changes.Added)+len(changes.Removed)+len(changes.Modified) != 0
}

// serviceOrder traverses dependencies, including unchanged intermediary services.
func serviceOrder(target *types.Project, modified []string) ([]string, error) {
	changed := map[string]bool{}
	for _, name := range modified {
		changed[name] = true
	}
	visiting := map[string]bool{}
	visited := map[string]bool{}
	order := []string{}
	var visit func(string) error
	visit = func(name string) error {
		if visiting[name] {
			return fmt.Errorf("cyclic dependency involving %q", name)
		}
		if visited[name] {
			return nil
		}
		service, exists := target.Services[name]
		if !exists {
			return fmt.Errorf("missing dependency %q", name)
		}
		visiting[name] = true
		dependencies := make([]string, 0, len(service.DependsOn))
		for dependency := range service.DependsOn {
			dependencies = append(dependencies, dependency)
		}
		sort.Strings(dependencies)
		for _, dependency := range dependencies {
			if err := visit(dependency); err != nil {
				return err
			}
		}
		delete(visiting, name)
		visited[name] = true
		if changed[name] {
			order = append(order, name)
		}
		return nil
	}
	names := append([]string(nil), modified...)
	sort.Strings(names)
	for _, name := range names {
		if err := visit(name); err != nil {
			return nil, err
		}
	}
	return order, nil
}
