package intermediate

import (
	"fmt"
	"reflect"

	"github.com/compose-spec/compose-go/v2/types"
)

// Result contains the successive Compose states for one service update.
type Result struct {
	ExpansionProject     *types.Project
	ConsolidationProject *types.Project
	ResultingProject     *types.Project
}

// Generate transforms definitions only; it does not execute a deployment.
func Generate(current, target *types.Project, serviceName string) (Result, error) {
	if current == nil || target == nil {
		return Result{}, fmt.Errorf("current and target projects are required")
	}
	currentService, currentExists := current.Services[serviceName]
	targetService, targetExists := target.Services[serviceName]
	if !currentExists || !targetExists {
		return Result{}, fmt.Errorf("service %q must exist in both projects", serviceName)
	}
	greenName := serviceName + "-green"
	if _, exists := current.Services[greenName]; exists {
		return Result{}, fmt.Errorf("temporary service %q already exists", greenName)
	}
	if _, exists := target.Services[greenName]; exists {
		return Result{}, fmt.Errorf("temporary service %q conflicts with target", greenName)
	}
	// Reject resource changes until resource migration is supported.
	if current.Name != target.Name ||
		!reflect.DeepEqual(current.Networks, target.Networks) ||
		!reflect.DeepEqual(current.Volumes, target.Volumes) ||
		!reflect.DeepEqual(current.Configs, target.Configs) ||
		!reflect.DeepEqual(current.Secrets, target.Secrets) {
		return Result{}, fmt.Errorf("project name and shared resources must remain unchanged")
	}
	if currentService.NetworkMode != "" || targetService.NetworkMode != "" {
		return Result{}, fmt.Errorf("service %q uses unsupported network_mode", serviceName)
	}
	sharedNetwork := false
	for network := range currentService.Networks {
		if _, exists := targetService.Networks[network]; exists {
			sharedNetwork = true
		}
	}
	if !sharedNetwork {
		return Result{}, fmt.Errorf("service %q requires a shared network", serviceName)
	}

	expansion, err := copyProject(current)
	if err != nil {
		return Result{}, err
	}
	targetCopy, err := copyProject(target)
	if err != nil {
		return Result{}, err
	}
	green := targetCopy.Services[serviceName]
	green.Name = greenName
	green.ContainerName = ""
	green.Ports = nil
	for _, network := range green.Networks {
		if network != nil {
			network.Aliases = nil
			network.Ipv4Address = ""
			network.Ipv6Address = ""
			network.MacAddress = ""
		}
	}
	expansion.Services[greenName] = green

	consolidation, err := copyProject(expansion)
	if err != nil {
		return Result{}, err
	}
	targetCopy, err = copyProject(target)
	if err != nil {
		return Result{}, err
	}
	consolidation.Services[serviceName] = targetCopy.Services[serviceName]

	resulting, err := copyProject(consolidation)
	if err != nil {
		return Result{}, err
	}
	delete(resulting.Services, greenName)

	for _, project := range []*types.Project{expansion, consolidation, resulting} {
		if _, err := project.MarshalYAML(); err != nil {
			return Result{}, fmt.Errorf("serialize intermediate project: %w", err)
		}
	}
	return Result{expansion, consolidation, resulting}, nil
}

func copyProject(project *types.Project) (*types.Project, error) {
	return project.WithServicesTransform(func(_ string, service types.ServiceConfig) (types.ServiceConfig, error) {
		return service, nil
	})
}
