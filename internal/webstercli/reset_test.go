// reset_test.go covers the reset verb through its cobra.Command, each case over its own copied hub and task pair.
// Each success path checks the branch, the files and the mutation record;
// each refusal raised before the reset checks its way forward and that nothing moved.
// TestResetCmd builds every fixture with the CLI's SkipGit option set,
// so the closing fabric sync commits nothing and needs no records sibling beyond the pair's own.
// The reset's remote update ignores SkipGit, so the remote-branch steps run it under that setting.

package webstercli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// resetFixture is a task pair's code worktree with a base commit, a later commit and a webster CLI wired over it.
type resetFixture struct {
	cli      *websterCLI
	checkout string
	branch   string
	base     string
}

// newResetFixture copies a hub holding one pair and commits own.txt (the base) and later.txt on the pair's branch.
// The CLI carries a fake engine whose parent transcript records a successful write of own.txt,
// and its fabric syncs and resets run under syncOptions.
func newResetFixture(t *testing.T, syncOptions fabricengine.SyncOptions) *resetFixture {
	t.Helper()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
	checkout := h.PairCodeWorktree(hubforge.TemplatePairSlug)
	loc, err := lymcwd.ResolveWorktree(checkout)
	if err != nil {
		t.Fatalf("ResolveWorktree(%s): %v", checkout, err)
	}

	base := gitkit.CommitFile(t, checkout, "own.txt", "base", "base commit")
	gitkit.CommitFile(t, checkout, "later.txt", "later", "later commit")

	engine := &shuttlefake.Engine{AuditForksFn: func(string, string) (shuttleengine.ForkAudit, error) {
		return shuttleengine.ForkAudit{ParentWriteEvents: []shuttleengine.WriteEvent{
			{Path: filepath.Join(checkout, "own.txt"), Succeeded: true},
		}}, nil
	}}
	reed := &shuttlefake.Reed{}
	runner := shuttleengine.NewRunner(reed, shuttlefake.EngineSet(engine), loc.AnchorPath(), checkout, shuttleengine.Config{RunDir: t.TempDir(), RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)})
	c := &websterCLI{
		engines:     shuttlefake.EngineSet(engine),
		reed:        reed,
		runner:      runner,
		anchorRel:   loc.AnchorRel,
		runID:       loc.WorktreeName,
		geom:        hubgeom.WebsterGeometry(loc),
		openFabric:  func() (*fabricengine.Fabric, error) { return fabricengine.Open(loc) },
		syncOptions: syncOptions,
		// Reset runs on a recorded state and prices no partition, so a lister that fails proves it is never called.
		instructionFiles: failingInstructionFiles,
		parentBranch: func() (string, error) {
			origin, found, err := fabricengine.ReadOrigin(loc)
			if err != nil || !found {
				return "", err
			}
			return origin.ParentBranch, nil
		},
	}
	return &resetFixture{
		cli:      c,
		checkout: checkout,
		branch:   gitkit.Git(t, checkout, "rev-parse", "--abbrev-ref", "HEAD"),
		base:     base,
	}
}

// saveState records st in the fixture's webster dir.
func (fx *resetFixture) saveState(t *testing.T, st *websterengine.State) {
	t.Helper()
	if err := websterengine.SaveState(fx.cli.geom.WebsterDir, fx.cli.geom.ScratchDir, st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
}

// startedAt is a state whose one batch began at sha.
func startedAt(sha string) *websterengine.State {
	return &websterengine.State{
		MasterSessionID: "master-session",
		State:           runplan.State{Batches: map[int]*websterengine.BatchState{1: {Slug: "only", StartSHA: sha}}},
	}
}

// withRecoveryStrands records, beside a fork batch, one recovery batch per strand guid.
// It also seeds the fixture's reed with each strand's liveness.
func (fx *resetFixture) withRecoveryStrands(st *websterengine.State, liveness map[string]bool) {
	reed := fx.cli.reed.(*shuttlefake.Reed)
	number := 2
	for _, guid := range []string{"strand-live", "strand-dead"} {
		live, ok := liveness[guid]
		if !ok {
			continue
		}
		st.Batches[number] = &websterengine.BatchState{Slug: guid, Kind: "recovery", StrandGUID: guid, StartSHA: fx.base}
		reed.Strands = append(reed.Strands, reedengine.StrandStatus{GUID: guid, Live: live})
		number++
	}
}

// reset runs `reset` with args and returns the exit code and the decoded envelope.
// A nil args becomes an empty slice, which keeps cobra from reading the test binary's own flags.
func (fx *resetFixture) reset(t *testing.T, args ...string) (int, map[string]any) {
	t.Helper()
	if args == nil {
		args = []string{}
	}
	var out strings.Builder
	code := clihelp.Execute(fx.cli.resetCmd(), &out, args)
	var envelope map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &envelope); err != nil {
		t.Fatalf("reset %v output %q is not one JSON envelope: %v", args, out.String(), err)
	}
	return code, envelope
}

// wantRefusal runs `reset` with args and fails unless it refuses with every part in its error.
// It also requires HEAD to stay at the later commit.
func (fx *resetFixture) wantRefusal(t *testing.T, args []string, parts ...string) {
	t.Helper()
	head := gitkit.RevParse(t, fx.checkout, "HEAD")
	code, envelope := fx.reset(t, args...)
	msg, _ := envelope["error"].(string)
	if code == 0 || envelope["ok"] != false {
		t.Fatalf("reset %v = %d, %v; want a refusal containing %q", args, code, envelope, parts)
	}
	for _, p := range parts {
		if !strings.Contains(msg, p) {
			t.Errorf("reset %v error = %q; want it to contain %q", args, msg, p)
		}
	}
	if _, has := envelope["mutations"]; has {
		t.Errorf("refusal envelope carries mutations: %v", envelope)
	}
	if got := gitkit.RevParse(t, fx.checkout, "HEAD"); got != head {
		t.Errorf("a refused reset moved HEAD from %s to %s", head, got)
	}
}

