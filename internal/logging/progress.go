// Package logging presents deployment progress and read-only state observations.
package logging

import (
	"context"
	"encoding/json"
	"net"
	"sort"

	"fmt"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/kehrwasser/bluegreen/internal/delegate"
	"io"
	"os"
	"strings"
	"time"

	"github.com/kehrwasser/bluegreen/internal/deployment"
	"github.com/kehrwasser/bluegreen/internal/plan"
)

type serviceState struct {
	name          string
	original      string
	green         string
	traffic       string
	delegate      string
	endpoints     [][]string
	initialImage  string
	originalImage string
	greenImage    string
	targetImage   string
	live          map[string]string
}

type Progress struct {
	deployment.Runtime
	output          io.Writer
	color           bool
	interactive     bool
	services        []*serviceState
	lines           int
	started         time.Time
	current, target *types.Project
	skipped         []string
	runner          delegate.QueryRunner
	verbose         bool
	step, total     int
	phase           string
	initialized     bool
	completed       map[string]bool
}

func New(runtime deployment.Runtime, output io.Writer, order, routes []string, verbose bool) *Progress {
	progress := &Progress{Runtime: runtime, started: time.Now(), output: output, color: SupportsColor(output), interactive: isTerminal(output) && !verbose}
	for _, name := range order {
		state := &serviceState{name: name, original: "Not verified", traffic: "Unknown (not checked)"}
		for _, route := range routes {
			service, value, _ := strings.Cut(route, "=")
			fields := strings.Split(value, ",")
			if service == name && len(fields) == 4 {
				state.delegate = fields[0]
				state.endpoints = append(state.endpoints, fields)
			}
		}
		progress.services = append(progress.services, state)
	}
	return progress
}

func (progress *Progress) Execute(ctx context.Context, action plan.Action) error {
	if !progress.initialized {
		progress.initialize(ctx)
	}
	progress.step++
	progress.phase = phaseDescription(action)
	var state *serviceState
	for _, candidate := range progress.services {
		if candidate.name == action.Service {
			state = candidate
			break
		}
	}
	if state == nil {
		return fmt.Errorf("missing progress state for %s", action.Service)
	}
	status := &state.original
	if action.Instance != action.Service {
		status = &state.green
	}
	switch action.Kind {
	case plan.Expand:
		if action.Project != nil {
			state.greenImage = action.Project.Services[action.Instance].Image
		}
		*status = "Starting / waiting for readiness"
	case plan.Consolidate:
		*status = "Graceful stop / recreate / wait"
	case plan.RemoveGreen:
		*status = "Graceful stop / remove"
	case plan.SwitchTraffic:
		// Keep the last observed route visible until the switch completes.
	}
	started := time.Now()
	if progress.interactive {
		progress.render("⠋", action.Service)
	} else {
		progress.event(action, "START", "33", 0)
		progress.render("", action.Service)
	}
	done := make(chan error, 1)
	go func() { done <- progress.Runtime.Execute(ctx, action) }()
	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	frame := 0
	for {
		select {
		case err := <-done:
			if err != nil {
				if action.Kind == plan.SwitchTraffic {
					state.traffic = "Unknown (switch failed)"
					state.live = nil
				} else {
					*status = "Error"
				}
				if progress.interactive {
					progress.phase = Colored(progress.color, "31", "FAIL") + " " + progress.phase
					progress.render("", "")
				} else {
					progress.event(action, "FAIL", "31", time.Since(started))
					progress.render("", "")
				}
				return err
			}
			switch action.Kind {
			case plan.Expand, plan.Consolidate:
				*status = "Ready (Compose --wait)"
				if action.Project != nil {
					service := action.Project.Services[action.Instance]
					if action.Kind == plan.Consolidate {
						state.originalImage = service.Image
					}
					if deployment.HasHealthcheck(service) {
						*status = "Healthy (last check)"
					}
				}
			case plan.SwitchTraffic:
				state.traffic = action.Instance
				state.live = nil

			case plan.RemoveGreen:
				state.green = ""
				state.greenImage = ""
				if progress.completed != nil {
					progress.completed[state.name] = true
				}
			}
			if progress.runner != nil {
				progress.observeRoutes(ctx, state)
			}
			if progress.interactive {
				progress.phase = Colored(progress.color, "32", "✓") + " " + progress.phase + " (" + time.Since(started).Round(time.Millisecond).String() + ")"
				progress.render("", "")
			} else {
				progress.event(action, "OK", "32", time.Since(started))
				progress.render("", "")
			}
			return nil
		case <-ticker.C:
			if progress.interactive {
				frame = (frame + 1) % len(frames)
				progress.render(frames[frame], action.Service)
			}
		}
	}
}

