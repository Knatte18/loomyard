// audit_test.go covers AuditForks end to end against a fake ~/.claude/projects layout built under t.TempDir().
// It asserts the parent-transcript spawn tally and each fork's ForkReport fields.
// It also covers the missing-parent-transcript error and the path encoding that projectDirUnder derives.

package claudeengine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// copyFixture copies the named testdata fixture to dest, creating dest's parent directory as needed.
func copyFixture(t *testing.T, name, dest string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %q: %v", name, err)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(dest), err)
	}
	if err := os.WriteFile(dest, data, 0o644); err != nil {
		t.Fatalf("write %q: %v", dest, err)
	}
}

func TestAuditForks_FullLayout(t *testing.T) {
	tiergate.Require(t, 0)
	home := t.TempDir()
	t.Setenv("HOME", home)

	// a space exercises the non-alnum encoding
	workdir := "/home/op/work dir"
	sessionID := "sess-full"
	projectDir := filepath.Join(home, ".claude", "projects", encodeForTest(workdir))

	copyFixture(t, "parent-spawns.jsonl", filepath.Join(projectDir, sessionID+".jsonl"))
	// Named so os.ReadDir's sorted order matches this test's forks[N] indexing.
	copyFixture(t, "fork-clean.jsonl", filepath.Join(projectDir, sessionID, "subagents", "01-clean.jsonl"))
	copyFixture(t, "fork-nested-agent.jsonl", filepath.Join(projectDir, sessionID, "subagents", "02-nested-agent.jsonl"))
	copyFixture(t, "fork-mutating.jsonl", filepath.Join(projectDir, sessionID, "subagents", "03-mutating.jsonl"))

	c := New()
	audit, err := c.AuditForks([]string{"sess-without-transcript", sessionID}, workdir)
	if err != nil {
		t.Fatalf("AuditForks() error: %v", err)
	}

	if audit.SpawnCalls != 2 {
		t.Errorf("SpawnCalls = %d; want 2 (two Agent tool_use entries in parent-spawns.jsonl)", audit.SpawnCalls)
	}
	if audit.NamedSpawns != 1 || audit.NamedForkSpawns != 1 {
		t.Errorf("NamedSpawns/NamedForkSpawns = %d/%d; want 1/1 (only the second spawn carries a name, and it is a fork)",
			audit.NamedSpawns, audit.NamedForkSpawns)
	}
	if len(audit.Forks) != 3 {
		t.Fatalf("len(Forks) = %d; want 3", len(audit.Forks))
	}

	clean, nested, mutating := audit.Forks[0], audit.Forks[1], audit.Forks[2]

	if !strings.HasSuffix(clean.TranscriptPath, "01-clean.jsonl") {
		t.Errorf("Forks[0].TranscriptPath = %q; want it to name 01-clean.jsonl", clean.TranscriptPath)
	}
	if clean.AgentCalls != 0 || clean.WriteCalls != 0 {
		t.Errorf("clean fork AgentCalls/WriteCalls = %d/%d; want 0/0", clean.AgentCalls, clean.WriteCalls)
	}
	if len(clean.BashCommands) != 0 {
		t.Errorf("clean fork BashCommands = %v; want none", clean.BashCommands)
	}
	if clean.ToolCalls["Read"] != 1 || clean.ToolCalls["Grep"] != 1 {
		t.Errorf("clean fork ToolCalls = %v; want Read:1, Grep:1", clean.ToolCalls)
	}
	if !clean.ReportReturned {
		t.Error("clean fork ReportReturned = false; want true (ends with a non-empty final assistant message)")
	}

	if nested.AgentCalls != 1 {
		t.Errorf("nested-agent fork AgentCalls = %d; want 1", nested.AgentCalls)
	}
	if nested.ToolCalls["Agent"] != 1 || nested.ToolCalls["Read"] != 1 {
		t.Errorf("nested-agent fork ToolCalls = %v; want Read:1, Agent:1", nested.ToolCalls)
	}
	if !nested.ReportReturned {
		t.Error("nested-agent fork ReportReturned = false; want true")
	}

	if mutating.WriteCalls != 1 {
		t.Errorf("mutating fork WriteCalls = %d; want 1", mutating.WriteCalls)
	}
	if len(mutating.WritePaths) != 1 || mutating.WritePaths[0] != "/tmp/repo/notes.md" {
		t.Errorf("mutating fork WritePaths = %v; want [\"/tmp/repo/notes.md\"]", mutating.WritePaths)
	}
	if want := []string{"git commit -am 'oops'", "touch refused.md"}; !slices.Equal(mutating.BashCommands, want) {
		t.Errorf("mutating fork BashCommands = %v; want %v", mutating.BashCommands, want)
	}
	if want := []int{1}; !slices.Equal(mutating.RefusedBashCalls, want) {
		t.Errorf("mutating fork RefusedBashCalls = %v; want %v", mutating.RefusedBashCalls, want)
	}
	if mutating.ToolCalls["Write"] != 1 || mutating.ToolCalls["Edit"] != 1 || mutating.ToolCalls["Bash"] != 2 {
		t.Errorf("mutating fork ToolCalls = %v; want Write:1, the refused Edit:1 and Bash:2", mutating.ToolCalls)
	}
	if mutating.ReportReturned {
		t.Error("mutating fork ReportReturned = true; want false (transcript ends with a tool_result, no final text message)")
	}
}

