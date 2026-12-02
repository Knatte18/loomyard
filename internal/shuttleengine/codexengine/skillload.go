// skillload.go implements Codex's one-turn skill load: the model reads and follows each SKILL.md by absolute path,
// and the rollout that the turn end names says which of those files a tool call of that turn named or printed.
// A skill is a file the model reads, since Codex's own skill discovery outside a repository is untested,
// and a typed `$` opens a popup that takes the next Enter.

package codexengine

import (
	"cmp"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var _ shuttleengine.SkillLoader = (*Codex)(nil)

// defaultSkillLoadTimeout bounds one load turn of the whole skill list.
// A load turn is one short model turn.
const defaultSkillLoadTimeout = 2 * time.Minute

// The folder and file names of a skill in the Claude plugin cache's layout and in a project's skills folder.
const (
	skillsDirName = "skills"
	skillFileName = "SKILL.md"
	// gitEntryName is the entry that marks the root of a repository or worktree.
	gitEntryName = ".git"
)

// DefaultSkillLoadTimeout returns the engine-owned bound on one load turn of the whole skill list.
func (c *Codex) DefaultSkillLoadTimeout() time.Duration {
	return defaultSkillLoadTimeout
}

// SkillLoadMessage returns the one line asking the model to read each skill's SKILL.md by absolute path and follow it.
// The line asks for all of them in one turn, in the order given.
// A skill that neither a skill root nor the anchor's project skills hold is left out of the line,
// and the load check reports it as unknown.
func (c *Codex) SkillLoadMessage(skills []string) string {
	return skillLoadOver(skills, c.skillRoots(), c.dirs.Anchor)
}

// skillLoadOver returns the load line over the SKILL.md files skills have under the already expanded roots or anchor.
func skillLoadOver(skills, roots []string, anchor string) string {
	return skillLoadLine(resolvedSkillPaths(skills, roots, anchor))
}

// ClassifySkillLoad sorts skills into loaded, missing and unknown, from the rollout turnEnd's transcript_path names.
// The latest user message that is a load message starts the turn, and only the tool calls and outputs after it count;
// a load message is recognised by its fixed text, not by the paths it names,
// so a skill file that appeared after the launch does not hide it.
// A skill is unknown when neither a skill root nor the anchor's project skills hold it.
// It is loaded when a call names its skills/<name>/SKILL.md tail.
// It is also loaded when the calls' outputs hold the whole of its SKILL.md.
// A read through a path built in a loop leaves such an output.
// Otherwise it is missing.
// The report is unverified when the rollout cannot be read or holds no load message.
func (c *Codex) ClassifySkillLoad(turnEnd shuttleengine.Event, skills []string) shuttleengine.SkillLoadReport {
	data, err := os.ReadFile(payloadField(turnEnd.Raw, payloadTranscriptPath))
	if err != nil {
		return shuttleengine.SkillLoadReport{}
	}
	roots := c.skillRoots()
	turn, found := readLoadTurn(data)
	if !found {
		return shuttleengine.SkillLoadReport{}
	}
	report := shuttleengine.SkillLoadReport{Verified: true}
	for _, skill := range skills {
		file := skillPath(skill, roots, c.dirs.Anchor)
		switch {
		case file == "":
			report.Unknown = append(report.Unknown, skill)
		case turn.namesPath(skillFileTail(skill)) || turn.printedFile(file):
			report.Loaded = append(report.Loaded, skill)
		default:
			report.Missing = append(report.Missing, skill)
		}
	}
	return report
}

// The fixed texts of the load message: the whole line when no skill file was found;
// the opening before the paths otherwise.
const (
	skillLoadNone    = "No skill file is to be read now. Do nothing else, and reply only `ok`."
	skillLoadOpening = "Read each of these skill files in full now, all in this one turn, in this order, and follow each as standing instructions for the rest of this session: "
)

// skillLoadLine returns the load message over the SKILL.md files at paths.
func skillLoadLine(paths []string) string {
	if len(paths) == 0 {
		return skillLoadNone
	}
	return skillLoadOpening +
		strings.Join(paths, ", ") +
		". Do nothing else, and reply only `ok` followed by the skill names in order."
}

// isSkillLoadMessage reports whether text is a load message, whatever skill files it names.
func isSkillLoadMessage(text string) bool {
	return text == skillLoadNone || strings.HasPrefix(text, skillLoadOpening)
}

// skillRoots returns the codex.skill_roots entries, or none with a Warn when codex.yaml does not load.
func (c *Codex) skillRoots() []string {
	codex, err := LoadConfig(c.dirs)
	if err != nil {
		c.warn("codexengine: codex.yaml did not load, so no skill resolves", "error", err)
		return nil
	}
	return c.expandSkillRoots(codex)
}

// expandSkillRoots returns the codex.skill_roots entries with a leading ~/ expanded;
// it leaves out, with a Warn, each root that resolves to no absolute path.
func (c *Codex) expandSkillRoots(codex Config) []string {
	var roots []string
	for _, root := range codex.SkillRoots {
		expanded, err := expandHomePath("skill_roots", root)
		if err != nil {
			c.warn("codexengine: skill root left out", "error", err)
			continue
		}
		roots = append(roots, expanded)
	}
	return roots
}

// resolvedSkillPaths returns the SKILL.md path of each skill that some root or the anchor holds, in order.
func resolvedSkillPaths(skills, roots []string, anchor string) []string {
	var paths []string
	for _, skill := range skills {
		if found := skillPath(skill, roots, anchor); found != "" {
			paths = append(paths, found)
		}
	}
	return paths
}

// skillPath returns the SKILL.md path of skill.
// A plugin's skill, `<plugin>:<name>`, is found under the first of roots that holds it.
// The layout is the Claude plugin cache's: `<root>/<marketplace>/<plugin>/<version>/skills/<name>/SKILL.md`.
// The newest version is taken.
// A skill named with no plugin is a project skill.
// It is found in the project skills folder of the anchor or of the nearest directory above it that holds one.
// A worktree's rendered skills sit at its anchor.
// It returns "" for a skill that neither holds.
func skillPath(skill string, roots []string, anchor string) string {
	plugin, name, ok := strings.Cut(skill, ":")
	if !ok {
		return projectSkillPath(anchor, skill)
	}
	if plugin == "" || name == "" {
		return ""
	}
	for _, root := range roots {
		matches := skillFiles(root, plugin, name)
		if len(matches) == 0 {
			continue
		}
		return slices.MaxFunc(matches, func(a, b string) int {
			return compareVersions(skillVersion(a), skillVersion(b))
		})
	}
	return ""
}

// projectSkillPath returns the SKILL.md of the project skill name, or "" when no directory holds such a file.
// It looks in anchor and then in each directory above it.
// It stops after the first directory that holds a `.git` entry.
// That is how far a Claude session's skill listing reaches.
func projectSkillPath(anchor, name string) string {
	if anchor == "" || name == "" {
		return ""
	}
	for dir := filepath.Clean(anchor); ; {
		file := filepath.Join(dir, filepath.FromSlash(agentconfig.ProjectSkillsDir), name, skillFileName)
		if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
			return file
		}
		if _, err := os.Stat(filepath.Join(dir, gitEntryName)); err == nil {
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// skillFiles returns the SKILL.md of plugin's skill name in every marketplace and version folder under root.
// The files come in folder order.
// It lists folders rather than globbing, so a root holding a glob metacharacter resolves as written;
// an unreadable folder holds no skill.
func skillFiles(root, plugin, name string) []string {
	var files []string
	marketplaces, _ := os.ReadDir(root)
	for _, marketplace := range marketplaces {
		pluginDir := filepath.Join(root, marketplace.Name(), plugin)
		versions, _ := os.ReadDir(pluginDir)
		for _, version := range versions {
			file := filepath.Join(pluginDir, version.Name(), skillsDirName, name, skillFileName)
			if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
				files = append(files, file)
			}
		}
	}
	return files
}

// skillVersion returns the version folder's name of a SKILL.md path in the plugin cache's layout.
func skillVersion(skillFile string) string {
	return filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(skillFile))))
}

