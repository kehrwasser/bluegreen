package delegate

import (
 "context"
 "encoding/json"
 "fmt"
 "reflect"
 "strings"

 "github.com/compose-spec/compose-go/v2/types"
)

// InitialProject validates the routes before creating application containers.
func InitialProject(target *types.Project, offset int) (ProjectDelegate, error) {
 var containers []composeContainer
 for name, service := range target.Services {
  container := composeContainer{Project: target.Name, Service: name, Networks: map[string]json.RawMessage{}, Ports: map[string][]portBinding{}}
  for network := range service.Networks { container.Networks[target.Networks[network].Name] = nil }
  for _, port := range service.Ports {
   if port.Protocol != "" && port.Protocol != "tcp" { continue }
   if port.Published == "" { return ProjectDelegate{}, fmt.Errorf("initial delegate requires static published port on %s", name) }
   key := fmt.Sprintf("%d/tcp", port.Target)
   container.Ports[key] = append(container.Ports[key], portBinding{HostPort: port.Published})
  }
  if len(container.Ports) != 0 { containers = append(containers, container) }
 }
 if len(containers) == 0 { return ProjectDelegate{Project: target.Name}, nil }
 project, err := projectRoutes(containers, offset)
 if err != nil { return project, err }
 _, err = project.initialConfig()
 return project, err
}

// InitialStart is replay-safe: keep an existing, correctly labeled delegate
// rather than creating duplicate containers after an interrupted command.
func (project ProjectDelegate) InitialStart(ctx context.Context, runner QueryRunner) error {
 if len(project.Routes) == 0 { return nil }
 existing, err := List(ctx, runner, project.Project)
 if err != nil { return err }
 if len(existing) == 0 { return project.Start(ctx, runner) }
 if len(existing) != 1 || existing[0].ContainerName != project.ContainerName { return fmt.Errorf("unexpected managed delegate for %s", project.Project) }
 var routes []ProjectRoute
 for _, route := range existing[0].Routes { routes = append(routes, route.ProjectRoute) }
 if !reflect.DeepEqual(routes, project.Routes) { return fmt.Errorf("existing delegate routes differ from initial plan") }
 if existing[0].State != "running" { if err := runner.Run(ctx, nil, "start", existing[0].ID); err != nil { return err } }
 // Verify that all originally planned networks are attached. A process could
 // have stopped between docker run and network connect.
 data, err := runner.Query(ctx, "inspect", "--format", "{{json .NetworkSettings.Networks}}", existing[0].ID)
 if err != nil { return err }
 var networks map[string]json.RawMessage
 if err := json.Unmarshal(data, &networks); err != nil { return err }
 for _, route := range project.Routes {
  if _, ok := networks[route.Network]; !ok {
   if err := runner.Run(ctx, nil, "network", "connect", route.Network, existing[0].ID); err != nil { return err }
   networks[route.Network] = nil
  }
 }
 return nil
}

func (project ProjectDelegate) InitialStop(ctx context.Context, runner QueryRunner) error {
 if len(project.Routes) == 0 { return nil }
 ids, err := runner.Query(ctx, "ps", "-a", "--filter", "label="+projectLabel+"="+project.Project, "--filter", "name=^/"+project.ContainerName+"$", "--format", "{{.ID}}")
 if err != nil { return err }
 for _, id := range strings.Fields(string(ids)) { if err := runner.Run(ctx, nil, "rm", "-f", id); err != nil { return err } }
 return nil
}
