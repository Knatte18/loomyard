// skillload_test.go pins the skill load: the lookup of a skill's SKILL.md under the skill roots and the load line.
// It also pins the classification from a rollout.

package codexengine

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSkillPath pins that the lookup returns the newest version under the first root holding the skill.
// A skill that names no plugin is found among the anchor's project skills.
// It returns none for a skill that neither holds.
// The newest is the highest number field by field;
// a number orders above text, so a release beats its pre-release and a hash-named folder,
// and a set of versions that would cycle under a mixed comparison still yields one answer.
// A root holding a glob metacharacter resolves as written.
func TestSkillPath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	first, second, third := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "root[1]")
	writeSkill(t, first, "market", "scribe", "1.9.0", "prose")
	newest := writeSkill(t, first, "market", "scribe", "1.10.0", "prose")
	writeSkill(t, second, "market", "scribe", "2.0.0", "prose")
	onlySecond := writeSkill(t, second, "market", "ly", "0.1", "board")
	release := writeSkill(t, third, "market", "versions", "1.0.0", "prose")
	writeSkill(t, third, "market", "versions", "1.0.0-beta", "prose")
	writeSkill(t, third, "market", "versions", "abc123", "prose")
	ten := writeSkill(t, third, "market", "cycle", "10", "prose")
	writeSkill(t, third, "market", "cycle", "2", "prose")
	writeSkill(t, third, "market", "cycle", "1a", "prose")
	roots := []string{first, second, third}
	anchor := t.TempDir()
	project := filepath.Join(anchor, ".claude", "skills", "board-policy", skillFileName)
	mkdirAll(t, filepath.Dir(project))
	writeFile(t, project, skillBody("board-policy"))

	tests := []struct {
		skill string
		want  string
	}{
		{"scribe:prose", newest},
		{"ly:board", onlySecond},
		{"versions:prose", release},
		{"cycle:prose", ten},
		{"scribe:absent", ""},
		{"prose", ""},
		{"board-policy", project},
	}
	for _, tt := range tests {
		if got := skillPath(tt.skill, roots, anchor); got != tt.want {
			t.Errorf("skillPath(%q) = %q; want %q", tt.skill, got, tt.want)
		}
	}
}

// TestSkillPath_ProjectSkillAboveTheAnchor pins that a project skill is found in a directory above the anchor.
// The search stops at the repository root.
func TestSkillPath_ProjectSkillAboveTheAnchor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	outer := t.TempDir()
	outside := filepath.Join(outer, ".claude", "skills", "outside", skillFileName)
	mkdirAll(t, filepath.Dir(outside))
	writeFile(t, outside, skillBody("outside"))
	repo := filepath.Join(outer, "repo")
	mkdirAll(t, filepath.Join(repo, ".git"))
	inside := filepath.Join(repo, ".claude", "skills", "inside", skillFileName)
	mkdirAll(t, filepath.Dir(inside))
	writeFile(t, inside, skillBody("inside"))
	anchor := filepath.Join(repo, "sub", "deeper")
	mkdirAll(t, anchor)

	if got := skillPath("inside", nil, anchor); got != inside {
		t.Errorf("skillPath(inside) = %q; want %q", got, inside)
	}
	if got := skillPath("outside", nil, anchor); got != "" {
		t.Errorf("skillPath(outside) = %q; want none, as it lies above the repository root", got)
	}
}

// TestSkillLoadMessage_WarnsOnceWhenCodexYamlDoesNotLoad pins that a codex.yaml that does not load resolves no skill.
// It logs one Warn.
func TestSkillLoadMessage_WarnsOnceWhenCodexYamlDoesNotLoad(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	repo := newRepoFixture(t)
	anchor, _ := repo.addWorktree(t, "wt")
	repo.writeCodexLayer(t, anchor, "skill_roots: [\n")
	engine, warnings := newEngine(anchor)

	if got := engine.SkillLoadMessage([]string{"scribe:prose"}); strings.Contains(got, skillFileName) {
		t.Errorf("SkillLoadMessage() = %q; want a line naming no file", got)
	}
	if got := warnings.String(); strings.Count(got, "\n") != 0 || !strings.Contains(got, "did not load") {
		t.Errorf("warnings = %q; want exactly one naming that codex.yaml did not load", got)
	}
}

