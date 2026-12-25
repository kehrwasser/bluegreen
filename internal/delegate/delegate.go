// Package delegate manages an independent Caddy reverse proxy.
package delegate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// Runner isolates Docker execution from configuration and routing logic.
type Runner interface {
	Run(ctx context.Context, input []byte, args ...string) error
}

type DockerRunner struct {
	Output io.Writer
}

func (runner DockerRunner) Run(ctx context.Context, input []byte, args ...string) error {
	command := exec.CommandContext(ctx, "docker", args...)
	command.Stdin = bytes.NewReader(input)
	var captured bytes.Buffer
	var output io.Writer = &captured
	if runner.Output != nil {
		output = io.MultiWriter(runner.Output, &captured)
	}
	command.Stdout = output
	command.Stderr = output
	err := command.Run()
	if err != nil {
		return fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(captured.String()))
	}
	return nil
}

type Config struct {
	ContainerName string
	Network string
	HostPort int
}

type Route struct {
	Service string
	Port int
}

type Delegate struct {
	config Config
	runner Runner
}

var validName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

const proxyPort = 8080
const caddyImage = "caddy:2.10.2-alpine"

func New(config Config, runner Runner) (*Delegate, error) {
	if !validName.MatchString(config.ContainerName) || !validName.MatchString(config.Network) {
		return nil, fmt.Errorf("valid container and network names are required")
	}
	if !validPort(config.HostPort) {
		return nil, fmt.Errorf("invalid host port")
	}
	if runner == nil {
		return nil, fmt.Errorf("Docker runner is required")
	}
	return &Delegate{config: config, runner: runner}, nil
}

// Start provisions the delegate with an initial route. It does not create
// or modify the application network or replace an existing container.
func (delegate *Delegate) Start(ctx context.Context, route Route) error {
	config, err := routeConfig(route)
	if err != nil {
		return err
	}
	// The initial JSON is passed as a positional shell argument, not shell code.
	// exec makes Caddy the container's main process.
	return delegate.runner.Run(ctx, nil, "run", "--detach",
		"--name", delegate.config.ContainerName,
		"--network", delegate.config.Network,
		"--publish", fmt.Sprintf("127.0.0.1:%d:%d", delegate.config.HostPort, proxyPort),
		"--restart", "unless-stopped",
		"--entrypoint", "/bin/sh", caddyImage,
		"-c", "printf '%s' \"$1\" > /config/bluegreen.json && exec caddy run --config /config/bluegreen.json", "bluegreen", string(config))
}

// SwitchRoute atomically loads a new Caddy configuration through its local
// admin API. The admin port is never published to the host.
func (delegate *Delegate) SwitchRoute(ctx context.Context, route Route) error {
	config, err := routeConfig(route)
	if err != nil {
		return err
	}
	return delegate.runner.Run(ctx, config, "exec", "--interactive",
		delegate.config.ContainerName, "caddy", "reload", "--config", "/dev/stdin",
		"--address", "127.0.0.1:2019")
}

func validPort(port int) bool {
	return port >= 1 && port <= 65535
}

func routeConfig(route Route) ([]byte, error) {
	if !validName.MatchString(route.Service) || !validPort(route.Port) {
		return nil, fmt.Errorf("valid upstream service and port are required")
	}
	upstream := net.JoinHostPort(route.Service, strconv.Itoa(route.Port))
	return json.Marshal(map[string]any{
		"admin": map[string]any{"listen": "127.0.0.1:2019"},
		"apps": map[string]any{
			"http": map[string]any{
				"servers": map[string]any{
					"delegate": map[string]any{
						"listen": []string{":8080"},
						"routes": []any{map[string]any{
							"handle": []any{map[string]any{
								"handler": "reverse_proxy",
								"upstreams": []any{map[string]any{"dial": upstream}},
								"stream_close_delay": "5m",
							}},
						}},
					},
				},
			},
		},
	})
}
