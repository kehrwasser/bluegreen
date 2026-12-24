package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/kehrwasser/bluegreen/internal/compose"
)

func TestPlanLoadsBothFiles(t *testing.T) {
	var out, errOut bytes.Buffer
	called := false
	load := func(_ context.Context, old, newPath string) (compose.Pair, error) {
		called = true
		if old != "old.yml" || newPath != "new.yml" {
			t.Fatalf("unexpected paths: %s, %s", old, newPath)
		}
		web := types.ServiceConfig{}
		web.Image = "never-print"
		return compose.Pair{
			Old: &types.Project{Services: types.Services{"web": web}},
			New: &types.Project{Services: types.Services{"web": {}, "api": {}}},
		}, nil
	}
	err := run(context.Background(), []string{"plan", "--old", "old.yml", "--new", "new.yml"}, &out, &errOut, load)
	if err != nil || !called || !strings.Contains(out.String(), "New services (2): [api web]") ||
		strings.Contains(out.String(), "never-print") {
		t.Fatalf("unexpected result: %v, %s", err, out.String())
	}
}

func TestPlanRejectsMissingArguments(t *testing.T) {
	var out bytes.Buffer
	err := run(context.Background(), []string{"plan", "--old", "old.yml"}, &out, &out,
		func(context.Context, string, string) (compose.Pair, error) {
			t.Fatal("loader called with missing arguments")
			return compose.Pair{}, nil
		})
	if err == nil {
		t.Fatal("expected usage error")
	}
}

func TestPlanPropagatesLoadError(t *testing.T) {
	var out bytes.Buffer
	want := errors.New("new compose: invalid")
	err := run(context.Background(), []string{"plan", "--old", "old.yml", "--new", "new.yml"}, &out, &out,
		func(context.Context, string, string) (compose.Pair, error) { return compose.Pair{}, want })
	if !errors.Is(err, want) || out.Len() != 0 {
		t.Fatalf("unexpected result: %v, %s", err, out.String())
	}
}

func TestPlanRejectsInvalidArguments(t *testing.T) {
	for _, args := range [][]string{
		{"plan", "--old=", "--new=new.yml"},
		{"plan", "--old=old.yml", "--new=new.yml", "extra"},
		{"plan", "--old=old.yml", "--new=new.yml", "--unknown"},
	} {
		var out bytes.Buffer
		err := run(context.Background(), args, &out, &out,
			func(context.Context, string, string) (compose.Pair, error) {
				t.Fatal("loader called with invalid arguments")
				return compose.Pair{}, nil
			})
		if err == nil {
			t.Fatalf("expected usage error for %v", args)
		}
	}
}
