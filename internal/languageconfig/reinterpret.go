// reinterpret.go carries a hub's language.yaml across each change of what its values mean:
// the renaming of the scribe plugin's per-language skills, and a run loading only the skills of its task's languages.

package languageconfig

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/langtable"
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

// SkillsPerTaskReinterpretationID names the change that tied the language skills a run loads to its task.
const SkillsPerTaskReinterpretationID = "language-skills-follow-the-task"

// FlagSkillsOfSeveralLanguages flags a skills list of a hub language.yaml that holds skills of several languages.
// A run used to load each of them in every session, and now loads a language's skills only when its task touches it.
// The file is never rewritten, since the list is a valid choice under the new meaning.
// The flagged line names the way forward.
// A list with the skills of at most one language, or a file with no list, is returned with nothing flagged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func FlagSkillsOfSeveralLanguages(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the language config: %w", err)
	}
	_, skills := skillsNode(&document)
	if skills == nil {
		return existing, nil, nil, nil
	}
	var languages []string
	for _, row := range langtable.Shipped().Rows() {
		serves := func(skill *yaml.Node) bool { return slices.Contains(row.Session.Skills, skill.Value) }
		if slices.ContainsFunc(skills.Content, serves) {
			languages = append(languages, row.Name)
		}
	}
	if len(languages) < 2 {
		return existing, nil, nil, nil
	}
	return existing, nil, []string{fmt.Sprintf(
		"%s lists skills of several languages (%s), and a run now loads those of a language only when its task touches it; "+
			"way forward: to load a skill in every session of a role, list it under that role in agents.skills with `lym config agents` from the prime",
		configengine.KeyName(moduleName, skillsKey), strings.Join(languages, ", "))}, nil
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
