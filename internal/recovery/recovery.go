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
	Fingerprint string
	Next int
	Rollback bool
	RollbackRequested bool
}

type Session struct {
	lock *os.File
	path string
}

func Open(directory, project string) (*Session, error) {
	if err := os.MkdirAll(directory, 0700); err != nil { return nil, err }
	key := sha256.Sum256([]byte(project))
	path := filepath.Join(directory, hex.EncodeToString(key[:]))
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil { return nil, err }
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("project lock unavailable: %w", err)
	}
	return &Session{lock: lock, path: path+".json"}, nil
}

func (session *Session) Close() error { return session.lock.Close() }

func Fingerprint(forward, reverse plan.Result, routes []string) (string, error) {
	hash := sha256.New()
	for _, deploymentPlan := range []plan.Result{forward, reverse} {
		for _, action := range deploymentPlan.Actions {
			metadata, err := json.Marshal([]string{string(action.Kind), action.Service, action.Instance})
			if err != nil { return "", err }
			hash.Write(metadata)
			if action.Project != nil {
				data, err := action.Project.MarshalYAML()
				if err != nil { return "", err }
				hash.Write(data)
			}
		}
	}
	data, err := json.Marshal(routes)
	if err != nil { return "", err }
	hash.Write(data)
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (session *Session) save(state checkpoint) error {
	file, err := os.CreateTemp(filepath.Dir(session.path), ".checkpoint-")
	if err != nil { return err }
	defer os.Remove(file.Name())
	if err := json.NewEncoder(file).Encode(state); err != nil { file.Close(); return err }
	if err := file.Sync(); err != nil { file.Close(); return err }
	if err := file.Close(); err != nil { return err }
	if err := os.Rename(file.Name(), session.path); err != nil { return err }
	directory, err := os.Open(filepath.Dir(session.path))
	if err != nil { return err }
	defer directory.Close()
	return directory.Sync()
}

// Run resumes the first unconfirmed action. Rollback first completes the
// forward plan, then deploys the original definitions using the reverse plan.
func (session *Session) Run(ctx context.Context, forward, reverse plan.Result, runtime deployment.Runtime, fingerprint, mode string) error {
	state := checkpoint{Fingerprint: fingerprint}
	data, err := os.ReadFile(session.path)
	if err == nil {
		if mode == "apply" { return fmt.Errorf("unfinished deployment: use --resume or --rollback") }
		if err := json.Unmarshal(data, &state); err != nil { return err }
		if state.Fingerprint != fingerprint { return fmt.Errorf("deployment definitions or routes changed") }
	} else if !os.IsNotExist(err) { return err
	} else if mode == "resume" { return fmt.Errorf("no unfinished deployment")
	} else if mode == "rollback" {
		state.Rollback = true
	}
	if err := runtime.Validate(forward); err != nil { return err }
	if err := runtime.Validate(reverse); err != nil { return err }
	if mode == "rollback" { state.RollbackRequested = true }
	if err := session.save(state); err != nil { return err }
	if !state.Rollback {
		if err := session.execute(ctx, forward, runtime, &state); err != nil { return err }
		if state.RollbackRequested {
			state.Rollback = true
			state.Next = 0
			if err := session.save(state); err != nil { return err }
		}
	}
	if state.Rollback {
		if err := session.execute(ctx, reverse, runtime, &state); err != nil { return err }
	}
	return os.Remove(session.path)
}

func (session *Session) execute(ctx context.Context, deploymentPlan plan.Result, runtime deployment.Runtime, state *checkpoint) error {
	if state.Next < 0 || state.Next > len(deploymentPlan.Actions) { return fmt.Errorf("invalid checkpoint index") }
	for index := state.Next; index < len(deploymentPlan.Actions); index++ {
		if err := ctx.Err(); err != nil { return err }
		action := deploymentPlan.Actions[index]
		if err := runtime.Execute(ctx, action); err != nil { return fmt.Errorf("action %d (%s %s): %w", index+1, action.Kind, action.Instance, err) }
		state.Next = index+1
		if err := session.save(*state); err != nil { return err }
	}
	return nil
}
