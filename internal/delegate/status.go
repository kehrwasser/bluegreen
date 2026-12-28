package delegate

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Status contains observed container and routing state, never a saved assumption.
type Status struct {
	ID            string
	Project       string
	ContainerName string
	State         string
	Routes        []RouteStatus
}

type RouteStatus struct {
	ProjectRoute
	Upstream    string
	NetworkPort int
}

// LiveUpstreams reads the actual Caddy configuration through its internal admin API.
func LiveUpstreams(ctx context.Context, runner QueryRunner, container string) (map[string]string, error) {
	data, err := runner.Query(ctx, "exec", container, "wget", "-qO-", "http://127.0.0.1:2019/config/")
	if err != nil {
		return nil, err
	}
	var config struct {
		Apps struct {
			HTTP struct {
				Servers map[string]struct {
					Listen []string
					Routes []struct {
						Handle []struct {
							Handler   string
							Upstreams []struct{ Dial string }
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}
	result := map[string]string{}
	for _, server := range config.Apps.HTTP.Servers {
		if len(server.Routes) != 1 || len(server.Routes[0].Handle) != 1 {
			continue
		}
		handler := server.Routes[0].Handle[0]
		if handler.Handler != "reverse_proxy" || len(handler.Upstreams) != 1 {
			continue
		}
		for _, listener := range server.Listen {
			result[listener] = handler.Upstreams[0].Dial
		}
	}
	return result, nil
}

func List(ctx context.Context, runner QueryRunner, project string) ([]Status, error) {
	filter := "label=" + projectLabel
	if project != "" {
		filter += "=" + project
	}
	ids, err := runner.Query(ctx, "ps", "-a", "--filter", filter, "--format", "{{.ID}}")
	if err != nil {
		return nil, err
	}
	result := []Status{}
	for _, id := range strings.Fields(string(ids)) {
		data, err := runner.Query(ctx, "inspect", "--format", `{"Project":{{json (index .Config.Labels "io.bluegreen.project")}},"Name":{{json .Name}},"State":{{json .State.Status}},"Routes":{{json (index .Config.Labels "io.bluegreen.routes")}},"Legacy":{{json (index .Config.Labels "io.bluegreen.legacy")}}}`, id)
		if err != nil {
			return nil, err
		}
		var meta struct{ Project, Name, State, Routes, Legacy string }
		if err := json.Unmarshal(data, &meta); err != nil {
			return nil, err
		}
		var routes []ProjectRoute
		if err := json.Unmarshal([]byte(meta.Routes), &routes); err != nil {
			return nil, fmt.Errorf("invalid managed routes on %s: %w", id, err)
		}
		status := Status{ID: id, Project: meta.Project, ContainerName: strings.TrimPrefix(meta.Name, "/"), State: meta.State}
		live := map[string]string{}
		if meta.State == "running" {
			live, _ = LiveUpstreams(ctx, runner, id)
		}
		for _, route := range routes {
			networkPort := route.ListenerPort
			if meta.Legacy == "true" {
				networkPort = proxyPort
			}
			status.Routes = append(status.Routes, RouteStatus{ProjectRoute: route, Upstream: live[fmt.Sprintf(":%d", networkPort)], NetworkPort: networkPort})
		}
		result = append(result, status)
	}
	return result, nil
}
