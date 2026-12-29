// Package recovery persists deployment progress and serializes local operations.
package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/kehrwasser/bluegreen/internal/deployment"
	"github.com/kehrwasser/bluegreen/internal/plan"
)

type checkpoint struct {
	Fingerprint       string
	Next              int
	Rollback          bool
	RollbackRequested bool
	ForwardNext       *int
}

type Session struct {
	lock *os.File
	path string
}

func Open(directory, project string) (*Session, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	key := sha256.Sum256([]byte(project))
	path := filepath.Join(directory, hex.EncodeToString(key[:]))
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("project lock unavailable: %w", err)
	}
	return &Session{lock: lock, path: path + ".json"}, nil
}

func (session *Session) Close() error { return session.lock.Close() }

func Fingerprint(forward, reverse plan.Result, routes []string) (string, error) {
	hash := sha256.New()
	for _, deploymentPlan := range []plan.Result{forward, reverse} {
		for _, action := range deploymentPlan.Actions {
			metadata, err := json.Marshal([]string{string(action.Kind), action.Service, action.Instance})
			if err != nil {
				return "", err
			}
			hash.Write(metadata)
			if action.Project != nil {
				data, err := action.Project.MarshalYAML()
				if err != nil {
					return "", err
				}
				hash.Write(data)
			}
		}
	}
	data, err := json.Marshal(routes)
	if err != nil {
		return "", err
	}
	hash.Write(data)
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (session *Session) save(state checkpoint) error {
	file, err := os.CreateTemp(filepath.Dir(session.path), ".checkpoint-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := json.NewEncoder(file).Encode(state); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), session.path); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(session.path))
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

// Run resumes the first unconfirmed action or restores the original definitions.
func (session *Session) Run(ctx context.Context, forward, reverse plan.Result, runtime deployment.Runtime, fingerprint, mode string) error {
	return session.RunWithResult(ctx, forward, reverse, runtime, fingerprint, mode, nil)
}

// RunWithResult publishes the result while the checkpoint and project lock are still held.
func (session *Session) RunWithResult(ctx context.Context, forward, reverse plan.Result, runtime deployment.Runtime, fingerprint, mode string, publish func() error) error {
	state := checkpoint{Fingerprint: fingerprint}
	data, err := os.ReadFile(session.path)
	if err == nil {
		if mode == "apply" {
			return fmt.Errorf("unfinished deployment: use --resume or --rollback")
		}
		if err := json.Unmarshal(data, &state); err != nil {
			return err
		}
		if state.Fingerprint != fingerprint {
			return fmt.Errorf("deployment definitions or routes changed")
		}
	} else if !os.IsNotExist(err) {
		return err
	} else if mode == "resume" {
		return fmt.Errorf("no unfinished deployment")
	} else if mode == "rollback" {
		if forward.Initial {
			return fmt.Errorf("no unfinished initial deployment to roll back")
		}
		state.Rollback = true
	}
	if mode == "rollback" && !state.Rollback {
		next := state.Next
		state.ForwardNext = &next
		state.Rollback = true
		state.Next = 0
	}
	selected := forward
	if state.Rollback {
		selected = reverse
		if state.ForwardNext != nil && !forward.Initial {
			selected, err = interruptedRollback(forward, reverse, *state.ForwardNext)
			if err != nil {
				return err
			}
		}
	}
	if state.Next < 0 || state.Next > len(selected.Actions) {
		return fmt.Errorf("invalid checkpoint index")
	}
	remaining := selected
	remaining.Actions = selected.Actions[state.Next:]
	if err := runtime.Validate(remaining); err != nil {
		return err
	}
	if err := session.save(state); err != nil {
		return err
	}
	if err := session.execute(ctx, selected, runtime, &state); err != nil {
		return err
	}
	if !state.Rollback && publish != nil {
		if err := publish(); err != nil {
			return fmt.Errorf("publish deployment result (use --resume): %w", err)
		}
	}
	return os.Remove(session.path)
}

// A checkpoint denotes the next action, which may have partially executed.
// Restore the active service first, then reverse only completed services.
func interruptedRollback(forward, reverse plan.Result, next int) (plan.Result, error) {
	if next < 0 || next > len(forward.Actions) || len(forward.Actions)%5 != 0 {
		return plan.Result{}, fmt.Errorf("invalid forward checkpoint")
	}
	result := plan.Result{}
	completed := map[string]bool{}
	for index := 0; index < next/5; index++ {
		completed[forward.Actions[index*5].Service] = true
	}
	if next < len(forward.Actions) {
		base := next / 5 * 5
		step := next % 5
		actions := forward.Actions[base : base+5]
		service := actions[0].Service
		result.ServiceOrder = append(result.ServiceOrder, service)
		if step == 4 {
			// Original target is confirmed healthy and routed; green may be gone.
			completed[service] = true
		} else {
			if step >= 2 {
				// Green was confirmed healthy. Route to it before restoring original.
				result.Actions = append(result.Actions, actions[1])
				found := false
				for _, action := range reverse.Actions {
					if action.Service == service && action.Kind == plan.Consolidate {
						result.Actions = append(result.Actions, action)
						found = true
						break
					}
				}
				if !found {
					return plan.Result{}, fmt.Errorf("missing original definition for %s", service)
				}
			}
			// Before consolidation the original was never modified.
			result.Actions = append(result.Actions, actions[3], actions[4])
		}
	}
	for _, action := range reverse.Actions {
		if completed[action.Service] {
			result.Actions = append(result.Actions, action)
		}
	}
	return result, nil
}

func (session *Session) execute(ctx context.Context, deploymentPlan plan.Result, runtime deployment.Runtime, state *checkpoint) error {
	if state.Next < 0 || state.Next > len(deploymentPlan.Actions) {
		return fmt.Errorf("invalid checkpoint index")
	}
	for index := state.Next; index < len(deploymentPlan.Actions); index++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		action := deploymentPlan.Actions[index]
		if err := runtime.Execute(ctx, action); err != nil {
			return fmt.Errorf("action %d (%s %s): %w", index+1, action.Kind, action.Instance, err)
		}
		state.Next = index + 1
		if err := session.save(*state); err != nil {
			return err
		}
	}
	return nil
}

// HasPending reports whether removing the delegate would abandon recovery state.
// The caller must hold the project session lock.
func (session *Session) HasPending() (bool, error) {
	_, err := os.Stat(session.path)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}
