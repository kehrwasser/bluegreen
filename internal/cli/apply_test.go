package cli

import (
	"bytes"
	"context"
	"testing"

	"github.com/kehrwasser/bluegreen/internal/delegate"
)

func TestApplyRequiresConfirmation(t *testing.T) {
	var output bytes.Buffer
	err := Run(context.Background(), []string{"apply", "--old", "old.yml", "--new", "new.yml", "--route", "frontend=proxy,app_default,8081,80", "--drain-checker", "checker"}, &output, &output)
	if err == nil || err.Error() != "--yes is required to execute a deployment" {
		t.Fatalf("expected confirmation error, got %v", err)
	}
}

func TestParseRoutesRejectsSharedDelegate(t *testing.T) {
	_, err := parseRoutes([]string{"frontend=proxy,app_default,8081,80", "backend=proxy,app_default,8081,80"}, delegate.DockerRunner{})
	if err == nil {
		t.Fatal("shared delegate must be rejected")
	}
}
