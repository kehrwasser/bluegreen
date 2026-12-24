package compose

import (
 "reflect"
 "sort"

 "github.com/compose-spec/compose-go/v2/types"
)

// ServiceChanges classifies service definitions by name.
type ServiceChanges struct {
 Added []string
 Removed []string
 Modified []string
 Unchanged []string
}

// Diff compares normalized service definitions, without modifying either project.
func Diff(currentProject, targetProject *types.Project) ServiceChanges {
 changes := ServiceChanges{}
 for _, serviceName := range currentProject.ServiceNames() {
  currentService := currentProject.Services[serviceName]
  targetService, existsInTarget := targetProject.Services[serviceName]
  switch {
  case !existsInTarget:
   changes.Removed = append(changes.Removed, serviceName)
  case !reflect.DeepEqual(currentService, targetService):
   changes.Modified = append(changes.Modified, serviceName)
  default:
   changes.Unchanged = append(changes.Unchanged, serviceName)
  }
 }
 for _, serviceName := range targetProject.ServiceNames() {
  if _, existsInCurrent := currentProject.Services[serviceName]; !existsInCurrent {
   changes.Added = append(changes.Added, serviceName)
  }
 }
 sort.Strings(changes.Added)
 sort.Strings(changes.Removed)
 sort.Strings(changes.Modified)
 sort.Strings(changes.Unchanged)
 return changes
}
