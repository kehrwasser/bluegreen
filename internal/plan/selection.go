package plan

import (
	"fmt"
	"maps"
	"reflect"
	"sort"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/kehrwasser/bluegreen/internal/diff"
)

// SelectTarget retains the current definitions of every unselected service.
// The same effective target must be used for both rollout and recovery.
func SelectTarget(current, target *types.Project, services []string) (*types.Project, []string, error) {
	if len(services) == 0 {
		return target, nil, nil
	}
	changes := diff.Compare(current, target)
	if changes.ProjectNameChanged || hasChanges(changes.Networks) || hasChanges(changes.Volumes) ||
		hasChanges(changes.Configs) || hasChanges(changes.Secrets) {
		return nil, nil, fmt.Errorf("project name and shared resource changes are not supported with --service")
	}
	selected := map[string]bool{}
	effective := *current
	effective.Services = maps.Clone(current.Services)
	for _, name := range services {
		before, inCurrent := current.Services[name]
		after, inTarget := target.Services[name]
		if !inCurrent || !inTarget {
			return nil, nil, fmt.Errorf("selected service %q must exist in both Compose files", name)
		}
		if !reflect.DeepEqual(before.DependsOn, after.DependsOn) {
			return nil, nil, fmt.Errorf("dependency changes for selected service %q are not supported", name)
		}
		selected[name] = true
		effective.Services[name] = after
	}
	var skipped []string
	for _, group := range [][]string{changes.Services.Added, changes.Services.Removed, changes.Services.Modified} {
		for _, name := range group {
			if !selected[name] {
				skipped = append(skipped, name)
			}
		}
	}
	sort.Strings(skipped)
	return &effective, skipped, nil
}
