package cli

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/kehrwasser/bluegreen/internal/deployment"
	"github.com/kehrwasser/bluegreen/internal/plan"
)

type progressRuntime struct {
	deployment.Runtime
	output io.Writer
	color bool
	total int
	current int
	service string
}

func (runtime *progressRuntime) Execute(ctx context.Context, action plan.Action) error {
	if runtime.service != action.Service {
		runtime.service = action.Service
		runtime.current++
		fmt.Fprintln(runtime.output, colored(runtime.color, "36", fmt.Sprintf("Deploying %s (%d/%d)", action.Service, runtime.current, runtime.total)))
	}
	description := actionDescription(action)
	fmt.Fprintf(runtime.output, "  %s %s\n", colored(runtime.color, "33", "..."), description)
	if err := runtime.Runtime.Execute(ctx, action); err != nil {
		fmt.Fprintf(runtime.output, "  %s %s\n", colored(runtime.color, "31", "FAIL"), description)
		return err
	}
	fmt.Fprintf(runtime.output, "  %s %s\n", colored(runtime.color, "32", "OK"), description)
	return nil
}

func actionDescription(action plan.Action) string {
	switch action.Kind {
	case plan.Expand:
		return "Start and wait for " + action.Instance
	case plan.SwitchTraffic:
		return "Switch traffic to " + action.Instance
	case plan.Consolidate:
		return "Recreate and wait for " + action.Instance
	case plan.RemoveGreen:
		return "Stop and remove " + action.Instance
	default:
		return string(action.Kind) + " " + action.Instance
	}
}

func supportsColor(output io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	file, ok := output.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func colored(enabled bool, code, message string) string {
	if !enabled {
		return message
	}
	return "\x1b[" + code + "m" + message + "\x1b[0m"
}
