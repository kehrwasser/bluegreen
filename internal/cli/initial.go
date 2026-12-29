package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kehrwasser/bluegreen/internal/delegate"
	"github.com/kehrwasser/bluegreen/internal/recovery"
)

func stateDirectory() (string, error) {
	if directory := os.Getenv("BLUEGREEN_STATE_DIR"); directory != "" {
		return filepath.Abs(directory)
	}
	directory, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(directory, "bluegreen", "deployments"), nil
}

func currentMissing(path string) (bool, error) {
	_, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return true, nil
	}
	return false, err
}

func projectExists(ctx context.Context, runner delegate.QueryRunner, name string) (bool, error) {
	ids, err := runner.Query(ctx, "ps", "-a", "--filter", "label=com.docker.compose.project="+name, "--format", "{{.ID}}")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(string(ids)) != "", nil
}

func deploymentState(ctx context.Context, runner delegate.QueryRunner, session *recovery.Session, name string, recovering bool) error {
	pending, err := session.HasPending()
	if err != nil {
		return err
	}
	if pending {
		if !recovering {
			return fmt.Errorf("unfinished deployment: use --resume or --rollback")
		}
		return nil
	}
	exists, err := projectExists(ctx, runner, name)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("Compose project %q not deployed; initialize with docker compose up -d --wait, then bluegreen delegate up", name)
	}
	return nil
}