// compareVersions orders two dotted versions field by field, under one total order on fields:
// two numeric fields compare as numbers, a numeric field orders above a text one, and two text fields compare as text.
// A field with a numeric prefix and a suffix, such as a pre-release's 0-beta, is text,
// so a release orders above its pre-release.
// A version that is a prefix of the other orders first.
func compareVersions(a, b string) int {
	aFields, bFields := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(aFields) && i < len(bFields); i++ {
		if order := compareVersionFields(aFields[i], bFields[i]); order != 0 {
			return order
		}
	}
	return cmp.Compare(len(aFields), len(bFields))
}

// compareVersionFields orders two version fields: numbers by value, any number above any text, and text by its bytes.
func compareVersionFields(a, b string) int {
	aNumber, aErr := strconv.ParseUint(a, 10, 64)
	bNumber, bErr := strconv.ParseUint(b, 10, 64)
	switch {
	case aErr == nil && bErr == nil:
		return cmp.Compare(aNumber, bNumber)
	case aErr == nil:
		return 1
	case bErr == nil:
		return -1
	default:
		return strings.Compare(a, b)
	}
}

// skillFileTail returns the path tail that a read of skill's SKILL.md names:
// skills/<name>/SKILL.md, with <name> being what follows the plugin's colon, or the whole skill when it names no plugin.
func skillFileTail(skill string) string {
	name := skill
	if _, afterPlugin, qualified := strings.Cut(skill, ":"); qualified {
		name = afterPlugin
	}
	return path.Join(skillsDirName, name, skillFileName)
}