func (progress *Progress) render(spinner, active string) {
	var lines []string
	if progress.interactive && progress.phase != "" {
		lines = append(lines, fmt.Sprintf("[%d/%d] %s", progress.step, progress.total, progress.phase))
	}
	for _, state := range progress.services {
		prefix := ""
		if state.name == active {
			prefix = Colored(progress.color, "33", spinner) + " "
		}
		if len(state.endpoints) == 0 {
			lines = append(lines, prefix+progress.instance(state.name, state.original, state.traffic, "34")+imageLabel(state.originalImage))
			if state.green != "" {
				lines = append(lines, "  "+progress.instance(state.name+"-green", state.green, state.traffic, "32")+imageLabel(state.greenImage))
			}
			lines = append(lines, "  Traffic: "+state.traffic)
			continue
		}
		lines = append(lines, fmt.Sprintf("%s%s · Delegate %s", prefix, state.name, state.delegate))
		for _, endpoint := range state.endpoints {
			dial := state.live[endpoint[2]]
			if dial == "" {
				dial = state.traffic
				if !strings.HasPrefix(dial, "Unknown") {
					dial += ":" + endpoint[3]
				}
			}
			lines = append(lines, fmt.Sprintf("  Caddy http://127.0.0.1:%s → %s", endpoint[2], dial))
			if progress.verbose {
				lines = append(lines, "  Network: "+endpoint[1])
			}
			for index, instance := range []struct{ name, status, image, color string }{
				{state.name, state.original, state.originalImage, "34"},
				{state.name + "-green", state.green, state.greenImage, "32"},
			} {
				if instance.status == "" {
					continue
				}
				branch := "└──"
				if index == 0 && state.green != "" {
					branch = "├──"
				}
				arrow := Colored(progress.color, "90", branch+"  ")
				label := ""
				if dial == instance.name+":"+endpoint[3] {
					arrow = Colored(progress.color, instance.color, branch+"▶ ")
					label = "  " + Colored(progress.color, instance.color, "[TRAFFIC]")
				}
				lines = append(lines, "  "+arrow+Colored(progress.color, instance.color, instance.name+":"+endpoint[3])+imageLabel(instance.image)+"  "+instance.status+label)
			}
		}
	}
	if progress.interactive && progress.lines > 0 {
		fmt.Fprintf(progress.output, "\r\x1b[%dA\x1b[J", progress.lines)
	}
	if progress.interactive {
		// Disable automatic wrapping while drawing, then restore it.
		fmt.Fprint(progress.output, "\x1b[?7l")
	}
	fmt.Fprintln(progress.output, strings.Join(lines, "\n"))
	if progress.interactive {
		fmt.Fprint(progress.output, "\x1b[?7h")
	}
	progress.lines = len(lines)
}

func (progress *Progress) instance(name, status, traffic, color string) string {
	label := ""
	if traffic == name {
		label = "  " + Colored(progress.color, "32", "[TRAFFIC]")
	}
	statusColor := "33"
	if strings.HasPrefix(status, "Healthy") || strings.HasPrefix(status, "Ready") {
		statusColor = "32"
	} else if status == "Error" {
		statusColor = "31"
	}
	return Colored(progress.color, color, name) + "  " + Colored(progress.color, statusColor, status) + label
}