// TestClassifySkillLoad pins the load line and the classification from a rollout.
// The load line names each found skill's path in order, on one line, and leaves an unfound one out.
// A skill version written after the line was sent leaves the report verified.
// A tool call of any call payload type after the load message naming a skill's tail loads it,
// and a call before the message does not.
// A tool call output after the message holding the whole SKILL.md loads it too, as a read through a built path leaves;
// one holding part of the file, or one before the message, does not.
// A repeated load message restarts the count, and a truncated line is skipped.
// A skill no root holds is unknown, and an unreadable rollout or one without the load message is unverified.
func TestClassifySkillLoad(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := t.TempDir()
	prose := writeSkill(t, root, "market", "scribe", "1.0.0", "prose")
	testingSkill := writeSkill(t, root, "market", "scribe", "1.0.0", "testing")
	engine := skillEngine(t, root)
	skills := []string{"scribe:prose", "scribe:testing", "scribe:absent"}
	message := engine.SkillLoadMessage(skills)
	if !strings.Contains(message, ": "+prose+", "+testingSkill+". ") || strings.Contains(message, "absent") || strings.Contains(message, "\n") {
		t.Errorf("SkillLoadMessage() = %q; want one line naming %s then %s and no absent skill", message, prose, testingSkill)
	}

	tests := []struct {
		name  string
		lines []string
		want  shuttleengine.SkillLoadReport
	}{
		{
			name:  "ReadAfterTheMessage",
			lines: []string{rolloutUserItem(message), rolloutExecCall("cat " + prose), rolloutExecCall("sed -n 1,200p " + testingSkill)},
			want:  shuttleengine.SkillLoadReport{Verified: true, Loaded: []string{"scribe:prose", "scribe:testing"}, Unknown: []string{"scribe:absent"}},
		},
		{
			name:  "ReadBeforeTheMessage",
			lines: []string{rolloutExecCall("cat " + testingSkill), rolloutStringOutput(skillBody("testing")), rolloutUserEvent(message), rolloutExecCall("cat " + prose)},
			want:  shuttleengine.SkillLoadReport{Verified: true, Loaded: []string{"scribe:prose"}, Unknown: []string{"scribe:absent"}, Missing: []string{"scribe:testing"}},
		},
		{
			name: "ReadThroughABuiltPath",
			lines: []string{
				rolloutUserItem(message),
				rolloutScriptCall("for (const name of [\"prose\",\"testing\"]) { await tools.exec_command({cmd: `cat " + root + "/market/scribe/1.0.0/skills/${name}/SKILL.md`}); }"),
				rolloutBlocksOutput("Script completed\nOutput:\n# pro", "se\n\nThe rules of prose.\n"),
				rolloutStringOutput(skillBody("testing")),
			},
			want: shuttleengine.SkillLoadReport{Verified: true, Loaded: []string{"scribe:prose", "scribe:testing"}, Unknown: []string{"scribe:absent"}},
		},
		{
			name:  "PartialOutputDoesNotLoad",
			lines: []string{rolloutUserItem(message), rolloutStringOutput("# testing\n")},
			want:  shuttleengine.SkillLoadReport{Verified: true, Unknown: []string{"scribe:absent"}, Missing: []string{"scribe:prose", "scribe:testing"}},
		},
		{
			name:  "CustomToolAndLocalShellCalls",
			lines: []string{rolloutUserItem(message), rolloutToolCall("custom_tool_call", "cat "+prose), rolloutToolCall("local_shell_call", "cat "+testingSkill)},
			want:  shuttleengine.SkillLoadReport{Verified: true, Loaded: []string{"scribe:prose", "scribe:testing"}, Unknown: []string{"scribe:absent"}},
		},
		{
			name:  "RepeatedLoadMessageRestartsTheCount",
			lines: []string{rolloutUserItem(message), rolloutExecCall("cat " + prose), rolloutStringOutput(skillBody("prose")), rolloutUserEvent(message), rolloutExecCall("cat " + testingSkill)},
			want:  shuttleengine.SkillLoadReport{Verified: true, Loaded: []string{"scribe:testing"}, Unknown: []string{"scribe:absent"}, Missing: []string{"scribe:prose"}},
		},
		{
			name:  "TruncatedLineIsSkipped",
			lines: []string{rolloutUserItem(message), `{"type":"response_item","payload":{"type":"function_c`, rolloutExecCall("cat " + prose)},
			want:  shuttleengine.SkillLoadReport{Verified: true, Loaded: []string{"scribe:prose"}, Unknown: []string{"scribe:absent"}, Missing: []string{"scribe:testing"}},
		},
		{
			name:  "NoLoadMessage",
			lines: []string{rolloutUserItem("something else"), rolloutExecCall("cat " + prose)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rollout := writeRollout(t, tt.lines...)
			got := engine.ClassifySkillLoad(shuttleengine.Event{Raw: []byte(`{"hook_event_name":"Stop","transcript_path":"` + rollout + `"}`)}, skills)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ClassifySkillLoad() = %+v; want %+v", got, tt.want)
			}
		})
	}
	// A newer version written after the line was sent: the line is recognised by its fixed text, not by its paths.
	writeSkill(t, root, "market", "scribe", "2.0.0", "prose")
	sent := writeRollout(t, rolloutUserItem(message), rolloutExecCall("cat "+prose))
	if got := engine.ClassifySkillLoad(shuttleengine.Event{Raw: []byte(`{"transcript_path":"` + sent + `"}`)}, skills); !got.Verified || !reflect.DeepEqual(got.Loaded, []string{"scribe:prose"}) {
		t.Errorf("ClassifySkillLoad() after a newer version = %+v; want it verified with scribe:prose loaded", got)
	}
	if got := engine.ClassifySkillLoad(shuttleengine.Event{Raw: []byte(`{"transcript_path":"/absent/rollout.jsonl"}`)}, skills); got.Verified {
		t.Errorf("ClassifySkillLoad() over an absent rollout = %+v; want unverified", got)
	}
}