// TestResetCmd_RecordsTheRunTransitionAtTheNewTip pins the run transition a reset's records commit marks.
// The commit names the tip the reset moved to, so the run's last transition no longer names the dropped tip.
// The verb pushes that commit itself, and an unreachable records origin leaves an owed push of the run.
// A sync that fails after the commit landed refuses, and still pushes the commit first.
//
// The run record is committed to the records side before the reset, with no recovery and no pre-fix head to clear,
// so the reset leaves its bytes as they were and only an empty records commit can carry the transition.
func TestResetCmd_RecordsTheRunTransitionAtTheNewTip(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	tests := []struct {
		name string
		args []string
		// wantEmptyCommit is whether the records commit holds no file, because the reset changes none.
		wantEmptyCommit bool
		// unreachable points the records origin at a closed port.
		unreachable bool
		// syncFailsAfterCommit squats a directory on the correspondence index path,
		// so the records commit lands and recording it fails.
		syncFailsAfterCommit bool
	}{
		{"BatchStartWithNothingToClear", []string{"--to", "batch-start", "--batch", "1"}, true, false, false},
		{"Start", []string{"--to", "start"}, false, false, false},
		{"UnreachableRecordsOriginLeavesAnOwedRecord", []string{"--to", "start"}, false, true, false},
		{"SyncFailingAfterTheCommitLeavesAnOwedRecord", []string{"--to", "start"}, false, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newResetFixture(t, fabricengine.SyncOptions{})
			st := startedAt(fx.base)
			st.Batches[1].Terminal, st.Batches[1].Status, st.Batches[1].Digest = true, "done", &websterengine.Digest{HeadSHA: fx.base}
			fx.saveState(t, st)

			loc, err := lymcwd.ResolveWorktree(fx.checkout)
			if err != nil {
				t.Fatalf("ResolveWorktree(%s): %v", fx.checkout, err)
			}
			records := fabricengine.RecordsWorktree(loc)
			gitkit.Git(t, records, "add", "-A")
			gitkit.Git(t, records, "commit", "-q", "-m", "seed the run record")
			fx.cli.pushRecords = pushPairRecords(loc, loc.WorktreeName, func(time.Duration) {})
			if tt.unreachable {
				gitkit.AllowHTTPTransport(t, records)
				gitkit.Git(t, records, "remote", "set-url", "origin", "http://127.0.0.1:1/x")
			}
			if tt.syncFailsAfterCommit {
				squatCorrespondenceIndex(t, records)
			}

			code, envelope := fx.reset(t, tt.args...)
			if tt.syncFailsAfterCommit {
				if msg, _ := envelope["error"].(string); code == 0 || envelope["ok"] != false || !strings.Contains(msg, "the fabric sync failed") {
					t.Fatalf("reset %v = %d, %v; want the fabric sync refusal", tt.args, code, envelope)
				}
			} else if code != 0 || envelope["ok"] != true {
				t.Fatalf("reset %v = %d, %v; want ok", tt.args, code, envelope)
			}
			owed, err := fabricengine.FailedPushesOwedBy(loc.HubPath, loc.WorktreeName)
			if err != nil {
				t.Fatalf("FailedPushesOwedBy: %v", err)
			}
			if failed := envelope["push_error"] != nil; failed != tt.unreachable || (len(owed) > 0) != tt.unreachable {
				t.Errorf("push_error = %v, owed records = %+v; want a failed push: %v", envelope["push_error"], owed, tt.unreachable)
			}
			if !tt.unreachable {
				branch := gitkit.CurrentBranch(t, records)
				fields := strings.Fields(gitkit.Git(t, records, "ls-remote", "origin", "refs/heads/"+branch))
				if head := gitkit.RevParse(t, records, "HEAD"); len(fields) == 0 || fields[0] != head {
					t.Errorf("origin records branch = %q; want the records HEAD %s", fields, head)
				}
			}

			message := gitkit.Git(t, records, "log", "-1", "--format=%B")
			for _, want := range []string{"webster: reset", "Run-Transition: " + loc.WorktreeName} {
				if !strings.Contains(message, want) {
					t.Errorf("the records HEAD message = %q; want it to hold %q", message, want)
				}
			}
			if tip, ok := fabricengine.TaskCommitOf(message); !ok || tip != fx.base {
				t.Errorf("TaskCommitOf(records HEAD message) = %q, %v; want %q, true", tip, ok, fx.base)
			}
			if files := strings.TrimSpace(gitkit.Git(t, records, "show", "--format=", "--name-only", "HEAD")); (files == "") != tt.wantEmptyCommit {
				t.Errorf("the records HEAD commit holds files %q; want an empty commit: %v", files, tt.wantEmptyCommit)
			}
		})
	}
}

