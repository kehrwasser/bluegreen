package delegate

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const projectLabel = "io.bluegreen.project"
const routesLabel = "io.bluegreen.routes"
const legacyLabel = "io.bluegreen.legacy"

// QueryRunner separates read-only Docker queries from mutations.
type QueryRunner interface {
	Runner
	Query(context.Context, ...string) ([]byte, error)
}

func (runner DockerRunner) Query(ctx context.Context, args ...string) ([]byte, error) {
	output, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("docker %s: %w", args[0], err)
	}
	return output, nil
}

// ProjectRoute describes a published HTTP endpoint and its delegate listener.
type ProjectRoute struct {
	Service       string
	Network       string
	PublishedPort int
	UpstreamPort  int
	ListenerPort  int
}

type ProjectDelegate struct {
	Project       string
	ContainerName string
	Routes        []ProjectRoute
}

type portBinding struct {
	HostPort string
}

type composeContainer struct {
	Project   string
	Service   string
	Directory string
	Oneoff    string
	Networks  map[string]json.RawMessage
	Ports     map[string][]portBinding
}

// Inspect only metadata needed for discovery; never retrieve container environments.
const composeInspectFormat = `{"Project":{{json (index .Config.Labels "com.docker.compose.project")}},"Service":{{json (index .Config.Labels "com.docker.compose.service")}},"Directory":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"Oneoff":{{json (index .Config.Labels "com.docker.compose.oneoff")}},"Networks":{{json .NetworkSettings.Networks}},"Ports":{{json .NetworkSettings.Ports}}}`

func DiscoverProject(ctx context.Context, runner QueryRunner, directory, project string, offset int) (ProjectDelegate, error) {
	ids, err := runner.Query(ctx, "ps", "--filter", "label=com.docker.compose.project", "--format", "{{.ID}}")
	if err != nil {
		return ProjectDelegate{}, err
	}
	var containers []composeContainer
	for _, id := range strings.Fields(string(ids)) {
		output, err := runner.Query(ctx, "inspect", "--format", composeInspectFormat, id)
		if err != nil {
			return ProjectDelegate{}, err
		}
		var container composeContainer
		if err := json.Unmarshal(output, &container); err != nil {
			return ProjectDelegate{}, fmt.Errorf("decode Compose container metadata: %w", err)
		}
		if strings.EqualFold(container.Oneoff, "true") {
			continue
		}
		if project != "" && container.Project != project {
			continue
		}
		if project == "" && filepath.Clean(container.Directory) != filepath.Clean(directory) {
			continue
		}
		containers = append(containers, container)
	}
	return projectRoutes(containers, offset)
}

func projectRoutes(containers []composeContainer, offset int) (ProjectDelegate, error) {
	if offset < 1 || offset > 65534 {
		return ProjectDelegate{}, fmt.Errorf("port offset must be between 1 and 65534")
	}
	result := ProjectDelegate{}
	seen := map[int]ProjectRoute{}
	for _, container := range containers {
		if result.Project != "" && container.Project != result.Project {
			return ProjectDelegate{}, fmt.Errorf("multiple Compose projects found; specify --project")
		}
		result.Project = container.Project
		if !validName.MatchString(container.Project) || !validName.MatchString(container.Service) {
			return ProjectDelegate{}, fmt.Errorf("invalid Compose project or service name")
		}
		for port, bindings := range container.Ports {
			internal, protocol, _ := strings.Cut(port, "/")
			if protocol != "tcp" || len(bindings) == 0 {
				continue
			}
			upstream, err := strconv.Atoi(internal)
			if err != nil || !validPort(upstream) {
				return ProjectDelegate{}, fmt.Errorf("invalid upstream port for %s", container.Service)
			}
			networks := make([]string, 0, len(container.Networks))
			for network := range container.Networks {
				networks = append(networks, network)
			}
			sort.Strings(networks)
			if len(networks) != 1 || !validName.MatchString(networks[0]) || networks[0] == "host" || networks[0] == "bridge" || networks[0] == "none" {
				return ProjectDelegate{}, fmt.Errorf("published service %s must have exactly one user-defined network", container.Service)
			}
			for _, binding := range bindings {
				published, err := strconv.Atoi(binding.HostPort)
				if err != nil || !validPort(published) || published > 65535-offset {
					return ProjectDelegate{}, fmt.Errorf("invalid delegate port for %s:%s; choose --port-offset", container.Service, binding.HostPort)
				}
				route := ProjectRoute{container.Service, networks[0], published, upstream, published + offset}
				if previous, ok := seen[route.ListenerPort]; ok {
					if previous != route {
						return ProjectDelegate{}, fmt.Errorf("delegate listener port %d is ambiguous", route.ListenerPort)
					}
					continue // IPv4 and IPv6 bindings may describe the same endpoint.
				}
				seen[route.ListenerPort] = route
				result.Routes = append(result.Routes, route)
			}
		}
	}
	if len(result.Routes) == 0 {
		return ProjectDelegate{}, fmt.Errorf("no published TCP ports found in a running Compose project; start Compose first or specify --project")
	}
	sort.Slice(result.Routes, func(i, j int) bool { return result.Routes[i].ListenerPort < result.Routes[j].ListenerPort })
	result.ContainerName = "bluegreen-" + result.Project + "-delegate"
	return result, nil
}