func isTerminal(output io.Writer) bool {
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	file, ok := output.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func SupportsColor(output io.Writer) bool {
	return os.Getenv("NO_COLOR") == "" && isTerminal(output)
}

func Colored(enabled bool, code, message string) string {
	if !enabled {
		return message
	}
	return "\x1b[" + code + "m" + message + "\x1b[0m"
}

func (progress *Progress) event(action plan.Action, status, color string, duration time.Duration) {
	fmt.Fprintf(progress.output, "%9s  %s  %s  %s %s", time.Since(progress.started).Round(time.Millisecond), Colored(progress.color, color, status), Colored(progress.color, "34", action.Service), action.Kind, action.Instance)
	if status != "START" {
		fmt.Fprintf(progress.output, " (%s)", duration.Round(time.Millisecond))
	}
	fmt.Fprintln(progress.output)
	if status == "START" {
		fmt.Fprintf(progress.output, "[%d/%d] %s\n", progress.step, progress.total, phaseDescription(action))
	}
}

func (progress *Progress) Configure(current, target *types.Project, skipped []string, runner delegate.QueryRunner, verbose bool) {
	progress.current, progress.target = current, target
	progress.skipped, progress.runner, progress.verbose = skipped, runner, verbose
	progress.completed = map[string]bool{}
}

func (progress *Progress) Validate(result plan.Result) error {
	progress.total = len(result.Actions)
	return progress.Runtime.Validate(result)
}

func (progress *Progress) initialize(ctx context.Context) {
	progress.initialized = true
	if progress.current == nil {
		return
	}
	fmt.Fprintf(progress.output, "Bluegreen · Deployment\nProject: %s\n", progress.current.Name)
	for _, state := range progress.services {
		state.targetImage = progress.target.Services[state.name].Image
		fmt.Fprintf(progress.output, "%s: %s → %s (requested definitions)\n", state.name, progress.current.Services[state.name].Image, state.targetImage)
		state.originalImage, state.original = progress.observeInstance(ctx, state.name)
		state.initialImage = state.originalImage
		state.greenImage, state.green = progress.observeInstance(ctx, state.name+"-green")
		if state.green == "Absent" {
			state.green = ""
		}
		progress.observeRoutes(ctx, state)
	}
	names := make([]string, 0, len(progress.current.Services))
	for name := range progress.current.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		selected := false
		for _, state := range progress.services {
			if state.name == name {
				selected = true
			}
		}
		if selected {
			continue
		}
		status := "unchanged"
		for _, skipped := range progress.skipped {
			if name == skipped {
				status = "skipped"
			}
		}
		fmt.Fprintf(progress.output, "%s: %s (%s)\n", name, progress.current.Services[name].Image, status)
	}
	fmt.Fprintln(progress.output, "Initial state (observed)")
	progress.render("", "")
}

