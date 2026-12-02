// reinterpret.go carries a hub's own fabric.warp_exclude across a release that adds paths to the template's list.

package fabricengine

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// TemplateExcludePathsReinterpretationID names the change that added a skill's file to the template's exclude list.
const TemplateExcludePathsReinterpretationID = "fabric-warp-exclude-template-paths"

// AddTemplateExcludePaths carries a hub fabric.yaml that sets its own fabric.warp_exclude across a release.
// The release adds paths to the template's list.
// Each path of the template's list that the hub's list lacks is appended to it, and the rewrite line names those paths.
// Without them a file lym renders at a worktree's anchor is left unwritten, since the exclude list does not cover it.
// A file that sets no fabric.warp_exclude takes the template's list and is returned unchanged.
// A file whose list holds every path of the template's is returned unchanged too.
// The worktrees argument is unused, as the rewrite judges the file alone.
func AddTemplateExcludePaths(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the fabric config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	root := document.Content[0]
	var list *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == ExcludeListKey {
			list = root.Content[i+1]
			break
		}
	}
	if list == nil || list.Kind != yaml.ScalarNode {
		return existing, nil, nil, nil
	}
	var template Config
	if err := yaml.Unmarshal([]byte(ConfigTemplate()), &template); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the fabric template: %w", err)
	}
	// A null list keeps its source text, such as "~", in Value, which is no path.
	var held []string
	if list.ShortTag() != "!!null" {
		held = strings.Fields(list.Value)
	}
	var missing []string
	for _, path := range template.WarpExcludePaths() {
		if !slices.Contains(held, path) {
			missing = append(missing, path)
		}
	}
	if len(missing) == 0 {
		return existing, nil, nil, nil
	}
	list.Value = strings.Join(append(held, missing...), " ")
	// A null list keeps its !!null tag otherwise, and the encoder then writes the tag out, which the strict load refuses.
	list.Tag = "!!str"
	list.Style = 0
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&document); err != nil {
		return nil, nil, nil, fmt.Errorf("write the fabric config: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, nil, nil, fmt.Errorf("write the fabric config: %w", err)
	}
	return out.Bytes(), []string{fmt.Sprintf("added %s to %s, the paths of the files lym renders at every worktree's anchor",
		strings.Join(missing, " "), configengine.KeyName("fabric", ExcludeListKey))}, nil, nil
}