func (project ProjectDelegate) Start(ctx context.Context, runner QueryRunner) error {
	config, err := project.initialConfig()
	if err != nil {
		return err
	}
	routes, err := json.Marshal(project.Routes)
	if err != nil {
		return err
	}
	// All listeners are unique; Docker is responsible for host port conflicts.
	networks := map[string]bool{}
	args := []string{"run", "--detach", "--name", project.ContainerName,
		"--label", projectLabel + "=" + project.Project, "--label", routesLabel + "=" + string(routes),
		"--restart", "unless-stopped"}
	for _, route := range project.Routes {
		networks[route.Network] = true
		args = append(args, "--publish", fmt.Sprintf("127.0.0.1:%d:%d", route.ListenerPort, route.ListenerPort))
	}
	names := make([]string, 0, len(networks))
	for network := range networks {
		names = append(names, network)
	}
	sort.Strings(names)
	args = append(args, "--network", names[0], "--entrypoint", "/bin/sh", caddyImage,
		"-c", `if [ -s /config/caddy/autosave.json ]; then exec caddy run --resume; fi; printf '%s' "$1" > /config/bluegreen.json && exec caddy run --config /config/bluegreen.json`, "bluegreen", string(config))
	if err := runner.Run(ctx, nil, args...); err != nil {
		return err
	}
	for _, network := range names[1:] {
		if err := runner.Run(ctx, nil, "network", "connect", network, project.ContainerName); err != nil {
			if cleanupErr := runner.Run(ctx, nil, "rm", "--force", project.ContainerName); cleanupErr != nil {
				return fmt.Errorf("delegate network attachment failed; remove %s before retrying: %w (cleanup: %v)", project.ContainerName, err, cleanupErr)
			}
			return fmt.Errorf("delegate network attachment failed: %w", err)
		}
	}
	return nil
}

// FindProjectDelegate recovers immutable endpoint metadata directly from Docker.
func FindProjectDelegate(ctx context.Context, runner QueryRunner, project string) (ProjectDelegate, error) {
	if !validName.MatchString(project) {
		return ProjectDelegate{}, fmt.Errorf("invalid Compose project name")
	}
	name := "bluegreen-" + project + "-delegate"
	ids, err := runner.Query(ctx, "ps", "--filter", "label="+projectLabel+"="+project, "--filter", "name=^/"+name+"$", "--format", "{{.ID}}")
	if err != nil {
		return ProjectDelegate{}, err
	}
	containers := strings.Fields(string(ids))
	if len(containers) != 1 {
		return ProjectDelegate{}, fmt.Errorf("expected one running managed delegate for %s; run bluegreen delegate up or start the existing delegate", project)
	}
	output, err := runner.Query(ctx, "inspect", "--format", `{{index .Config.Labels "io.bluegreen.routes"}}`, containers[0])
	if err != nil {
		return ProjectDelegate{}, err
	}
	result := ProjectDelegate{Project: project, ContainerName: name}
	if err := json.Unmarshal(output, &result.Routes); err != nil {
		return ProjectDelegate{}, fmt.Errorf("decode delegate routes: %w", err)
	}
	if _, err := result.initialConfig(); err != nil {
		return ProjectDelegate{}, err
	}
	live, err := runner.Query(ctx, "exec", name, "wget", "-qO-", "http://127.0.0.1:2019/config/")
	if err != nil {
		return ProjectDelegate{}, fmt.Errorf("managed delegate admin API unavailable: %w", err)
	}
	switcher := ProjectSwitcher{Project: result, Service: result.Routes[0].Service}
	if _, err := switcher.updatedConfig(live, result.Routes[0].Service); err != nil {
		return ProjectDelegate{}, err
	}
	return result, nil
}

