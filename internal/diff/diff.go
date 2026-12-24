// Package diff compares normalized Compose definitions without Docker or filesystem access.
package diff

import (
	"reflect"
	"sort"

	"github.com/compose-spec/compose-go/v2/types"
)

// Changes classifies named definitions.
type Changes struct {
	Added []string `json:"added"`
	Removed []string `json:"removed"`
	Modified []string `json:"modified"`
	Unchanged []string `json:"unchanged"`
}

type Result struct {
	Services Changes `json:"services"`
	Networks Changes `json:"networks"`
	Volumes Changes `json:"volumes"`
	Configs Changes `json:"configs"`
	Secrets Changes `json:"secrets"`
	ProjectNameChanged bool `json:"projectNameChanged"`
}

// Compare reports definition changes, including shared resources independently.
// It cannot establish whether mutable external inputs have changed since deployment.
func Compare(currentProject, targetProject *types.Project) Result {
	return Result{
		Services: compareDefinitions(currentProject.Services, targetProject.Services),
		Networks: compareDefinitions(currentProject.Networks, targetProject.Networks),
		Volumes: compareDefinitions(currentProject.Volumes, targetProject.Volumes),
		Configs: compareDefinitions(currentProject.Configs, targetProject.Configs),
		Secrets: compareDefinitions(currentProject.Secrets, targetProject.Secrets),
		ProjectNameChanged: currentProject.Name != targetProject.Name,
	}
}

func compareDefinitions[Definition any](currentDefinitions, targetDefinitions map[string]Definition) Changes {
	changes := Changes{Added: []string{}, Removed: []string{}, Modified: []string{}, Unchanged: []string{}}
	for name, currentDefinition := range currentDefinitions {
		targetDefinition, existsInTarget := targetDefinitions[name]
		switch {
		case !existsInTarget:
			changes.Removed = append(changes.Removed, name)
		case !reflect.DeepEqual(currentDefinition, targetDefinition):
			changes.Modified = append(changes.Modified, name)
		default:
			changes.Unchanged = append(changes.Unchanged, name)
		}
	}
	for name := range targetDefinitions {
		if _, existsInCurrent := currentDefinitions[name]; !existsInCurrent {
			changes.Added = append(changes.Added, name)
		}
	}
	sort.Strings(changes.Added)
	sort.Strings(changes.Removed)
	sort.Strings(changes.Modified)
	sort.Strings(changes.Unchanged)
	return changes
}
