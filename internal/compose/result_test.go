package compose

import (
 "context"
 "os"
 "path/filepath"
 "strings"
 "testing"

 "github.com/kehrwasser/bluegreen/internal/plan"
)

func TestResultPreservesReferencesAndUnselectedDefinition(t *testing.T) {
 dir := t.TempDir()
 current, target, result := filepath.Join(dir, "compose.yml"), filepath.Join(dir, "compose.next.yml"), filepath.Join(dir, "compose.result.yml")
 t.Setenv("BLUEGREEN_TEST_PASSWORD", "resolved-secret-value")
 before := "name: example\nservices:\n  frontend:\n    image: nginx:1\n    environment:\n      PASSWORD: ${BLUEGREEN_TEST_PASSWORD}\n  backend:\n    image: redis:1\n"
 after := strings.ReplaceAll(strings.ReplaceAll(before, "nginx:1", "nginx:2"), "redis:1", "redis:2")
 for path, content := range map[string]string{current: before,target: after} { if err := os.WriteFile(path, []byte(content), 0600); err != nil { t.Fatal(err) } }
 ctx := context.Background()
 projects, err := LoadDeploymentProjects(ctx, current, target)
 if err != nil { t.Fatal(err) }
 effective, _, err := plan.SelectTarget(projects.Current, projects.Target, []string{"frontend"})
 if err != nil { t.Fatal(err) }
 publish, cleanup, err := PrepareResult(ctx, current, target, result, []string{"frontend"}, effective)
 if err != nil { t.Fatal(err) }; defer cleanup()
 if _, err := os.Stat(result); !os.IsNotExist(err) { t.Fatal("result visible before publish") }
 if err := publish(); err != nil { t.Fatal(err) }
 data, err := os.ReadFile(result); if err != nil { t.Fatal(err) }
 for _, expected := range []string{"nginx:2", "redis:1", "${BLUEGREEN_TEST_PASSWORD}"} { if !strings.Contains(string(data), expected) { t.Errorf("missing %s", expected) } }
 for _, forbidden := range []string{"resolved-secret-value", "redis:2", "-green"} { if strings.Contains(string(data), forbidden) { t.Errorf("unexpected %s", forbidden) } }
 if _, _, err := PrepareResult(ctx, current, target, current, nil, projects.Target); err == nil { t.Fatal("input overwrite permitted") }
}

func TestSelectiveExportRejectsCrossDocumentAliases(t *testing.T) {
 input := []byte("services:\n  web: &web\n    image: nginx\n  api: *web\n")
 if _, err := mergeSelectedSource(input, input, []string{"web"}); err == nil { t.Fatal("unsafe alias merge permitted") }
}
