// scratch_test.go covers which directories for temporary files count as those of a worktree's ended sessions.
// Its records are testdata/environment.jsonl with the paths and nothing else replaced.
// That line is cut from the transcript a live session of Claude Code 2.1.358 wrote on 2026-12-30:
// its rendered text is left out and its paths are shortened.

package claudeengine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestEndedScratchDirs_AreThoseOfTheWorktreesEndedSessionsAlone(t *testing.T) {
	tiergate.Require(t, 0)
	// The test sets CLAUDE_CONFIG_DIR, so it does not run in parallel.
	t.Setenv(claudeConfigDirEnv, "")
	const worktree = "/hub/task"
	const recordedScratchpad = "/tmp/claude-1000/s/624318615689/scratchpad"
	recorded, err := os.ReadFile(filepath.Join("testdata", "environment.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	engine, _ := engineWithAccounts(t, "", shuttleengine.Worktree{})
	configDir := filepath.Join(engine.home, claudeConfigDirName)
	project := projectDirUnder(filepath.Join(configDir, projectsDirName), worktree)
	base := t.TempDir()
	root := filepath.Join(base, fmt.Sprintf("claude-%d", os.Getuid()))
	// record returns the transcript line of a session in workingDirectory with its scratchpad in dir, which it makes.
	record := func(workingDirectory, dir string) string {
		t.Helper()
		scratchpad := filepath.Join(dir, scratchpadDirName)
		if err := os.MkdirAll(scratchpad, 0o755); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(strings.NewReplacer(worktree, workingDirectory, recordedScratchpad, scratchpad).Replace(string(recorded)))
	}
	numbered := func(number string) string { return filepath.Join(root, numberedScratchDirName, number) }
	named := func(session string) string { return filepath.Join(root, "-hub-task", session) }

	writeParentTranscript(t, project, "numbered", []string{`{}`, record(worktree, numbered("111")), record("/hub/task/sub", numbered("112"))})
	writeForkTranscript(t, filepath.Join(project, "numbered", subagentsDirName), "agent-a.jsonl", []string{record(worktree, numbered("113"))})
	if err := os.MkdirAll(filepath.Join(named("numbered"), "tasks"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeParentTranscript(t, project, "named", []string{record(worktree, named("named"))})
	writeParentTranscript(t, project, "forked", []string{record("/hub/other", numbered("222")), record("/hub/task-2", numbered("223"))})
	writeParentTranscript(t, project, "odd", []string{
		record(worktree, filepath.Join(root, "s", "word")),
		record(worktree, named("another-session")),
		record(worktree, filepath.Join(base, "s", "333")),
	})
	writeParentTranscript(t, project, "sharing", []string{record(worktree, numbered("444"))})
	writeParentTranscript(t, project, "live", []string{record(worktree, numbered("444")), record(worktree, numbered("445"))})
	start, ok := proc.StartTime(os.Getpid())
	if !ok {
		t.Fatal("proc.StartTime() of the test's own process found none")
	}
	registry := filepath.Join(configDir, sessionsDirName)
	if err := os.MkdirAll(registry, 0o755); err != nil {
		t.Fatal(err)
	}
	writeRegistryEntry(t, registry, "live.json", fmt.Sprintf(`{"pid":%d,"sessionId":"live","procStart":%q}`, os.Getpid(), start))

	got, err := engine.EndedScratchDirs(worktree)

	want := []string{named("named"), named("numbered"), numbered("111"), numbered("112"), numbered("113")}
	slices.Sort(want)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("EndedScratchDirs(%q) = %q, %v; want %q", worktree, got, err, want)
	}
}
