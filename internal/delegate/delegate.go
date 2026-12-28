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
	"sync"
	"time"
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
	started := time.Now()
	if runner.Output != nil {
		// Serialize heartbeat and subprocess output writes.
		locked := &lockedWriter{writer: runner.Output}
		command.Stdout = io.MultiWriter(locked, &captured)
		command.Stderr = command.Stdout
		fmt.Fprintf(locked, "EXEC docker %q\n", args)
		done := make(chan struct{})
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-done:
					return
				case <-ticker.C:
					remaining := "no deadline"
					if deadline, ok := ctx.Deadline(); ok {
						remaining = time.Until(deadline).Round(time.Second).String() + " remaining"
					}
					fmt.Fprintf(locked, "WAIT docker %s: awaiting process exit (%s elapsed, %s)\n", args[0], time.Since(started).Round(time.Second), remaining)
				}
			}
		}()
		defer func() { close(done); <-stopped }()
	}
	err := command.Run()
	if runner.Output != nil {
		fmt.Fprintf(command.Stdout, "EXIT docker %s: %v (%s)\n", args[0], err, time.Since(started).Round(time.Millisecond))
	}
	if err != nil {
		return fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(captured.String()))
	}
	return nil
}

type Config struct {
	Project       string
	ContainerName string
	Network       string
	HostPort      int
}

type Route struct {
	Service string
	Port    int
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
	if config.Project != "" && !validName.MatchString(config.Project) {
		return nil, fmt.Errorf("invalid Compose project name")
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
	args := []string{"run", "--detach", "--name", delegate.config.ContainerName}
	if delegate.config.Project != "" {
		routes, err := json.Marshal([]ProjectRoute{{Service: route.Service, Network: delegate.config.Network, UpstreamPort: route.Port, ListenerPort: delegate.config.HostPort}})
		if err != nil {
			return err
		}
		args = append(args, "--label", projectLabel+"="+delegate.config.Project, "--label", routesLabel+"="+string(routes), "--label", legacyLabel+"=true")
	}
	args = append(args,
		"--network", delegate.config.Network,
		"--publish", fmt.Sprintf("127.0.0.1:%d:%d", delegate.config.HostPort, proxyPort),
		"--restart", "unless-stopped",
		"--entrypoint", "/bin/sh", caddyImage,
		"-c", "printf '%s' \"$1\" > /config/bluegreen.json && exec caddy run --config /config/bluegreen.json", "bluegreen", string(config))
	return delegate.runner.Run(ctx, nil, args...)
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
								"handler":            "reverse_proxy",
								"upstreams":          []any{map[string]any{"dial": upstream}},
								"stream_close_delay": "5m",
							}},
						}},
					},
				},
			},
		},
	})
}

type lockedWriter struct {
	mu     sync.Mutex
	writer io.Writer
}

func (writer *lockedWriter) Write(data []byte) (int, error) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	return writer.writer.Write(data)
}
