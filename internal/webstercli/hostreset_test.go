// hostreset_test.go covers a confined session's report-head reset run on the host, over a real hub and both origins.
// The run moves the pair's own branch only, and it refuses what that session could have planted.

package webstercli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/hostrunkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// The second branch of each repository, which a run must leave alone, and the session Master ran under.
const (
	hostResetSecondBranch  = "second"
	hostResetSecondRecords = "second-records"
	hostResetMasterSession = "master-session"
)

// hostResetRefusalDeadline bounds a tented verb that must refuse before it takes any lock.
const hostResetRefusalDeadline = 30 * time.Second

// hostResetFixture is a pair whose code and records origins hold its branches and a second branch each.
// It has a batch in flight whose report names head, one commit past start.
type hostResetFixture struct {
	location      *lymcwd.Location
	start, head   string
	codeOrigin    string
	recordsOrigin string
}

// newHostResetFixture copies a hub holding one pair and pushes a batch and one later commit on the pair's branch.
// It seeds state.json, the batch's report and Master's transcript as ResetForTent reads them.
// The second code branch is pushed and then holds one more, unpushed, commit.
// It sets HOME and XDG_STATE_HOME, so the calling test is not parallel.
func newHostResetFixture(t *testing.T) *hostResetFixture {
	t.Helper()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
	checkout := h.PairCodeWorktree(hubforge.TemplatePairSlug)
	records := h.PairRecordsSibling(hubforge.TemplatePairSlug)
	loc, err := lymcwd.ResolveWorktree(checkout)
	if err != nil {
		t.Fatalf("ResolveWorktree(%s): %v", checkout, err)
	}
	branch := gitkit.CurrentBranch(t, checkout)

	start := gitkit.RevParse(t, checkout, "HEAD")
	head := gitkit.CommitFile(t, checkout, "work.txt", "work", "batch work")
	gitkit.CommitFile(t, checkout, "later.txt", "later", "later commit")
	gitkit.Git(t, checkout, "push", "-q", "origin", branch)

	gitkit.Git(t, checkout, "switch", "-q", "-c", hostResetSecondBranch)
	gitkit.CommitFile(t, checkout, "second.txt", "pushed", "second branch")
	gitkit.Git(t, checkout, "push", "-q", "origin", hostResetSecondBranch)
	gitkit.CommitFile(t, checkout, "second.txt", "unpushed", "unpushed on the second branch")
	gitkit.Git(t, checkout, "switch", "-q", branch)

	gitkit.Git(t, records, "branch", "-q", hostResetSecondRecords)
	gitkit.Git(t, records, "push", "-q", "origin", hostResetSecondRecords)

	geom := hubgeom.WebsterGeometry(loc)
	state := &websterengine.State{
		MasterSessionID: hostResetMasterSession,
		State:           runplan.State{Batches: map[int]*websterengine.BatchState{1: {Slug: "only", Kind: "fork", StartSHA: start}}},
	}
	if err := websterengine.SaveState(geom.WebsterDir, geom.ScratchDir, state); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	if err := os.MkdirAll(geom.ReportsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	report := &runplan.Report{Status: runplan.ReportStatusOK, HeadSHA: head}
	if err := runplan.WriteReport(filepath.Join(geom.ReportsDir, websterengine.ReportFileName(1, "only")), report); err != nil {
		t.Fatalf("WriteReport: %v", err)
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	for _, dir := range []string{filepath.Join(home, ".local", "state", "lym"), filepath.Join(home, ".local", "state", "tenter"), filepath.Join(home, ".config", "git")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeHostResetFile(t, filepath.Join(home, ".gitconfig"), "[user]\n\tname = Test\n\temail = test@test.com\n")
	hostrunkit.WriteMasterTranscript(t, home, loc.AnchorPath(), hostResetMasterSession)

	return &hostResetFixture{location: loc, start: start, head: head, codeOrigin: h.CodeBare, recordsOrigin: h.RecordsBare}
}

// writeHostResetFile writes content to path, making its directories.
func writeHostResetFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// plantHostResetLink replaces path with a link to a copy of its content outside every worktree.
// It puts the file back when the test ends.
// It returns the copy's path.
func plantHostResetLink(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target")
	writeHostResetFile(t, target, string(content))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		writeHostResetFile(t, path, string(content))
	})
	return target
}

// It sets HOME, XDG_STATE_HOME and PATH, which are process-wide, so neither it nor its subtests run in parallel.
// The subtests run in order on one pair, each from the state the one before left.
func TestResetForTent_MovesOnlyTheOwnBranch(t *testing.T) {
	tiergate.Require(t, 1)

	// The build of tenter needs the real HOME, so it comes before the fixture's own.
	tenter := lymbin.InstallTenter(t)
	fx := newHostResetFixture(t)
	t.Setenv(tenting.InsideEnv, "")
	lymbin.ApproveTenter(t, tenter, hostrunkit.InstallHostGitPolicy(t, fx.location.HubPath))

	checkout := fx.location.WorktreePath()
	geom := hubgeom.WebsterGeometry(fx.location)
	records := fabricengine.RecordsWorktree(fx.location)
	branch := gitkit.CurrentBranch(t, checkout)
	recordsBranch := gitkit.CurrentBranch(t, records)

	originTip := func(t *testing.T, origin, name string) string {
		t.Helper()
		return gitkit.RevParse(t, origin, "refs/heads/"+name)
	}
	// reset runs the host's reset of batch 1 and returns its decoded envelope.
	reset := func(t *testing.T) (map[string]any, error) {
		t.Helper()
		answer, runErr := ResetForTent(fx.location, 1)
		var envelope map[string]any
		if err := json.Unmarshal(answer, &envelope); err != nil {
			t.Fatalf("ResetForTent() = %q, %v; want one JSON envelope", answer, runErr)
		}
		return envelope, runErr
	}
	requireReset := func(t *testing.T) map[string]any {
		t.Helper()
		envelope, err := reset(t)
		if err != nil {
			t.Fatalf("ResetForTent() error = %v; want nil", err)
		}
		return envelope
	}
	requireRefusal := func(t *testing.T, part string) {
		t.Helper()
		own, origin := gitkit.RevParse(t, checkout, "refs/heads/"+branch), originTip(t, fx.codeOrigin, branch)
		_, err := reset(t)
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Errorf("ResetForTent() error = %v; want a refusal containing %q", err, part)
		}
		if got := gitkit.RevParse(t, checkout, "refs/heads/"+branch); got != own {
			t.Errorf("a refused reset moved the own branch from %s to %s", own, got)
		}
		if got := originTip(t, fx.codeOrigin, branch); got != origin {
			t.Errorf("a refused reset moved origin's branch from %s to %s", origin, got)
		}
	}
	afterMove := func(t *testing.T, hook func()) {
		t.Helper()
		hostResetMovedHook.Store(&hook)
		t.Cleanup(func() { hostResetMovedHook.Store(nil) })
	}

	t.Run("MovesOriginAndTheOwnBranchToTheReportHead", func(t *testing.T) {
		envelope := requireReset(t)

		if envelope["sha"] != fx.head || envelope["push_error"] != nil {
			t.Errorf("envelope = %v; want sha %s and no push_error", envelope, fx.head)
		}
		if got := originTip(t, fx.codeOrigin, branch); got != fx.head {
			t.Errorf("origin's branch = %s; want %s", got, fx.head)
		}
		if got := gitkit.RevParse(t, checkout, "HEAD"); got != fx.head {
			t.Errorf("HEAD = %s; want %s", got, fx.head)
		}
		if _, err := os.Stat(filepath.Join(checkout, "later.txt")); !os.IsNotExist(err) {
			t.Errorf("later.txt stat error = %v; want the worktree reset without it", err)
		}
		if got, want := originTip(t, fx.recordsOrigin, recordsBranch), gitkit.RevParse(t, records, "HEAD"); got != want {
			t.Errorf("records origin's branch = %s; want the pushed records head %s", got, want)
		}
	})

	t.Run("LeavesTheBranchHeadWasSwitchedTo", func(t *testing.T) {
		before := originTip(t, fx.codeOrigin, hostResetSecondBranch)
		afterMove(t, func() { gitkit.Git(t, checkout, "switch", "-q", hostResetSecondBranch) })
		t.Cleanup(func() { gitkit.Git(t, checkout, "switch", "-q", branch) })

		requireReset(t)

		if got := originTip(t, fx.codeOrigin, hostResetSecondBranch); got != before {
			t.Errorf("origin's second branch = %s; want %s", got, before)
		}
	})

	t.Run("LeavesTheRecordsBranchRecordsHeadWasSwitchedTo", func(t *testing.T) {
		before := originTip(t, fx.recordsOrigin, hostResetSecondRecords)
		afterMove(t, func() { gitkit.Git(t, records, "switch", "-q", hostResetSecondRecords) })
		t.Cleanup(func() { gitkit.Git(t, records, "switch", "-q", recordsBranch) })

		envelope := requireReset(t)

		if pushErr, _ := envelope["push_error"].(string); !strings.Contains(pushErr, recordsBranch) {
			t.Errorf("push_error = %q; want it to name the records branch %s", pushErr, recordsBranch)
		}
		if got := originTip(t, fx.recordsOrigin, hostResetSecondRecords); got != before {
			t.Errorf("records origin's second branch = %s; want %s", got, before)
		}
	})

	t.Run("WritesNoLinkedFetchHead", func(t *testing.T) {
		fetchHead := filepath.Join(gitkit.Git(t, checkout, "rev-parse", "--absolute-git-dir"), "FETCH_HEAD")
		writeHostResetFile(t, fetchHead, "untouched\n")
		target := plantHostResetLink(t, fetchHead)

		requireReset(t)

		if got, err := os.ReadFile(target); err != nil || string(got) != "untouched\n" {
			t.Errorf("the target of the FETCH_HEAD link = %q, %v; want it unchanged", got, err)
		}
	})

	t.Run("RefusesAnOriginBranchWithCommitsOfItsOwn", func(t *testing.T) {
		theirs := gitkit.Git(t, checkout, "commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "theirs")
		gitkit.Git(t, checkout, "push", "-q", "origin", theirs+":refs/heads/"+branch)
		t.Cleanup(func() { gitkit.Git(t, checkout, "push", "-q", "--force", "origin", fx.head+":refs/heads/"+branch) })

		requireRefusal(t, theirs)
	})

	t.Run("RefusesAHeadOnAnotherBranch", func(t *testing.T) {
		before := gitkit.RevParse(t, checkout, "refs/heads/"+hostResetSecondBranch)
		gitkit.Git(t, checkout, "switch", "-q", hostResetSecondBranch)
		t.Cleanup(func() { gitkit.Git(t, checkout, "switch", "-q", branch) })

		requireRefusal(t, "git switch "+branch)

		if got := gitkit.RevParse(t, checkout, "refs/heads/"+hostResetSecondBranch); got != before {
			t.Errorf("the second branch = %s; want %s", got, before)
		}
	})

	t.Run("RefusesALinkedReport", func(t *testing.T) {
		plantHostResetLink(t, filepath.Join(geom.ReportsDir, websterengine.ReportFileName(1, "only")))

		requireRefusal(t, "no readable report")
	})

	t.Run("RefusesALinkedTranscript", func(t *testing.T) {
		transcript := hostrunkit.TranscriptPath(os.Getenv("HOME"), fx.location.AnchorPath(), hostResetMasterSession)
		plantHostResetLink(t, transcript)

		requireRefusal(t, filepath.Base(transcript))
	})

	t.Run("RefusesAnotherTargetInATentBeforeAnyLock", func(t *testing.T) {
		cli := &websterCLI{}
		if err := cli.wire(fx.location, preflight.ModeHub, fx.location.AnchorPath(), "", "", ""); err != nil {
			t.Fatalf("wire() = %v", err)
		}
		lease, err := websterengine.AcquireStateMutation(geom.ScratchDir)
		if err != nil {
			t.Fatalf("AcquireStateMutation() = %v", err)
		}
		defer func() { _ = lease.Release() }()
		t.Setenv(tenting.InsideEnv, "1")
		t.Setenv(tenting.CodeStoreEnv, gitkit.Git(t, checkout, "rev-parse", "--path-format=absolute", "--git-common-dir"))

		done := make(chan string, 1)
		go func() {
			var out strings.Builder
			clihelp.Execute(cli.resetCmd(), &out, []string{"--to", "start"})
			done <- out.String()
		}()

		select {
		case out := <-done:
			if !strings.Contains(out, `"ok":false`) || !strings.Contains(out, "host shell") {
				t.Errorf("reset --to start = %q; want a refusal naming the host shell", out)
			}
		case <-time.After(hostResetRefusalDeadline):
			t.Errorf("reset --to start did not refuse within %s", hostResetRefusalDeadline)
		}
	})
}
