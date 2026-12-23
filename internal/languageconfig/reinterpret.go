// reinterpret.go carries a hub's language.yaml across the renaming of the scribe plugin's per-language skills.

package languageconfig

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// ScribeCodeSkillsReinterpretationID names the change that replaced scribe's comments and build skills in language.yaml.
const ScribeCodeSkillsReinterpretationID = "language-scribe-code-skills"

// commentsSkillPattern matches a `scribe:<language>-comments` skill as a whole name, anywhere in a text.
// Its first group is the name without its ending, and its second the character after the name, if any.
var commentsSkillPattern = regexp.MustCompile(`\b(scribe:[a-z]+)-comments([^A-Za-z0-9-]|$)`)

// codeSkillPattern matches a list entry that is a `scribe:<language>-code` skill.
var codeSkillPattern = regexp.MustCompile(`^scribe:[a-z]+-code$`)

// buildSkillPattern matches a list entry that is a `scribe:<language>-build` skill.
var buildSkillPattern = regexp.MustCompile(`^scribe:[a-z]+-build$`)

// RenameScribeSkills carries a hub's language.yaml across scribe's change of its per-language skills.
// Every `scribe:<language>-comments` in the file, its comments included, becomes `scribe:<language>-code`.
// The skills list then names each such code skill once, and loses each `scribe:<language>-build`.
// It returns one line for the renames and one for the dropped build skills.
// A file that names none of the old skills is returned unchanged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func RenameScribeSkills(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	renames := len(commentsSkillPattern.FindAllIndex(existing, -1))
	renamed := commentsSkillPattern.ReplaceAll(existing, []byte("${1}-code${2}"))
	if renames > 0 {
		rewrote = append(rewrote, fmt.Sprintf(
			"renamed scribe:<language>-comments to scribe:<language>-code, which replaces it; occurrences: %d", renames))
	}

	var document yaml.Node
	if err := yaml.Unmarshal(renamed, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the language config: %w", err)
	}
	key, skills := skillsNode(&document)
	if skills == nil {
		return renamed, rewrote, nil, nil
	}
	var kept []*yaml.Node
	builds := 0
	for _, skill := range skills.Content {
		sameSkill := func(other *yaml.Node) bool { return other.Value == skill.Value }
		switch {
		case buildSkillPattern.MatchString(skill.Value):
			builds++
		case renames > 0 && codeSkillPattern.MatchString(skill.Value) && slices.ContainsFunc(kept, sameSkill):
		default:
			kept = append(kept, skill)
		}
	}
	if len(kept) == len(skills.Content) {
		return renamed, rewrote, nil, nil
	}
	if builds > 0 {
		rewrote = append(rewrote, fmt.Sprintf(
			"dropped scribe:<language>-build from %s, as scribe is retiring its build skills; occurrences: %d",
			configengine.KeyName(moduleName, skillsKey), builds))
	}
	skills.Content = kept
	if len(kept) == 0 {
		// An empty block list is encoded on the line below its key, and a comment on the key line then breaks the file.
		skills.Style = yaml.FlowStyle
		if key.LineComment != "" && skills.LineComment == "" {
			skills.LineComment, key.LineComment = key.LineComment, ""
		}
	}

	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&document); err != nil {
		return nil, nil, nil, fmt.Errorf("write the language config: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, nil, nil, fmt.Errorf("write the language config: %w", err)
	}
	return out.Bytes(), rewrote, nil, nil
}

// skillsNode returns the skills key of a parsed language.yaml and the list it holds.
// Both are nil when the document holds no skills list.
func skillsNode(document *yaml.Node) (key, list *yaml.Node) {
	if document.Kind != yaml.DocumentNode || document.Content[0].Kind != yaml.MappingNode {
		return nil, nil
	}
	entries := document.Content[0].Content
	for i := 0; i+1 < len(entries); i += 2 {
		if entries[i].Value == skillsKey && entries[i+1].Kind == yaml.SequenceNode {
			return entries[i], entries[i+1]
		}
	}
	return nil, nil
}