func (progress *Progress) observeInstance(ctx context.Context, instance string) (string, string) {
	if progress.runner == nil {
		return "", "Unknown"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ids, err := progress.runner.Query(ctx, "ps", "-a", "--filter", "label=com.docker.compose.project="+progress.current.Name,
		"--filter", "label=com.docker.compose.service="+instance, "--format", "{{.ID}}")
	if err != nil {
		return "", "Unknown (Docker query failed)"
	}
	containers := strings.Fields(string(ids))
	if len(containers) == 0 {
		return "", "Absent"
	}
	if len(containers) != 1 {
		return "", "Unknown (multiple containers)"
	}
	data, err := progress.runner.Query(ctx, "inspect", "--format", `{"Image":{{json .Config.Image}},"Status":{{json .State.Status}},"Health":{{if .State.Health}}{{json .State.Health.Status}}{{else}}null{{end}}}`, containers[0])
	if err != nil {
		return "", "Unknown (inspect failed)"
	}
	var observation struct{ Image, Status, Health string }
	if json.Unmarshal(data, &observation) != nil {
		return "", "Unknown (invalid inspect response)"
	}
	status := observation.Status
	if observation.Health != "" {
		status += " / " + observation.Health
	}
	return observation.Image, status
}

func (progress *Progress) observeRoutes(ctx context.Context, state *serviceState) {
	state.traffic = "Unknown (live routing unavailable)"
	state.live = map[string]string{}
	if progress.runner == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	live, err := delegate.LiveUpstreams(ctx, progress.runner, state.delegate)
	if err != nil {
		return
	}
	var instance string
	for _, endpoint := range state.endpoints {
		dial := live[":"+endpoint[2]]
		// Legacy single-route delegates listen on port 8080 inside the container.
		if dial == "" && len(live) == 1 {
			bindings, err := progress.runner.Query(ctx, "port", state.delegate, "8080/tcp")
			if err == nil && strings.Contains(string(bindings), "127.0.0.1:"+endpoint[2]+"\n") {
				dial = live[":8080"]
			}
		}
		if dial == "" {
			return
		}
		state.live[endpoint[2]] = dial
		host, port, err := net.SplitHostPort(dial)
		if err != nil || port != endpoint[3] || (host != state.name && host != state.name+"-green") {
			return
		}
		if instance != "" && instance != host {
			return
		}
		instance = host
	}
	if instance != "" {
		state.traffic = instance
	}
}

func imageLabel(image string) string {
	if image == "" {
		return ""
	}
	return "  " + image
}

func phaseDescription(action plan.Action) string {
	switch action.Kind {
	case plan.Expand:
		return "Expansion — start a temporary container with the desired version before switching traffic."
	case plan.SwitchTraffic:
		if action.Instance != action.Service {
			return "Switch traffic — route new requests to the ready green container."
		}
		return "Switch traffic back — route new requests to the original service name."
	case plan.Consolidate:
		return "Consolidation — recreate the original service with the desired version while green serves traffic."
	case plan.RemoveGreen:
		return "Cleanup — gracefully stop and remove the temporary green container."
	default:
		return string(action.Kind)
	}
}

func (progress *Progress) Complete() {
	fmt.Fprintf(progress.output, "Deployment completed in %s\n", time.Since(progress.started).Round(time.Millisecond))
	if progress.current == nil {
		return
	}
	names := make([]string, 0, len(progress.current.Services))
	for name := range progress.current.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	unchanged, skippedCount, notProcessed := 0, 0, 0
	for _, name := range names {
		var selected *serviceState
		for _, state := range progress.services {
			if state.name == name {
				selected = state
				break
			}
		}
		if selected != nil {
			if progress.completed[name] {
				before := selected.initialImage
				if before == "" {
					before = "Unknown"
				}
				fmt.Fprintf(progress.output, "  %s %s  %s → %s\n", Colored(progress.color, "32", "✓"), name, before, selected.originalImage)
			} else {
				notProcessed++
				fmt.Fprintf(progress.output, "  – %s (not processed in this run)\n", name)
			}
			continue
		}
		status := "unchanged"
		for _, skipped := range progress.skipped {
			if name == skipped {
				status = "skipped"
				break
			}
		}
		if status == "skipped" {
			skippedCount++
		} else {
			unchanged++
		}
		fmt.Fprintf(progress.output, "  – %s  %s (%s)\n", name, progress.current.Services[name].Image, status)
	}
	for _, name := range progress.skipped {
		if _, exists := progress.current.Services[name]; !exists {
			skippedCount++
			fmt.Fprintf(progress.output, "  – %s (skipped addition)\n", name)
		}
	}
	fmt.Fprintf(progress.output, "Completed: %d | Unchanged: %d | Skipped: %d | Not processed: %d | Failed: 0\n",
		len(progress.completed), unchanged, skippedCount, notProcessed)
}
