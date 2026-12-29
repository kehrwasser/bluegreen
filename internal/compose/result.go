package compose

import (
 "bytes"
 "context"
 "fmt"
 "os"
 "path/filepath"
 "reflect"

 "github.com/compose-spec/compose-go/v2/types"
 "go.yaml.in/yaml/v4"
)

// PrepareResult constructs an unresolved source document, validates it against
// the effective target, and stages it privately before Docker is mutated.
// Publication never overwrites an existing file or either input.
func PrepareResult(ctx context.Context, current, target, output string, selected []string, effective *types.Project) (func() error, func(), error) {
 noop := func() {}
 if output == "" { return func() error { return nil }, noop, nil }
 output, err := filepath.Abs(output)
 if err != nil { return nil, noop, err }
 target, err = filepath.Abs(target)
 if err != nil { return nil, noop, err }
 current, err = filepath.Abs(current)
 if err != nil { return nil, noop, err }
 if output == current || output == target || filepath.Dir(output) != filepath.Dir(current) || filepath.Dir(output) != filepath.Dir(target) {
  return nil, noop, fmt.Errorf("--output must be a separate file in the Compose project directory")
 }
 content, err := os.ReadFile(target)
 if err != nil { return nil, noop, err }
 if len(selected) != 0 {
  before, err := os.ReadFile(current)
  if err != nil { return nil, noop, err }
  content, err = mergeSelectedSource(before, content, selected)
  if err != nil { return nil, noop, err }
 }
 if _, err := os.Lstat(output); err == nil { return nil, noop, fmt.Errorf("--output already exists: remove or promote it before deploying") } else if !os.IsNotExist(err) { return nil, noop, err }
 stage, err := os.CreateTemp(filepath.Dir(output), ".bluegreen-result-*.yml")
 if err != nil { return nil, noop, err }
 cleanup := func() { _ = os.Remove(stage.Name()) }
 if _, err = stage.Write(content); err == nil { err = stage.Sync() }
 if closeErr := stage.Close(); err == nil { err = closeErr }
 if err != nil { cleanup(); return nil, noop, err }
 reloaded, err := LoadProject(ctx, stage.Name())
 if err != nil { cleanup(); return nil, noop, fmt.Errorf("result Compose cannot be safely loaded") }
 if reloaded.Name != effective.Name || !reflect.DeepEqual(reloaded.Services, effective.Services) || !reflect.DeepEqual(reloaded.Networks, effective.Networks) || !reflect.DeepEqual(reloaded.Volumes, effective.Volumes) || !reflect.DeepEqual(reloaded.Configs, effective.Configs) || !reflect.DeepEqual(reloaded.Secrets, effective.Secrets) {
  cleanup(); return nil, noop, fmt.Errorf("result Compose does not match the effective deployment; use self-contained Compose definitions for selective deployment")
 }
 publish := func() error {
  if err := os.Link(stage.Name(), output); err != nil { return err }
  dir, err := os.Open(filepath.Dir(output))
  if err != nil { return err }; defer dir.Close(); return dir.Sync()
 }
 return publish, cleanup, nil
}

func mergeSelectedSource(current, target []byte, selected []string) ([]byte, error) {
 // Reject cross-document YAML aliases and includes instead of accidentally
 // changing the meaning of a retained service. No environment interpolation.
 var before, after yaml.Node
 for _, input := range []struct{ data []byte; node *yaml.Node }{{current, &before}, {target, &after}} {
  decoder := yaml.NewDecoder(bytes.NewReader(input.data))
  if err := decoder.Decode(input.node); err != nil { return nil, fmt.Errorf("invalid source Compose YAML") }
  if len(input.node.Content) != 1 || input.node.Content[0].Kind != yaml.MappingNode { return nil, fmt.Errorf("expected Compose mapping") }
  if !simpleSource(input.node) { return nil, fmt.Errorf("selective result export does not support YAML aliases, includes, extends or custom tags") }
 }
 oldServices := mappingValue(before.Content[0], "services")
 newServices := mappingValue(after.Content[0], "services")
 if oldServices == nil || newServices == nil || oldServices.Kind != yaml.MappingNode || newServices.Kind != yaml.MappingNode { return nil, fmt.Errorf("expected services mappings") }
 for _, name := range selected {
  replacement := mappingValue(newServices, name)
  if replacement == nil { return nil, fmt.Errorf("selected service is missing from source YAML") }
  found := false
  for i := 0; i < len(oldServices.Content); i += 2 {
   if oldServices.Content[i].Value == name { oldServices.Content[i+1] = replacement; found = true; break }
  }
  if !found { return nil, fmt.Errorf("selected service is missing from current source YAML") }
 }
 return yaml.Marshal(&before)
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
 for i := 0; i < len(node.Content); i += 2 { if node.Content[i].Value == key { return node.Content[i+1] } }
 return nil
}

func simpleSource(node *yaml.Node) bool {
 if node.Kind == yaml.AliasNode || node.Anchor != "" || (node.Tag != "" && len(node.Tag) > 0 && node.Tag[0] == '!' && (len(node.Tag) == 1 || node.Tag[1] != '!')) { return false }
 if node.Kind == yaml.MappingNode {
  for i := 0; i < len(node.Content); i += 2 { switch node.Content[i].Value { case "include", "extends", "<<": return false } }
 }
 for _, child := range node.Content { if !simpleSource(child) { return false } }
 return true
}
