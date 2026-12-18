// testmain_integration_test.go wires this package's test binary into the hermetic git test environment.
// It installs a detached board sync and an orch notifier once for the binary.
// Both record each call under its board dir.
// It also installs heddle's worktree seam and a test-only reinterpretation of the slack module,
// so every walk renders heddle's file targets, and a walk of a board without that reinterpretation's marker applies it.
// Tests that walk different hubs therefore run in parallel, and each reads only the calls of its own board.

package hubreconcile_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// boardSyncs records the detached board syncs every walk of the binary asks for.
var boardSyncs = &boardSyncRecorder{calls: map[string]int{}}

// orchMail records the orch mail every walk of the binary sends, and answers it as the test of its board set.
var orchMail = &mailRecorder{mailed: map[string][]string{}, answers: map[string]mailAnswer{}}

// uninstallOrchMail reinstates the notifier the process held before the recorder, which is none.
var uninstallOrchMail func()

// TestMain runs HermeticGitEnv before any test spawns git.
// It sets FABRIC_SKIP_PUSH so a commit's detached push child never re-executes the test binary.
// It installs the recording board sync and notifier, heddle's worktree seam and the test-only reinterpretation.
// It then runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Setenv("FABRIC_SKIP_PUSH", "1")
	hubreconcile.SetSpawnBoardSyncForTest(boardSyncs.record)
	uninstallOrchMail = hubreconcile.InstallNotifier(orchMail.send)
	fabricengine.InstallWorktreeSeam(heddleengine.Seam{})
	hubreconcile.SetReinterpretationModulesForTest(func() []configreg.Module {
		modules := configreg.Modules()
		for i := range modules {
			if modules[i].Name == "slack" {
				modules[i].Reinterpretations = []configreg.Reinterpretation{{ID: fakeReinterpretationID, Rewrite: fakeRewrite}}
			}
		}
		return modules
	})
	os.Exit(testmain.Main(m))
}

// fakeReinterpretationID names the test-only reinterpretation of the slack module.
const fakeReinterpretationID = "test-slack-reminder-seconds"

// fakeMarkerRel is the board-relative path of the marker the test-only reinterpretation writes.
func fakeMarkerRel() string {
	return filepath.ToSlash(configengine.ReinterpretedMarkerRel(fakeReinterpretationID))
}

// unmarkReinterpretation commits on board the removal of the test-only reinterpretation's marker,
// so the next walk applies the reinterpretation.
// Every copied hub's board tracks the marker: the walk that wires a hub template runs in this process,
// so a test that does not unmark its board never sees the reinterpretation applied.
func unmarkReinterpretation(t *testing.T, board string) {
	t.Helper()

	gitkit.Git(t, board, "rm", "-q", "--", fakeMarkerRel())
	gitkit.Git(t, board, "commit", "-q", "-m", "fixture: the test-only reinterpretation not yet applied")
}

// fakeRewrite is the test-only reinterpretation of slack.yaml.
// It rewrites a slack.remind_after_min of 10 to 600 and flags a slack.remind_after_min of 0, which it leaves as it is.
func fakeRewrite(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	switch {
	case bytes.Contains(existing, []byte("remind_after_min: 10\n")):
		rewritten = bytes.ReplaceAll(existing, []byte("remind_after_min: 10\n"), []byte("remind_after_min: 600\n"))
		return rewritten, []string{"remind_after_min 10 rewritten to 600"}, nil, nil
	case bytes.Contains(existing, []byte("remind_after_min: 0\n")):
		return existing, nil, []string{"remind_after_min 0 needs a decision; way forward: set it with lym config slack"}, nil
	}
	return existing, nil, nil, nil
}

// boardSyncRecorder counts the detached board syncs asked for, per board dir.
// It is safe for concurrent use.
type boardSyncRecorder struct {
	mu    sync.Mutex
	calls map[string]int
}

// record counts one sync of boardPath and passes it to the real detached sync.
func (r *boardSyncRecorder) record(boardPath string) error {
	r.mu.Lock()
	r.calls[boardPath]++
	r.mu.Unlock()
	return boardengine.SpawnSync(boardPath)
}

// count returns how many detached syncs of boardDir were asked for.
func (r *boardSyncRecorder) count(boardDir string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls[boardDir]
}

// mailAnswer is how the notifier answers a mail: posted unless unposted is set, failing with err when it is non-nil.
type mailAnswer struct {
	unposted bool
	err      error
}

// mailRecorder records the lines mailed to each board's orch.
// It is safe for concurrent use.
type mailRecorder struct {
	mu      sync.Mutex
	mailed  map[string][]string
	answers map[string]mailAnswer
}

// send records line under boardDir and answers as answer set for boardDir, posted by default.
func (r *mailRecorder) send(boardDir, line string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.mailed[boardDir] = append(r.mailed[boardDir], line)
	answer := r.answers[boardDir]
	return !answer.unposted, answer.err
}

// answer makes the notifier answer every later mail to boardDir's orch with answer.
func (r *mailRecorder) answer(boardDir string, answer mailAnswer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answers[boardDir] = answer
}

// lines returns the lines mailed to boardDir's orch, in the order they were sent.
func (r *mailRecorder) lines(boardDir string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.mailed[boardDir])
}
