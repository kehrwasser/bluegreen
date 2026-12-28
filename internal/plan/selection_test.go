package plan

import (
	"reflect"
	"testing"
)

func TestSelectTargetPreservesUnselectedServicesInBothDirections(t *testing.T) {
	current, target := loadProject(t, "1"), loadProject(t, "2")
	effective, skipped, err := SelectTarget(current, target, []string{"api"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(skipped, []string{"worker"}) || effective.Services["worker"].Image != "worker:1" {
		t.Fatalf("unselected worker changed: %v", skipped)
	}
	forward, err := Generate(current, effective)
	if err != nil {
		t.Fatal(err)
	}
	reverse, err := Generate(effective, current)
	if err != nil {
		t.Fatal(err)
	}
	for _, result := range []Result{forward, reverse} {
		if !reflect.DeepEqual(result.ServiceOrder, []string{"api"}) || len(result.Actions) != 5 {
			t.Fatalf("unexpected selected plan: %v", result.ServiceOrder)
		}
	}
	if _, _, err := SelectTarget(current, target, []string{"unknown"}); err == nil {
		t.Fatal("unknown selection must fail")
	}
}