func listenerName(port int) string {
	return fmt.Sprintf("listener_%d", port)
}

func (project ProjectDelegate) initialConfig() ([]byte, error) {
	servers := map[string]any{}
	for _, route := range project.Routes {
		if !validName.MatchString(route.Service) || !validName.MatchString(route.Network) || !validPort(route.UpstreamPort) || !validPort(route.ListenerPort) || !validPort(route.PublishedPort) || route.ListenerPort == 2019 {
			return nil, fmt.Errorf("invalid managed delegate route for %s", route.Service)
		}
		key := listenerName(route.ListenerPort)
		if _, exists := servers[key]; exists {
			return nil, fmt.Errorf("duplicate listener %d", route.ListenerPort)
		}
		servers[key] = projectServer(route, route.Service)
	}
	if len(servers) == 0 {
		return nil, fmt.Errorf("delegate requires at least one route")
	}
	return json.Marshal(map[string]any{
		"admin": map[string]any{"listen": "127.0.0.1:2019"},
		"apps":  map[string]any{"http": map[string]any{"servers": servers}},
	})
}

func projectServer(route ProjectRoute, instance string) map[string]any {
	return map[string]any{
		"listen": []string{fmt.Sprintf(":%d", route.ListenerPort)},
		"routes": []any{map[string]any{
			"handle": []any{map[string]any{
				"handler":            "reverse_proxy",
				"upstreams":          []any{map[string]any{"dial": net.JoinHostPort(instance, strconv.Itoa(route.UpstreamPort))}},
				"stream_close_delay": "5m",
			}},
		}},
	}
}

// ProjectSwitcher changes only the logical service's listeners, preserving the
// live configuration of every other service, including after interrupted applies.
type ProjectSwitcher struct {
	Project ProjectDelegate
	Service string
	Runner  QueryRunner
}

func (switcher ProjectSwitcher) SwitchRoute(ctx context.Context, route Route) error {
	if route.Service != switcher.Service && route.Service != switcher.Service+"-green" {
		return fmt.Errorf("invalid target %s for %s", route.Service, switcher.Service)
	}
	live, err := switcher.Runner.Query(ctx, "exec", switcher.Project.ContainerName, "wget", "-qO-", "http://127.0.0.1:2019/config/")
	if err != nil {
		return err
	}
	config, err := switcher.updatedConfig(live, route.Service)
	if err != nil {
		return err
	}
	return switcher.Runner.Run(ctx, config, "exec", "--interactive", switcher.Project.ContainerName,
		"caddy", "reload", "--config", "/dev/stdin", "--address", "127.0.0.1:2019")
}

func (switcher ProjectSwitcher) updatedConfig(live []byte, instance string) ([]byte, error) {
	var config map[string]any
	if err := json.Unmarshal(live, &config); err != nil {
		return nil, fmt.Errorf("decode live Caddy configuration: %w", err)
	}
	apps, _ := config["apps"].(map[string]any)
	httpApp, _ := apps["http"].(map[string]any)
	servers, _ := httpApp["servers"].(map[string]any)
	if len(servers) != len(switcher.Project.Routes) {
		return nil, fmt.Errorf("live delegate listeners do not match managed routes")
	}
	changed := false
	for _, endpoint := range switcher.Project.Routes {
		key := listenerName(endpoint.ListenerPort)
		if _, exists := servers[key]; !exists {
			return nil, fmt.Errorf("missing managed listener %d", endpoint.ListenerPort)
		}
		if endpoint.Service == switcher.Service {
			servers[key] = projectServer(endpoint, instance)
			changed = true
		}
	}
	if !changed {
		return nil, fmt.Errorf("no delegate listeners for %s", switcher.Service)
	}
	return json.Marshal(config)
}

