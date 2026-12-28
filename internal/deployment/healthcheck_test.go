package deployment

import (
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
)

func TestExplicitHealthcheckPolicy(t *testing.T) {
	for _, test := range []struct {
		name string
		check *types.HealthCheckConfig
		want bool
	}{
		{"missing", nil, false},
		{"empty", &types.HealthCheckConfig{}, false},
		{"disabled", &types.HealthCheckConfig{Disable: true, Test: []string{"CMD", "true"}}, false},
		{"none", &types.HealthCheckConfig{Test: []string{"NONE"}}, false},
		{"enabled", &types.HealthCheckConfig{Test: []string{"CMD", "true"}}, true},
		{"enabled failing", &types.HealthCheckConfig{Test: []string{"CMD", "false"}}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := HasHealthcheck(types.ServiceConfig{HealthCheck: test.check}); got != test.want {
				t.Fatalf("HasHealthcheck = %v, want %v", got, test.want)
			}
		})
	}
}
