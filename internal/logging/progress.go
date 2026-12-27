// Package logging presents deployment progress without inspecting or controlling containers.
package logging

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/kehrwasser/bluegreen/internal/deployment"
	"github.com/kehrwasser/bluegreen/internal/plan"
)

type serviceState struct {
	name      string
	original  string
	green     string
	traffic   string
	delegate  string
	endpoints [][]string
}

type Progress struct {
	deployment.Runtime
	output      io.Writer
	color       bool
	interactive bool
	services    []*serviceState
	lines       int
	started     time.Time
}

func New(runtime deployment.Runtime, output io.Writer, order, routes []string, verbose bool) *Progress {
	progress := &Progress{Runtime: runtime, started: time.Now(), output: output, color: SupportsColor(output), interactive: isTerminal(output) && !verbose}
	for _, name := range order {
		state := &serviceState{name: name, original: "Not verified", traffic: name + " (assumed)"}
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
		*status = "Starting / waiting for readiness"
	case plan.Consolidate:
		*status = "Graceful stop / recreate / wait"
	case plan.RemoveGreen:
		*status = "Graceful stop / remove"
	case plan.SwitchTraffic:
		state.traffic = "Switching to " + action.Instance
	}
	started := time.Now()
	if progress.interactive {
		progress.render("⠋", action.Service)
	} else {
		progress.event(action, "START", "33", 0)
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
				} else {
					*status = "Error"
				}
				if progress.interactive {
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
					if check := service.HealthCheck; check != nil && !check.Disable && len(check.Test) > 0 && check.Test[0] != "NONE" {
						*status = "Healthy (last check)"
					}
				}
			case plan.SwitchTraffic:
				state.traffic = action.Instance
			case plan.RemoveGreen:
				state.green = ""
			}
			if progress.interactive {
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
	for _, state := range progress.services {
		prefix := ""
		if state.name == active {
			prefix = Colored(progress.color, "33", spinner) + " "
		}
		lines = append(lines, prefix+progress.instance(state.name, state.original, state.traffic, "34"))
		if state.green != "" {
			lines = append(lines, "  "+progress.instance(state.name+"-green", state.green, state.traffic, "32"))
		}
		if len(state.endpoints) == 0 {
			lines = append(lines, "  Traffic: "+state.traffic)
			continue
		}
		lines = append(lines, fmt.Sprintf("  Delegate: %s", state.delegate))
		for _, endpoint := range state.endpoints {
			lines = append(lines, fmt.Sprintf("  http://127.0.0.1:%s -> %s:%s", endpoint[2], state.traffic, endpoint[3]),
				"  Network: "+endpoint[1])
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
}