// Rollout line and payload types the skill load check reads.
const (
	rolloutResponseItem = "response_item"
	payloadMessage      = "message"
	payloadUserMessage  = "user_message"
	roleUser            = "user"
)

// toolCallPayloads are the response item types that carry a tool call and its arguments.
var toolCallPayloads = []string{"function_call", "custom_tool_call", "local_shell_call"}

// toolOutputPayloads are the response item types that carry what a tool call printed.
var toolOutputPayloads = []string{"function_call_output", "custom_tool_call_output"}

// loadTurn is the tool traffic of a rollout after its latest load message.
type loadTurn struct {
	// calls holds the raw payload of every tool call.
	calls []string
	// outputs holds the text of every tool call output.
	outputs []string
}

// namesPath reports whether a tool call of the turn names tail anywhere in its payload.
func (turn loadTurn) namesPath(tail string) bool {
	return slices.ContainsFunc(turn.calls, func(call string) bool { return strings.Contains(call, tail) })
}

// printedFile reports whether one tool call output of the turn holds the whole of the file at the path file.
// The file's content is matched with its surrounding whitespace trimmed;
// an empty or unreadable file is never printed.
func (turn loadTurn) printedFile(file string) bool {
	data, err := os.ReadFile(file)
	content := strings.TrimSpace(string(data))
	if err != nil || content == "" {
		return false
	}
	return slices.ContainsFunc(turn.outputs, func(output string) bool { return strings.Contains(output, content) })
}

// readLoadTurn returns the tool calls and outputs after the latest load message in the rollout data.
// The second result reports whether such a message was found.
// A user message is a response item of role user, its text blocks joined, or a user_message event.
func readLoadTurn(data []byte) (loadTurn, bool) {
	var turn loadTurn
	found := false
	for _, line := range strings.Split(string(data), "\n") {
		var item struct {
			Type    string          `json:"type"`
			Payload json.RawMessage `json:"payload"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &item) != nil {
			continue
		}
		var payload struct {
			Type    string `json:"type"`
			Role    string `json:"role"`
			Message string `json:"message"`
		}
		if json.Unmarshal(item.Payload, &payload) != nil {
			continue
		}
		switch {
		case item.Type == rolloutEventMessage && payload.Type == payloadUserMessage:
			if isSkillLoadMessage(strings.TrimSpace(payload.Message)) {
				turn, found = loadTurn{}, true
			}
		case item.Type == rolloutResponseItem && payload.Type == payloadMessage && payload.Role == roleUser:
			if isSkillLoadMessage(strings.TrimSpace(messageText(item.Payload))) {
				turn, found = loadTurn{}, true
			}
		case item.Type == rolloutResponseItem && found && slices.Contains(toolCallPayloads, payload.Type):
			turn.calls = append(turn.calls, string(item.Payload))
		case item.Type == rolloutResponseItem && found && slices.Contains(toolOutputPayloads, payload.Type):
			turn.outputs = append(turn.outputs, toolOutputText(item.Payload))
		}
	}
	return turn, found
}

// textBlock is one block of a rollout message's content or of a tool call's output.
type textBlock struct {
	Text string `json:"text"`
}

// joinedText returns the text of blocks joined with nothing between them.
func joinedText(blocks []textBlock) string {
	var text strings.Builder
	for _, block := range blocks {
		text.WriteString(block.Text)
	}
	return text.String()
}

// messageText returns the joined text blocks of a message payload, or "" when its content is no list of blocks.
func messageText(payload json.RawMessage) string {
	var message struct {
		Content []textBlock `json:"content"`
	}
	if json.Unmarshal(payload, &message) != nil {
		return ""
	}
	return joinedText(message.Content)
}

// toolOutputText returns what a tool call output payload printed:
// its output string, or its output's text blocks joined.
// It returns "" when the output is neither.
func toolOutputText(payload json.RawMessage) string {
	var item struct {
		Output json.RawMessage `json:"output"`
	}
	if json.Unmarshal(payload, &item) != nil {
		return ""
	}
	var text string
	if json.Unmarshal(item.Output, &text) == nil {
		return text
	}
	var blocks []textBlock
	if json.Unmarshal(item.Output, &blocks) != nil {
		return ""
	}
	return joinedText(blocks)
}
