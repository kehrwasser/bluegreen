package compose

import (
 "context"
 "reflect"
 "testing"
)

func TestDiffClassifiesNormalizedServices(t *testing.T) {
 directory := t.TempDir()
 currentComposePath := writeTestFile(t, directory, "old.yml", "services:\n  z:\n    image: nginx:1\n  a:\n    image: nginx:1\n  removed:\n    image: redis\n  stable:\n    image: nginx\n    environment: [A=1, B=2]\n")
 targetComposePath := writeTestFile(t, directory, "new.yml", "services:\n  a:\n    image: nginx:2\n  z:\n    image: nginx:2\n  added:\n    image: redis\n  stable:\n    environment: {B: '2', A: '1'}\n    image: nginx\n")
 deploymentProjects, err := LoadDeploymentProjects(context.Background(), currentComposePath, targetComposePath)
 if err != nil { t.Fatal(err) }
 changes := Diff(deploymentProjects.Current, deploymentProjects.Target)
 expectedChanges := ServiceChanges{Added: []string{"added"}, Removed: []string{"removed"}, Modified: []string{"a", "z"}, Unchanged: []string{"stable"}}
 if !reflect.DeepEqual(changes, expectedChanges) { t.Fatalf("expected %+v, got %+v", expectedChanges, changes) }
}