// squatCorrespondenceIndex puts a directory on the correspondence index path of the records worktree,
// so a records commit lands and recording it fails.
func squatCorrespondenceIndex(t *testing.T, records string) {
	t.Helper()
	corrIndex := filepath.Join(gitkit.Git(t, records, "rev-parse", "--absolute-git-dir"), "fabric-corrindex.json")
	if err := os.RemoveAll(corrIndex); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(corrIndex, 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestResetCmd_SyncFailureAndTheRecordsPush pins when a refusal over a failed sync pushes, and what a hand-over says.
func TestResetCmd_SyncFailureAndTheRecordsPush(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("BeforeTheCommitLandsPushesNothing", func(t *testing.T) {
		t.Parallel()
		fx := newResetFixture(t, fabricengine.SyncOptions{})
		fx.saveState(t, startedAt(fx.base))
		// The verb opens the fabric once to plan the reset and once more to sync.
		open, opens := fx.cli.openFabric, 0
		fx.cli.openFabric = func() (*fabricengine.Fabric, error) {
			if opens++; opens > 1 {
				return nil, errors.New("the open failed")
			}
			return open()
		}
		// A push that ran would show its error in push_error.
		fx.cli.pushRecords = func() error { return errors.New("the push ran") }

		code, envelope := fx.reset(t, "--to", "start")
		msg, _ := envelope["error"].(string)
		if code == 0 || envelope["ok"] != false || !strings.Contains(msg, "the fabric sync failed: the open failed") {
			t.Fatalf("reset --to start = %d, %v; want the fabric sync refusal", code, envelope)
		}
		if got, has := envelope["push_error"]; has {
			t.Errorf("push_error = %v; want no push", got)
		}
	})

	t.Run("AfterTheCommitLandsAHandOverReplacesTheWayForward", func(t *testing.T) {
		t.Parallel()
		fx := newResetFixture(t, fabricengine.SyncOptions{})
		fx.saveState(t, startedAt(fx.base))
		loc, err := lymcwd.ResolveWorktree(fx.checkout)
		if err != nil {
			t.Fatalf("ResolveWorktree(%s): %v", fx.checkout, err)
		}
		squatCorrespondenceIndex(t, fabricengine.RecordsWorktree(loc))
		fx.cli.pushRecords = func() error {
			return fmt.Errorf("%w: machine %q holds the run now", fabricengine.ErrHandedOver, "oslo")
		}

		code, envelope := fx.reset(t, "--to", "start")
		msg, _ := envelope["error"].(string)
		if code == 0 || envelope["ok"] != false {
			t.Fatalf("reset --to start = %d, %v; want a refusal", code, envelope)
		}
		for _, want := range []string{"webster: the branch was reset, and the run was handed over", "the fabric sync also failed", "way forward: leave the run to that machine"} {
			if !strings.Contains(msg, want) {
				t.Errorf("error = %q; want it to contain %q", msg, want)
			}
		}
		if strings.Contains(msg, fabricSyncWayForward) {
			t.Errorf("error = %q; want no sync way forward on a handed-over run", msg)
		}
		if pushErr, _ := envelope["push_error"].(string); !strings.Contains(pushErr, `machine "oslo" holds the run now`) {
			t.Errorf("push_error = %q; want it to name the hand-over", pushErr)
		}
	})
}

// TestResetCmd runs every reset case as a parallel subtest.
// Each subtest copies its own hub with its own pair, so no subtest relies on another's state.
func TestResetCmd(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	skipGit := fabricengine.SyncOptions{SkipGit: true}

	t.Run("start resets head and own dirt and keeps untracked", func(t *testing.T) {
		t.Parallel()
		fx := newResetFixture(t, skipGit)
		fx.saveState(t, startedAt(fx.base))
		// The pair's task branch was never pushed, so the remote update is skipped and the record holds only worktree_reset.
		if err := os.WriteFile(filepath.Join(fx.checkout, "own.txt"), []byte("dirty"), 0o644); err != nil {
			t.Fatal(err)
		}
		untracked := filepath.Join(fx.checkout, "untracked.txt")
		if err := os.WriteFile(untracked, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}

		code, envelope := fx.reset(t, "--to", "start")
		if code != 0 || envelope["ok"] != true {
			t.Fatalf("reset --to start = %d, %v; want ok", code, envelope)
		}
		if envelope["target"] != "start" || envelope["sha"] != fx.base || envelope["partial"] != false {
			t.Errorf("envelope = %v; want target start, sha %s, partial false", envelope, fx.base)
		}
		mutations, _ := envelope["mutations"].([]any)
		if len(mutations) != 1 {
			t.Fatalf("mutations = %v; want exactly one worktree_reset entry", envelope["mutations"])
		}
		if entry, _ := mutations[0].(map[string]any); entry["kind"] != string(fabriclayout.KindWorktreeReset) {
			t.Errorf("mutation = %v; want kind %s", mutations[0], fabriclayout.KindWorktreeReset)
		}
		if got := gitkit.RevParse(t, fx.checkout, "HEAD"); got != fx.base {
			t.Errorf("HEAD = %s; want %s", got, fx.base)
		}
		if _, err := os.Stat(filepath.Join(fx.checkout, "later.txt")); !os.IsNotExist(err) {
			t.Errorf("later.txt survived the reset (err = %v)", err)
		}
		if got, err := os.ReadFile(filepath.Join(fx.checkout, "own.txt")); err != nil || string(got) != "base" {
			t.Errorf("own.txt = %q, %v; want %q", got, err, "base")
		}
		if _, err := os.Stat(untracked); err != nil {
			t.Errorf("untracked file removed by the reset: %v", err)
		}
		if loaded, err := websterengine.LoadState(fx.cli.geom.WebsterDir, fx.cli.geom.ScratchDir); loaded != nil || err != nil {
			t.Errorf("LoadState after the reset = %+v, %v; want the run record archived", loaded, err)
		}
		if envelope["moved"] != true || envelope["reason"] != nil {
			t.Errorf("envelope = %v; want moved true and no reason", envelope)
		}
		if got, _ := envelope["uncommitted"].([]any); len(got) != 1 || got[0] != "untracked.txt" {
			t.Errorf("uncommitted = %v; want only untracked.txt", envelope["uncommitted"])
		}
		if got, ok := envelope["warnings"].([]any); !ok || len(got) != 0 {
			t.Errorf("warnings = %v; want an empty list", envelope["warnings"])
		}
	})

	t.Run("start archives without moving when the recorded start was rewritten away", func(t *testing.T) {
		t.Parallel()
		fx := newResetFixture(t, skipGit)
		gitkit.Git(t, fx.checkout, "checkout", "-b", "rst-archive-only-side", fx.base)
		side := gitkit.CommitFile(t, fx.checkout, "side.txt", "side", "side")
		gitkit.Git(t, fx.checkout, "checkout", fx.branch)
		fx.saveState(t, startedAt(side))
		head := gitkit.RevParse(t, fx.checkout, "HEAD")
		if err := os.WriteFile(filepath.Join(fx.checkout, "later.txt"), []byte("dirty"), 0o644); err != nil {
			t.Fatal(err)
		}

		code, envelope := fx.reset(t, "--to", "start")
		if code != 0 || envelope["ok"] != true || envelope["moved"] != false {
			t.Fatalf("reset --to start = %d, %v; want ok with moved false", code, envelope)
		}
		if reason, _ := envelope["reason"].(string); !strings.Contains(reason, "is not an ancestor of HEAD") {
			t.Errorf("reason = %q; want the not-an-ancestor reason", reason)
		}
		if _, has := envelope["sha"]; has {
			t.Errorf("envelope carries sha %v; want none for an archive-only reset", envelope["sha"])
		}
		if got, _ := envelope["uncommitted"].([]any); len(got) != 1 || got[0] != "later.txt" {
			t.Errorf("uncommitted = %v; want the dirty later.txt kept and listed", envelope["uncommitted"])
		}
		if got := gitkit.RevParse(t, fx.checkout, "HEAD"); got != head {
			t.Errorf("HEAD moved from %s to %s", head, got)
		}
		if got, err := os.ReadFile(filepath.Join(fx.checkout, "later.txt")); err != nil || string(got) != "dirty" {
			t.Errorf("later.txt = %q, %v; want the uncommitted change kept", got, err)
		}
		if loaded, err := websterengine.LoadState(fx.cli.geom.WebsterDir, fx.cli.geom.ScratchDir); loaded != nil || err != nil {
			t.Errorf("LoadState after the reset = %+v, %v; want the run record archived", loaded, err)
		}
	})

	t.Run("start moves the remote task branch after the pair's commits were pushed", func(t *testing.T) {
		t.Parallel()
		fx := newResetFixture(t, skipGit)
		fx.saveState(t, startedAt(fx.base))
		gitkit.Git(t, fx.checkout, "push", "origin", "HEAD")

		code, envelope := fx.reset(t, "--to", "start")
		if code != 0 || envelope["ok"] != true {
			t.Fatalf("reset --to start = %d, %v; want ok", code, envelope)
		}
		if got := fx.remoteTip(t); got != fx.base {
			t.Errorf("remote task branch = %q; want the start commit %s", got, fx.base)
		}
		if got := mutationKinds(envelope["mutations"]); !slices.Equal(got, []string{string(fabriclayout.KindRemoteBranchUpdated), string(fabriclayout.KindWorktreeReset)}) {
			t.Errorf("mutation kinds = %v; want remote_branch_updated then worktree_reset", got)
		}
	})

	t.Run("a checkout rewrite failing after the remote moved is a partial envelope and a re-run converges", func(t *testing.T) {
		t.Parallel()
		fx := newResetFixture(t, skipGit)
		fx.saveState(t, startedAt(fx.base))
		gitkit.Git(t, fx.checkout, "push", "origin", "HEAD")
		lock := gitkit.Git(t, fx.checkout, "rev-parse", "--path-format=absolute", "--git-path", "index.lock")
		if err := os.WriteFile(lock, nil, 0o644); err != nil {
			t.Fatal(err)
		}

		code, envelope := fx.reset(t, "--to", "start")
		msg, _ := envelope["error"].(string)
		if code == 0 || envelope["ok"] != false || envelope["partial"] != true {
			t.Fatalf("reset --to start = %d, %v; want an error envelope with partial true", code, envelope)
		}
		if strings.HasPrefix(msg, "webster: reset --to start refused") || !strings.Contains(msg, "already updated") || !strings.Contains(msg, "re-run this reset") {
			t.Errorf("error = %q; want the remote-already-moved message, not a refusal", msg)
		}
		if got := mutationKinds(envelope["mutations"]); !slices.Equal(got, []string{string(fabriclayout.KindRemoteBranchUpdated)}) {
			t.Errorf("mutation kinds = %v; want only remote_branch_updated", got)
		}
		if got := fx.remoteTip(t); got != fx.base {
			t.Errorf("remote task branch = %q; want the start commit %s", got, fx.base)
		}

		if err := os.Remove(lock); err != nil {
			t.Fatal(err)
		}
		if code, envelope := fx.reset(t, "--to", "start"); code != 0 || envelope["ok"] != true || envelope["partial"] != false {
			t.Fatalf("re-run = %d, %v; want ok", code, envelope)
		}
		if got := gitkit.RevParse(t, fx.checkout, "HEAD"); got != fx.base {
			t.Errorf("HEAD = %s; want %s", got, fx.base)
		}
	})

	t.Run("pre-fix resets and clears the pre-fix head", func(t *testing.T) {
		t.Parallel()
		fx := newResetFixture(t, skipGit)
		st := startedAt(fx.base)
		st.PreFixHead = fx.base
		st.FixedBase = fx.base
		st.FixedHead = fx.base
		fx.withRecoveryStrands(st, map[string]bool{"strand-live": true})
		fx.saveState(t, st)
		gitkit.CommitFile(t, fx.checkout, "rejected-fix.txt", "fix", "rejected fixer commit")

		code, envelope := fx.reset(t, "--to", "pre-fix")
		if code != 0 || envelope["ok"] != true || envelope["target"] != "pre-fix" {
			t.Fatalf("reset --to pre-fix = %d, %v; want ok at pre-fix", code, envelope)
		}
		if removed := fx.cli.reed.(*shuttlefake.Reed).RemovedGUIDs; len(removed) != 0 {
			t.Errorf("reset --to pre-fix removed strands %v; want none", removed)
		}
		if got := gitkit.RevParse(t, fx.checkout, "HEAD"); got != fx.base {
			t.Errorf("HEAD = %s; want the pre-fix head %s", got, fx.base)
		}
		loaded, err := websterengine.LoadState(fx.cli.geom.WebsterDir, fx.cli.geom.ScratchDir)
		if err != nil || loaded == nil {
			t.Fatalf("LoadState = %v, %v", loaded, err)
		}
		if loaded.PreFixHead != "" || loaded.FixedBase != "" || loaded.FixedHead != "" {
			t.Errorf("PreFixHead, FixedBase, FixedHead = %q, %q, %q after the reset; want them cleared", loaded.PreFixHead, loaded.FixedBase, loaded.FixedHead)
		}
	})

	t.Run("last-batch-head and batch-start reset to the commit they name", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			target string
			args   []string
		}{
			{"last-batch-head", []string{"--to", "last-batch-head"}},
			{"batch-start", []string{"--to", "batch-start", "--batch", "1"}},
		} {
			fx := newResetFixture(t, skipGit)
			st := startedAt(fx.base)
			st.Batches[1].Terminal, st.Batches[1].Status, st.Batches[1].Digest = true, "done", &websterengine.Digest{HeadSHA: fx.base}
			st.Batches[1].Recoveries, st.Batches[1].RecoveryStartSHA = 2, fx.base
			change := []websterengine.ReportSignatureChange{{Target: "a#F", Built: "()"}}
			st.Batches[1].EarlierSignatureChanges, st.Batches[1].Digest.SignatureChanges = change, change
			fx.saveState(t, st)

			code, envelope := fx.reset(t, tc.args...)
			if code != 0 || envelope["ok"] != true || envelope["target"] != tc.target || envelope["sha"] != fx.base || envelope["partial"] != false {
				t.Fatalf("reset %v = %d, %v; want ok at %s", tc.args, code, envelope, fx.base)
			}
			if got := mutationKinds(envelope["mutations"]); !slices.Equal(got, []string{string(fabriclayout.KindWorktreeReset)}) {
				t.Errorf("mutation kinds = %v; want only worktree_reset", got)
			}
			if got := gitkit.RevParse(t, fx.checkout, "HEAD"); got != fx.base {
				t.Errorf("reset --to %s left HEAD at %s; want %s", tc.target, got, fx.base)
			}
			if _, err := os.Stat(filepath.Join(fx.checkout, "later.txt")); !os.IsNotExist(err) {
				t.Errorf("later.txt survived reset --to %s (err = %v)", tc.target, err)
			}
			loaded, err := websterengine.LoadState(fx.cli.geom.WebsterDir, fx.cli.geom.ScratchDir)
			if err != nil || loaded == nil {
				t.Fatalf("LoadState after reset --to %s = %v, %v", tc.target, loaded, err)
			}
			// Only the batch-start move gives the batch its recoveries back.
			wantRecoveries, wantStart := 2, fx.base
			if tc.target == "batch-start" {
				wantRecoveries, wantStart = 0, ""
			}
			if bs := loaded.Batches[1]; bs.Recoveries != wantRecoveries || bs.RecoveryStartSHA != wantStart {
				t.Errorf("after reset --to %s Recoveries, RecoveryStartSHA = %d, %q; want %d, %q", tc.target, bs.Recoveries, bs.RecoveryStartSHA, wantRecoveries, wantStart)
			}
			// The batch-start move drops the commits that built the recorded signatures.
			wantChanges := 1
			if tc.target == "batch-start" {
				wantChanges = 0
			}
			if bs := loaded.Batches[1]; len(bs.EarlierSignatureChanges) != wantChanges || len(bs.Digest.SignatureChanges) != wantChanges {
				t.Errorf("after reset --to %s signature changes = %v and %v; want %d of each", tc.target, bs.EarlierSignatureChanges, bs.Digest.SignatureChanges, wantChanges)
			}
		}
	})

	t.Run("report-head moves HEAD while the run lock is held and start is refused under it", func(t *testing.T) {
		t.Parallel()
		fx := newResetFixture(t, skipGit)
		fx.saveState(t, startedAt(fx.base))
		if err := os.MkdirAll(fx.cli.geom.ReportsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		report := &websterengine.Report{Status: websterengine.ReportStatusOK, HeadSHA: fx.base}
		if err := websterengine.WriteReport(filepath.Join(fx.cli.geom.ReportsDir, websterengine.ReportFileName(1, "only")), report); err != nil {
			t.Fatal(err)
		}
		held, acquired, err := lock.TryAcquireWriteLock(filepath.Join(fx.cli.geom.ScratchDir, "run.lock"))
		if err != nil || !acquired {
			t.Fatalf("hold run.lock = %v, %v", acquired, err)
		}
		t.Cleanup(func() { _ = held.Release() })

		fx.wantRefusal(t, []string{"--to", "start"}, "run.lock held", "lym webster status")

		code, envelope := fx.reset(t, "--to", "report-head", "--batch", "1")
		if code != 0 || envelope["ok"] != true || envelope["target"] != "report-head" || envelope["sha"] != fx.base {
			t.Fatalf("reset --to report-head --batch 1 = %d, %v; want ok at %s", code, envelope, fx.base)
		}
		if got := gitkit.RevParse(t, fx.checkout, "HEAD"); got != fx.base {
			t.Errorf("HEAD = %s; want the report head %s", got, fx.base)
		}
	})

	t.Run("standalone resets move HEAD with git's keep form and list what they left", func(t *testing.T) {
		t.Parallel()
		fx := newResetFixture(t, skipGit)
		preFix := gitkit.RevParse(t, fx.checkout, "HEAD")
		gitkit.CommitFile(t, fx.checkout, "fix.txt", "fix", "fix commit")
		st := startedAt(fx.base)
		st.PreFixHead = preFix
		fx.saveState(t, st)
		fx.cli.openFabric = nil
		fx.cli.parentBranch = nil
		untracked := filepath.Join(fx.checkout, "untracked.txt")
		if err := os.WriteFile(untracked, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}

		code, envelope := fx.reset(t, "--to", "pre-fix")
		if code != 0 || envelope["ok"] != true || envelope["sha"] != preFix {
			t.Fatalf("standalone reset --to pre-fix = %d, %v; want ok at %s", code, envelope, preFix)
		}
		if got := gitkit.RevParse(t, fx.checkout, "HEAD"); got != preFix {
			t.Errorf("HEAD = %s; want %s", got, preFix)
		}
		if got, _ := envelope["uncommitted"].([]any); len(got) != 1 || got[0] != "untracked.txt" {
			t.Errorf("pre-fix uncommitted = %v; want only untracked.txt", envelope["uncommitted"])
		}

		code, envelope = fx.reset(t, "--to", "start")
		if code != 0 || envelope["ok"] != true || envelope["moved"] != true || envelope["sha"] != fx.base {
			t.Fatalf("standalone reset --to start = %d, %v; want ok, moved at %s", code, envelope, fx.base)
		}
		if got := gitkit.RevParse(t, fx.checkout, "HEAD"); got != fx.base {
			t.Errorf("HEAD = %s; want %s", got, fx.base)
		}
		if got, _ := envelope["uncommitted"].([]any); len(got) != 1 || got[0] != "untracked.txt" {
			t.Errorf("uncommitted = %v; want only untracked.txt", envelope["uncommitted"])
		}
		if got := mutationKinds(envelope["mutations"]); len(got) != 0 {
			t.Errorf("mutation kinds = %v; want none, the keep-reset touches no pair", got)
		}
	})

	t.Run("standalone archive-only start reports the archive when the uncommitted paths cannot be read", func(t *testing.T) {
		t.Parallel()
		fx := newResetFixture(t, skipGit)
		fx.saveState(t, &websterengine.State{MasterSessionID: "master-session"})
		fx.cli.openFabric = nil
		fx.cli.parentBranch = nil
		fx.cli.geom.Git = statusFailingGit{}

		code, envelope := fx.reset(t, "--to", "start")
		if code != 0 || envelope["ok"] != true || envelope["moved"] != false {
			t.Fatalf("reset --to start = %d, %v; want ok with moved false", code, envelope)
		}
		if _, has := envelope["uncommitted"]; has {
			t.Errorf("envelope carries uncommitted %v; want none when git status fails", envelope["uncommitted"])
		}
		warnings, _ := envelope["warnings"].([]any)
		if len(warnings) != 1 || !strings.Contains(warnings[0].(string), "the uncommitted paths could not be read: git status failed") {
			t.Errorf("warnings = %v; want the one git status warning", envelope["warnings"])
		}
		if loaded, err := websterengine.LoadState(fx.cli.geom.WebsterDir, fx.cli.geom.ScratchDir); loaded != nil || err != nil {
			t.Errorf("LoadState after the reset = %+v, %v; want the run record archived", loaded, err)
		}
	})

	t.Run("start resolves the octopus merge base of diverging starts", func(t *testing.T) {
		t.Parallel()
		fx := newResetFixture(t, skipGit)
		gitkit.Git(t, fx.checkout, "checkout", "-b", "rst-octopus-s1", fx.base)
		s1 := gitkit.CommitFile(t, fx.checkout, "s1.txt", "1", "s1")
		gitkit.Git(t, fx.checkout, "checkout", "-b", "rst-octopus-s2", fx.base)
		s2 := gitkit.CommitFile(t, fx.checkout, "s2.txt", "2", "s2")
		gitkit.Git(t, fx.checkout, "checkout", fx.branch)
		fx.saveState(t, &websterengine.State{
			MasterSessionID: "master-session",
			State: runplan.State{Batches: map[int]*websterengine.BatchState{
				1: {Slug: "one", StartSHA: s1},
				2: {Slug: "two", StartSHA: s2},
			}},
		})

		code, envelope := fx.reset(t, "--to", "start")
		if code != 0 || envelope["sha"] != fx.base {
			t.Fatalf("reset --to start = %d, %v; want ok at the merge-base %s", code, envelope, fx.base)
		}
		if got := gitkit.RevParse(t, fx.checkout, "HEAD"); got != fx.base {
			t.Errorf("HEAD = %s; want %s", got, fx.base)
		}
	})

	t.Run("start removes exactly the live recovery strands", func(t *testing.T) {
		t.Parallel()
		fx := newResetFixture(t, skipGit)
		st := startedAt(fx.base)
		fx.withRecoveryStrands(st, map[string]bool{"strand-live": true, "strand-dead": false})
		fx.saveState(t, st)

		code, envelope := fx.reset(t, "--to", "start")
		if code != 0 || envelope["ok"] != true {
			t.Fatalf("reset --to start = %d, %v; want ok", code, envelope)
		}
		if removed := fx.cli.reed.(*shuttlefake.Reed).RemovedGUIDs; len(removed) != 1 || removed[0] != "strand-live" {
			t.Errorf("RemovedGUIDs = %v; want exactly [strand-live]", removed)
		}
		if got := gitkit.RevParse(t, fx.checkout, "HEAD"); got != fx.base {
			t.Errorf("HEAD = %s; want %s", got, fx.base)
		}
	})

	t.Run("start refuses when a recovery strand cannot be removed and changes nothing", func(t *testing.T) {
		t.Parallel()
		fx := newResetFixture(t, skipGit)
		st := startedAt(fx.base)
		st.PreFixHead = fx.base
		fx.withRecoveryStrands(st, map[string]bool{"strand-live": true})
		fx.saveState(t, st)
		fx.cli.reed.(*shuttlefake.Reed).RemoveErr = errors.New("reed is down")

		fx.wantRefusal(t, []string{"--to", "start"},
			"could not remove recovery strand strand-live", "reed is down",
			"run `lym reed remove strand-live`", "re-run `lym webster reset --to start`")
		loaded, err := websterengine.LoadState(fx.cli.geom.WebsterDir, fx.cli.geom.ScratchDir)
		if err != nil || loaded == nil || loaded.PreFixHead != fx.base {
			t.Errorf("state after the refusal = %+v, %v; want it unsaved with PreFixHead %s", loaded, err, fx.base)
		}
	})

	refusals := []struct {
		name string
		// arrange sets the fixture up for the refusal; the fixture's state starts empty.
		arrange func(t *testing.T, fx *resetFixture)
		// attempts are the verb invocations, each refused with every part of its wantIn.
		attempts []refusalAttempt
	}{
		{
			name: "unknown target names the five targets and the batch pairing",
			arrange: func(t *testing.T, fx *resetFixture) {
				fx.saveState(t, startedAt(fx.base))
			},
			attempts: []refusalAttempt{
				{[]string{"--to", "bogus"}, []string{`"bogus"`, "is not one of start, pre-fix, report-head, last-batch-head, batch-start", "lym webster reset --to start", "--batch NN for report-head or batch-start"}},
				{nil, []string{"is not one of start, pre-fix, report-head, last-batch-head, batch-start", "lym webster reset --to start"}},
			},
		},
		{
			name: "run busy names status",
			arrange: func(t *testing.T, fx *resetFixture) {
				fx.saveState(t, startedAt(fx.base))
				if err := os.MkdirAll(fx.cli.geom.ScratchDir, 0o755); err != nil {
					t.Fatal(err)
				}
				held, acquired, err := lock.TryAcquireWriteLock(filepath.Join(fx.cli.geom.ScratchDir, "run.lock"))
				if err != nil || !acquired {
					t.Fatalf("hold run.lock = %v, %v", acquired, err)
				}
				t.Cleanup(func() { _ = held.Release() })
			},
			attempts: []refusalAttempt{{[]string{"--to", "start"}, []string{"run.lock held", "lym webster status"}}},
		},
		{
			name:     "no run",
			arrange:  func(*testing.T, *resetFixture) {},
			attempts: []refusalAttempt{{[]string{"--to", "start"}, []string{"no state.json", "run `lym webster run` first"}}},
		},
		{
			name: "merge in progress",
			arrange: func(t *testing.T, fx *resetFixture) {
				fx.saveState(t, startedAt(fx.base))
				mergeHead := gitkit.Git(t, fx.checkout, "rev-parse", "--path-format=absolute", "--git-path", "MERGE_HEAD")
				if err := os.WriteFile(strings.TrimSpace(mergeHead), []byte(fx.base+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			attempts: []refusalAttempt{{[]string{"--to", "start"}, []string{"merge in progress", "lym fabric merge --abort", refusedVerbClause}}},
		},
		{
			name: "detached head",
			arrange: func(t *testing.T, fx *resetFixture) {
				fx.saveState(t, startedAt(fx.base))
				gitkit.Git(t, fx.checkout, "checkout", "--detach")
			},
			attempts: []refusalAttempt{{[]string{"--to", "start"}, []string{"git switch <task-branch>", "re-run `lym webster reset --to start`"}}},
		},
		{
			name: "parent branch",
			arrange: func(t *testing.T, fx *resetFixture) {
				fx.saveState(t, startedAt(fx.base))
				fx.cli.parentBranch = func() (string, error) { return fx.branch, nil }
			},
			attempts: []refusalAttempt{{[]string{"--to", "start"}, []string{"parent branch", "git switch <task-branch>"}}},
		},
		{
			name: "unknown parent branch names reconcile",
			arrange: func(t *testing.T, fx *resetFixture) {
				fx.saveState(t, startedAt(fx.base))
				fx.cli.parentBranch = func() (string, error) { return "", errors.New("no origin record") }
			},
			attempts: []refusalAttempt{{[]string{"--to", "start"}, []string{"the parent branch is unknown", "lym fabric reconcile", refusedVerbClause}}},
		},
		{
			name: "non-pair branch refused by fabric",
			arrange: func(t *testing.T, fx *resetFixture) {
				fx.saveState(t, startedAt(fx.base))
				gitkit.Git(t, fx.checkout, "checkout", "-b", "not-the-pair-branch")
			},
			attempts: []refusalAttempt{{[]string{"--to", "start"}, []string{"reset --to start refused"}}},
		},
		{
			name: "no recorded target",
			arrange: func(t *testing.T, fx *resetFixture) {
				fx.saveState(t, &websterengine.State{MasterSessionID: "master-session", State: runplan.State{Batches: map[int]*websterengine.BatchState{}}})
			},
			attempts: []refusalAttempt{
				{[]string{"--to", "pre-fix"}, []string{"no pre-fix head", "run `lym webster run`"}},
			},
		},
		{
			name: "missing target commit",
			arrange: func(t *testing.T, fx *resetFixture) {
				st := startedAt(fx.base)
				st.PreFixHead = strings.Repeat("ab", 20)
				fx.saveState(t, st)
			},
			attempts: []refusalAttempt{{[]string{"--to", "pre-fix"}, []string{strings.Repeat("ab", 20), "not in this repository", "fetch the task branch"}}},
		},
		{
			name: "target not an ancestor",
			arrange: func(t *testing.T, fx *resetFixture) {
				gitkit.Git(t, fx.checkout, "checkout", "-b", "rst-notancestor-side", fx.base)
				side := gitkit.CommitFile(t, fx.checkout, "side.txt", "side", "side")
				gitkit.Git(t, fx.checkout, "checkout", fx.branch)
				st := startedAt(side)
				st.PreFixHead = side
				fx.saveState(t, st)
			},
			attempts: []refusalAttempt{
				{[]string{"--to", "pre-fix"}, []string{"not an ancestor of HEAD", "lym webster reset --to start"}},
			},
		},
		{
			name: "dirty path the run did not write",
			arrange: func(t *testing.T, fx *resetFixture) {
				fx.saveState(t, startedAt(fx.base))
				if err := os.WriteFile(filepath.Join(fx.checkout, "later.txt"), []byte("edited"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			attempts: []refusalAttempt{{[]string{"--to", "start"}, []string{"later.txt", "git checkout -- <path>", "re-run `lym webster reset --to start`"}}},
		},
		{
			name: "remote-only commit names the ours merge",
			arrange: func(t *testing.T, fx *resetFixture) {
				fx.saveState(t, startedAt(fx.base))
				head := gitkit.RevParse(t, fx.checkout, "HEAD")
				gitkit.CommitFile(t, fx.checkout, "remoteonly.txt", "x", "remote-only commit")
				gitkit.Git(t, fx.checkout, "push", "origin", "HEAD")
				gitkit.Git(t, fx.checkout, "reset", "--hard", head)
			},
			attempts: []refusalAttempt{{[]string{"--to", "start"}, []string{"reset --to start refused", "remote-only commit", "git merge --strategy ours origin/"}}},
		},
		{
			name: "standalone keep over uncommitted paths the move would overwrite",
			arrange: func(t *testing.T, fx *resetFixture) {
				fx.saveState(t, startedAt(fx.base))
				fx.cli.openFabric = nil
				fx.cli.parentBranch = nil
				// own.txt is a run-written path and other.txt is not; both differ between HEAD and the start and are dirty.
				gitkit.CommitFile(t, fx.checkout, "own.txt", "v2", "own.txt v2")
				gitkit.CommitFile(t, fx.checkout, "other.txt", "other", "other.txt")
				for _, name := range []string{"own.txt", "other.txt"} {
					if err := os.WriteFile(filepath.Join(fx.checkout, name), []byte("dirty"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			},
			attempts: []refusalAttempt{{[]string{"--to", "start"}, []string{
				"git's keep form would overwrite uncommitted changes",
				"run `git checkout -- own.txt` to drop the run's own change",
				"commit other.txt, or restore it yourself",
				"re-run `lym webster reset --to start`",
			}}},
		},
	}
	for _, tc := range refusals {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newResetFixture(t, skipGit)
			tc.arrange(t, fx)
			for _, attempt := range tc.attempts {
				parts := make([]string, len(attempt.wantIn))
				for j, part := range attempt.wantIn {
					parts[j] = strings.ReplaceAll(part, "{base}", fx.base)
				}
				fx.wantRefusal(t, attempt.args, parts...)
			}
		})
	}
}

// remoteTip returns the SHA of the pair's task branch on the origin, or "" when it is absent.
func (fx *resetFixture) remoteTip(t *testing.T) string {
	t.Helper()
	fields := strings.Fields(gitkit.Git(t, fx.checkout, "ls-remote", "origin", "refs/heads/"+fx.branch))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// mutationKinds returns the kind of each entry of a decoded envelope's mutations.
func mutationKinds(mutations any) []string {
	var kinds []string
	entries, _ := mutations.([]any)
	for _, e := range entries {
		entry, _ := e.(map[string]any)
		kind, _ := entry["kind"].(string)
		kinds = append(kinds, kind)
	}
	return kinds
}

// statusFailingGit is a websterengine.Git that finds no merge in progress and fails every git status read.
// An archive-only reset to start of a state recording no start reaches no other method,
// so any other call panics on the nil embedded Git.
type statusFailingGit struct {
	websterengine.Git
}

func (statusFailingGit) MergeInProgress(string) (bool, error) { return false, nil }

func (statusFailingGit) DirtyPaths(string) ([]string, error) {
	return nil, errors.New("git status failed")
}

// refusalAttempt is one reset invocation and the parts its refusal must carry.
type refusalAttempt struct {
	args   []string
	wantIn []string
}
