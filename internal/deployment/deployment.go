// Package deployment executes a validated plan sequentially.
package deployment

import (
	"context"
	"fmt"

	"github.com/kehrwasser/bluegreen/internal/plan"
)

type Runtime interface {
	Validate(plan.Result) error
	Execute(context.Context, plan.Action) error
}

// Execute stops on the first failure and never attempts implicit rollback.
func Execute(ctx context.Context, deploymentPlan plan.Result, runtime Runtime) error {
	if runtime == nil {
		return fmt.Errorf("deployment runtime is required")
	}
	if err := runtime.Validate(deploymentPlan); err != nil {
		return fmt.Errorf("deployment preflight: %w", err)
	}
	for index, action := range deploymentPlan.Actions {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := runtime.Execute(ctx, action); err != nil {
			return fmt.Errorf("action %d (%s %s): %w", index+1, action.Kind, action.Instance, err)
		}
	}
	return nil
}
