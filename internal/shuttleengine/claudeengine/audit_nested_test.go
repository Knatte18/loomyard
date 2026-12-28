// audit_nested_test.go covers the inherited history a fork's transcript replays from the session or a subagent.
// A later fork of several carries the spawn calls of the forks before it.
// These tests pin that the audit counts only the fork's own calls and names the subagent that spawned it.

package claudeengine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// nestedReport renders one assistant transcript line holding a final text report.
const nestedReport = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Report."}]}}`

// The tool calls of the general-purpose subagent that spawns two forks in turn.
var (
	spawnerMainSpawn = nestedToolUse("toolu_MainSpawn", "Agent", `{"subagent_type":"general-purpose","prompt":"p"}`)
	spawnerBash      = nestedToolUse("toolu_SpawnerBash", "Bash", `{"command":"git commit -am spawner"}`)
	spawnerFirstFork = nestedToolUse("toolu_FirstFork", "Agent", `{"subagent_type":"fork","prompt":"first"}`)
	spawnerLastFork  = nestedToolUse("toolu_LastFork", "Agent", `{"subagent_type":"fork","prompt":"last"}`)
)

// The session's own calls that its directly spawned fork replays.
var (
	sessionBash       = nestedToolUse("toolu_SessionBash", "Bash", `{"command":"git commit -am session"}`)
	sessionOtherSpawn = nestedToolUse("toolu_SessionOtherSpawn", "Agent", `{"subagent_type":"fork","prompt":"other"}`)
)

func TestAuditForks_SubagentForkCountsOnlyItsOwnCalls(t *testing.T) {
	// It runs sequentially because it sets HOME.
	tiergate.Require(t, 0)
	sessionID, workdir := writeNestedLayout(t)
	assertNestedAudit(t, []string{sessionID}, workdir, 2)
	// The same work split over two session ids reads the same, with the one spawn call only the earlier id holds.
	assertNestedAudit(t, []string{splitNestedLayout(t, sessionID, workdir), sessionID}, workdir, 3)
}

// splitNestedLayout gives the session of writeNestedLayout an earlier id and returns that id.
// The earlier session holds every call of the later one, and one spawn call the later one lacks.
// It alone holds the transcripts of agent-gp and agent-first, and it holds agent-direct's from before its own work.
func splitNestedLayout(t *testing.T, sessionID, workdir string) string {
	t.Helper()
	const earlierID = "sess-nested-earlier"
	projectDir := filepath.Join(os.Getenv("HOME"), ".claude", "projects", encodeForTest(workdir))
	writeParentTranscript(t, projectDir, earlierID, []string{
		nestedToolUse("toolu_EarlierSpawn", "Agent", `{"subagent_type":"fork","prompt":"earlier"}`),
		spawnerMainSpawn, sessionBash, sessionOtherSpawn,
	})
	earlier := filepath.Join(projectDir, earlierID, "subagents")
	writeForkTranscript(t, earlier, "agent-direct.jsonl", []string{sessionBash, sessionOtherSpawn})
	for _, name := range []string{"agent-gp.jsonl", "agent-gp.meta.json", "agent-first.jsonl", "agent-first.meta.json"} {
		if err := os.Rename(filepath.Join(projectDir, sessionID, "subagents", name), filepath.Join(earlier, name)); err != nil {
			t.Fatalf("move %s to the earlier session: %v", name, err)
		}
	}
	return earlierID
}

// assertNestedAudit checks the audit of writeNestedLayout's work, recorded under sessionIDs.
func assertNestedAudit(t *testing.T, sessionIDs []string, workdir string, wantSpawnCalls int) {
	t.Helper()
	audit, err := New().AuditForks(sessionIDs, workdir)
	if err != nil {
		t.Fatalf("AuditForks(%v) error: %v", sessionIDs, err)
	}
	if audit.SpawnCalls != wantSpawnCalls || len(audit.ParentBashCommands) != 1 {
		t.Errorf("AuditForks(%v) SpawnCalls = %d, ParentBashCommands = %v; want %d and one command", sessionIDs, audit.SpawnCalls, audit.ParentBashCommands, wantSpawnCalls)
	}
	type want struct {
		agentCalls   int
		reads        int
		bashCommands int
		// spawner is the file name of the spawning subagent's transcript, "" for the session.
		spawner string
	}
	wants := map[string]want{
		"agent-direct.jsonl": {agentCalls: 0, reads: 1, bashCommands: 0},
		"agent-gp.jsonl":     {agentCalls: 2, reads: 0, bashCommands: 1},
		"agent-first.jsonl":  {agentCalls: 0, reads: 1, bashCommands: 0, spawner: "agent-gp.jsonl"},
		"agent-last.jsonl":   {agentCalls: 1, reads: 1, bashCommands: 0, spawner: "agent-gp.jsonl"},
	}
	if len(audit.Forks) != len(wants) {
		t.Fatalf("len(Forks) = %d; want %d", len(audit.Forks), len(wants))
	}
	paths := map[string]string{}
	for _, report := range audit.Forks {
		paths[filepath.Base(report.TranscriptPath)] = report.TranscriptPath
	}
	for _, report := range audit.Forks {
		name := filepath.Base(report.TranscriptPath)
		w, ok := wants[name]
		if !ok {
			t.Errorf("unexpected fork transcript %q", name)
			continue
		}
		if report.AgentCalls != w.agentCalls {
			t.Errorf("%s AgentCalls = %d; want %d", name, report.AgentCalls, w.agentCalls)
		}
		if got := report.ToolCalls["Read"]; got != w.reads {
			t.Errorf(`%s ToolCalls["Read"] = %d; want %d`, name, got, w.reads)
		}
		if len(report.BashCommands) != w.bashCommands {
			t.Errorf("%s BashCommands = %v; want %d command(s)", name, report.BashCommands, w.bashCommands)
		}
		wantSpawner := paths[w.spawner]
		if report.SpawnerTranscriptPath != wantSpawner {
			t.Errorf("%s SpawnerTranscriptPath = %q; want %q", name, report.SpawnerTranscriptPath, wantSpawner)
		}
		if !report.ReportReturned {
			t.Errorf("%s ReportReturned = false; want true", name)
		}
	}
}

func TestAuditForks_MissingSpawningSubagentTranscriptErrors(t *testing.T) {
	// Without the spawning subagent's transcript, a fork's inherited history cannot be told from its own calls.
	// It runs sequentially because it sets HOME.
	tiergate.Require(t, 0)
	sessionID, workdir := writeNestedLayout(t)
	projectDir := filepath.Join(os.Getenv("HOME"), ".claude", "projects", encodeForTest(workdir))
	if err := os.Remove(filepath.Join(projectDir, sessionID, "subagents", "agent-gp.jsonl")); err != nil {
		t.Fatalf("remove spawning transcript: %v", err)
	}

	_, err := New().AuditForks([]string{sessionID}, workdir)
	if err == nil || !strings.Contains(err.Error(), "agent-gp.jsonl") {
		t.Errorf("AuditForks() error = %v; want an error naming agent-gp.jsonl", err)
	}
	if errors.Is(err, fs.ErrNotExist) {
		t.Errorf("errors.Is(%v, fs.ErrNotExist) = true; want false", err)
	}
}