func TestAuditForks_FreshSubagentReadFromMeta(t *testing.T) {
	tiergate.Require(t, 0)
	// Not parallel: each row sets HOME.
	tests := []struct {
		name string
		meta string
		want bool
	}{
		{"Fork", forkMeta, false},
		{"GeneralPurposeSubagent", `{"agentType":"general-purpose","toolUseId":"toolu_01Fresh","spawnDepth":1}`, true},
		{"ForkTypeWithoutForkFlag", `{"agentType":"fork","toolUseId":"toolu_01Fork"}`, false},
		{"ForkFlagWithoutAgentType", `{"isFork":true,"toolUseId":"toolu_01Fork"}`, false},
		{"ForkFlagWithOtherAgentType", `{"isFork":true,"agentType":"general-purpose","toolUseId":"toolu_01Fork"}`, false},
		{"ToolUseIDOnlyReadsAsFork", `{"toolUseId":"toolu_01Unknown"}`, false},
		{"EmptyObjectReadsAsFork", `{}`, false},
		{"NullReadsAsFork", `null`, false},
		{"NoMetaReadsAsFork", "", false},
		{"UnparseableMetaReadsAsFork", "{", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			workdir := "/home/op/fresh-subagent"
			sessionID := "sess-fresh"
			projectDir := filepath.Join(home, ".claude", "projects", encodeForTest(workdir))
			copyFixture(t, "parent-spawns.jsonl", filepath.Join(projectDir, sessionID+".jsonl"))
			subagents := filepath.Join(projectDir, sessionID, "subagents")
			copyFixture(t, "fork-spawn-boundary.jsonl", filepath.Join(subagents, "agent-a1.jsonl"))
			if tt.meta != "" {
				if err := os.WriteFile(filepath.Join(subagents, "agent-a1.meta.json"), []byte(tt.meta), 0o644); err != nil {
					t.Fatalf("write meta.json: %v", err)
				}
			}

			audit, err := New().AuditForks([]string{sessionID}, workdir)
			if err != nil {
				t.Fatalf("AuditForks() error: %v", err)
			}
			if len(audit.Forks) != 1 {
				t.Fatalf("len(Forks) = %d; want 1", len(audit.Forks))
			}
			if got := audit.Forks[0].FreshSubagent; got != tt.want {
				t.Errorf("AuditForks().Forks[0].FreshSubagent = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestAuditForks_MissingParentTranscriptErrors(t *testing.T) {
	tiergate.Require(t, 0)
	home := t.TempDir()
	t.Setenv("HOME", home)

	c := New()
	_, err := c.AuditForks([]string{"sess-absent"}, "/home/op/never-ran")
	// Without the parent transcript there is no way to know what the session spawned.
	if err == nil {
		t.Fatal("AuditForks() with no parent transcript on disk = nil error; want an error")
	}
}

//testtiming:keep pins the literal encoding of a backslash-and-space path, which its covering test computes through its own reimplementation of the encoding
func TestClaudeProjectDirFor_EncodesNonAlnumBytes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	projects := t.TempDir()

	got := projectDirUnder(projects, `C:\a b\c`)
	want := filepath.Join(projects, "C--a-b-c")
	if got != want {
		t.Errorf("projectDirUnder(%q) = %q; want %q", `C:\a b\c`, got, want)
	}
}

// encodeForTest returns workdir with each non-alphanumeric byte replaced by '-'.
// It repeats the encoding here, so that a test's expected directory does not depend on the code under test.
func encodeForTest(workdir string) string {
	encoded := []byte(workdir)
	for i, b := range encoded {
		isAlnum := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
		if !isAlnum {
			encoded[i] = '-'
		}
	}
	return string(encoded)
}
