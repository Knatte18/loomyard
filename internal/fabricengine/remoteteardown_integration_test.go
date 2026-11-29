// remoteteardown_integration_test.go covers the teardown child running a hand-written job against a real hub.
// It checks what the child reads, the order of its remote steps under the teardown lock and what it records.
// It also checks what a failure that only git shows leaves behind.
// It also covers the push of the archive tags an earlier teardown left owed.
//
// Every hub is built through hubforge.CopyHub, with the hub's RecordsBare as the weft origin.
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// childFixture is a hub as a removal hands it to its child:
// a weft tip origin does not have, with the sibling worktree and the local branch already gone.
type childFixture struct {
	hub        *hubforge.Hub
	weftRoot   string
	weftBranch string
	tip        string
	job        fabriccore.TeardownJob
}

// newChildFixture builds the fixture for slug; its job deletes the weft branch on origin.
func newChildFixture(t *testing.T, slug string) childFixture {
	t.Helper()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{})
	cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(l))
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	weftBranch := fabriclayout.RecordsBranchName(cfg.BranchPrefix + slug)
	tip := gitkit.CommitFile(t, h.PairRecordsSibling(slug), "_lym/record.txt", "run record\n", "record")
	weftRoot := mustRecordsRepoRoot(t, l)
	gitkit.MustRun(t, weftRoot, "git", "worktree", "remove", "--force", h.PairRecordsSibling(slug))
	gitkit.MustRun(t, weftRoot, "git", "branch", "-D", weftBranch)
	return childFixture{hub: h, weftRoot: weftRoot, weftBranch: weftBranch, tip: tip, job: fabriccore.TeardownJob{
		Kind: fabriccore.TeardownKindRemove, Slug: slug, Worktree: l.WorktreePath(),
		WeftBranch: weftBranch, WeftTip: tip, DeleteWeftOnOrigin: true,
	}}
}

// runChild hands f's job to RunTeardownChild.
func (f childFixture) runChild(t *testing.T) {
	t.Helper()

	raw, err := json.Marshal(f.job)
	if err != nil {
		t.Fatalf("marshal the job: %v", err)
	}
	var signal strings.Builder
	if err := fabricengine.RunTeardownChild(f.hub.Path, f.job.Slug, false, time.Second, bytes.NewReader(raw), &signal); err != nil {
		t.Fatalf("RunTeardownChild() error = %v; want nil", err)
	}
}

// originBranch returns the tip of f's weft branch on origin, empty when origin lacks it.
func (f childFixture) originBranch(t *testing.T) string {
	t.Helper()

	out, err := gitexec.Run([]string{"for-each-ref", "--format=%(objectname)", "refs/heads/" + f.weftBranch}, f.hub.RecordsBare)
	if err != nil {
		t.Fatalf("read the weft branch on origin: %v", err)
	}
	return strings.TrimSpace(out)
}

// recordChildNotices installs a push notifier that records each notice line until the test ends.
func recordChildNotices(t *testing.T) *[]string {
	t.Helper()

	var notices []string
	t.Cleanup(fabricengine.InstallPushNotifier(func(_ string, notice fabriclayout.PushNotice) (bool, error) {
		notices = append(notices, notice.Line)
		return true, nil
	}))
	return &notices
}

// installUpdateHook writes an update hook into the bare repository at bare.
// The hook runs body, where $1 is the ref, $2 the old tip and $3 the new tip.
func installUpdateHook(t *testing.T, bare, body string) {
	t.Helper()

	script := "#!/bin/sh\n" + body + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bare, "hooks", "update"), []byte(script), 0o755); err != nil {
		t.Fatalf("install the update hook on %s: %v", bare, err)
	}
}

// TestRunTeardownChild_RunsTheRemoteStepsInOrderUnderTheLock covers the detached half of a removal.
// The child reads the job's facts, pushes the tip, tags it and then deletes the branch on origin.
// It holds the teardown lock at each step and releases it on return.
// A failed step keeps the branch, mails one notice and keeps the pending record.
// A failed read of origin's archive tags fails the push of an earlier teardown's tags with the read's transport error.
// The rows set package-level hooks and install the process's push notifier.
// So neither the test nor its rows are parallel.
func TestRunTeardownChild_RunsTheRemoteStepsInOrderUnderTheLock(t *testing.T) {
	tiergate.Require(t, 1)

	t.Run("ReadsPushesTagsAndDeletesUnderTheLock", func(t *testing.T) {
		f := newChildFixture(t, "child-order")
		l := f.hub.Location
		wantTag := wantArchiveTag(f.job.Slug, f.tip)
		before := f.originBranch(t)

		snapshot, err := fabricengine.RemoteTeardownSnapshotForTest(l, f.job)
		if err != nil {
			t.Fatalf("RemoteTeardownSnapshotForTest() error = %v", err)
		}
		if want := []fabriccore.Phase{fabriccore.PhaseUnderLock, fabriccore.PhaseOrigin}; !slices.Equal(snapshot.Phases, want) {
			t.Errorf("phases read = %v; want %v", snapshot.Phases, want)
		}
		records := snapshot.Teardown.Records
		if !records.HasOrigin || records.Tip != f.tip || records.OriginTip != before || records.OriginHoldsTip || records.BehindRead || len(records.LocalTags) != 0 {
			t.Errorf("records side = %+v; want the tip %s, origin at %s not holding it, no tag and no ancestry read after the push", records, f.tip, before)
		}

		lockPath := fabriclayout.TeardownLockPath(l.HubPath, f.job.Slug)
		lockHeld := func() bool {
			held, acquired, err := lock.TryAcquireReadLock(lockPath)
			if err != nil {
				t.Errorf("TryAcquireReadLock() error = %v", err)
			}
			if acquired {
				_ = held.Release()
			}
			return !acquired
		}
		notices := recordChildNotices(t)
		var events []string
		fabricengine.SetArchiveTagPushHookForTest(t, func(string) error {
			events = append(events, "tag")
			if got := gitkit.RevParse(t, f.hub.RecordsBare, f.weftBranch); got != f.tip {
				t.Errorf("origin weft branch at the tag push = %s; want the tip %s pushed first", got, f.tip)
			}
			if !lockHeld() {
				t.Errorf("teardown lock free at the tag push; want it held")
			}
			return nil
		})
		fabricengine.SetRemoveBeforeWeftDeleteHookForTest(t, func() {
			events = append(events, "delete")
			if got := tagTargetAt(t, f.hub.RecordsBare, wantTag); got != f.tip {
				t.Errorf("origin tag %s at the delete points at %q; want the tip %s pushed first", wantTag, got, f.tip)
			}
			if !lockHeld() {
				t.Errorf("teardown lock free at the last remote step; want it held")
			}
		})

		f.runChild(t)

		if want := []string{"tag", "delete"}; !slices.Equal(events, want) {
			t.Errorf("remote steps = %v; want %v", events, want)
		}
		if got := f.originBranch(t); got != "" {
			t.Errorf("origin weft branch = %q; want it deleted", got)
		}
		if lockHeld() {
			t.Errorf("teardown lock still held after RunTeardownChild returned; want it released")
		}
		if len(*notices) != 0 {
			t.Errorf("notices = %q; want none", *notices)
		}
	})

	t.Run("ARefusedBranchPushStillArchivesTheTip", func(t *testing.T) {
		f := newChildFixture(t, "child-refused-push")
		installUpdateHook(t, f.hub.RecordsBare, `if [ "$1" = "refs/heads/`+f.weftBranch+`" ]; then exit 1; fi`)
		before := f.originBranch(t)

		if err := fabricengine.RunRemoteTeardownForTest(f.hub.Location, f.job); err != nil {
			t.Fatalf("the remote steps' error = %v; want a refused branch push to fail nothing", err)
		}

		if got := tagTargetAt(t, f.hub.RecordsBare, wantArchiveTag(f.job.Slug, f.tip)); got != f.tip {
			t.Errorf("origin archive tag points at %q; want the tip %s", got, f.tip)
		}
		// The hook refuses the push and the later delete alike, so an unmoved branch shows it ran.
		if got := f.originBranch(t); got != before {
			t.Errorf("origin weft branch = %q; want it left at %s", got, before)
		}
	})

	// failedStep runs f's job twice and asserts the notice and the kept pending record.
	// The first run reads the error the steps end in, and the second runs the job as the child.
	failedStep := func(t *testing.T, f childFixture, wantInError []string) error {
		t.Helper()
		notices := recordChildNotices(t)

		err := fabricengine.RunRemoteTeardownForTest(f.hub.Location, f.job)
		if !errors.Is(err, fabricengine.ErrArchiveFailed) {
			t.Fatalf("the remote steps' error = %v; want one wrapping ErrArchiveFailed", err)
		}
		for _, want := range wantInError {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q; want it to hold %q", err, want)
			}
		}
		f.runChild(t)

		if len(*notices) != 1 || !strings.Contains((*notices)[0], "the archive of its records") {
			t.Errorf("notices = %q; want one of the failed records archive", *notices)
		}
		pending, listErr := fabricengine.PendingTeardowns(f.hub.Path)
		if listErr != nil || len(pending) != 1 || pending[0].Slug != f.job.Slug {
			t.Errorf("PendingTeardowns() = %+v, %v; want the record of %s kept", pending, listErr, f.job.Slug)
		}
		return err
	}

	t.Run("AClashingTagStopsBeforeAnyDeleteOnOrigin", func(t *testing.T) {
		f := newChildFixture(t, "child-clash")
		pushCommitToOrigin(t, f.hub.RecordsBare, f.weftBranch)
		diverged := f.originBranch(t)
		clashing := wantArchiveTag(f.job.Slug, diverged)
		gitkit.MustRun(t, f.weftRoot, "git", "tag", clashing, f.tip)

		failedStep(t, f, []string{clashing, "already exists"})

		if got := f.originBranch(t); got != diverged {
			t.Errorf("origin weft branch = %q; want it kept at %s", got, diverged)
		}
	})

	t.Run("AnUnreachableOriginNamesTheArchiveTag", func(t *testing.T) {
		f := newChildFixture(t, "child-broken")
		mustBreakOrigin(t, f.weftRoot)

		err := failedStep(t, f, []string{wantArchiveTag(f.job.Slug, f.tip)})

		if !gitexec.IsTransportFailure(err) {
			t.Errorf("error = %v; want a git transport failure", err)
		}
	})

	t.Run("AnUnreachableOriginFailsTheOwedTagPushWithItsTransportError", func(t *testing.T) {
		f := newChildFixture(t, "child-owed-broken")
		gitkit.MustRun(t, f.weftRoot, "git", "tag", wantArchiveTag(f.job.Slug, gitkit.RevParse(t, f.weftRoot, "HEAD")))
		mustBreakOrigin(t, f.weftRoot)

		err := fabricengine.PushOwedTagsForTest(f.hub.Location, f.job)

		if !errors.Is(err, fabricengine.ErrArchiveFailed) {
			t.Errorf("PushOwedTagsForTest() error = %v; want one wrapping ErrArchiveFailed", err)
		}
		if !gitexec.IsTransportFailure(err) {
			t.Errorf("PushOwedTagsForTest() error = %v; want it to wrap the read's git transport failure", err)
		}
	})

	t.Run("AFailedTaskTipLookupFailsTheTaskDeleteAlone", func(t *testing.T) {
		f := newChildFixture(t, "child-task-lookup")
		f.job.WarpBranch, f.job.DeleteTaskOnOrigin = f.job.Slug, true
		gitkit.MustRun(t, f.hub.Location.WorktreePath(), "git", "remote", "set-url", "origin", t.TempDir())
		notices := recordChildNotices(t)

		f.runChild(t)

		if len(*notices) != 1 {
			t.Fatalf("notices = %q; want exactly one", *notices)
		}
		got := (*notices)[0]
		if !strings.Contains(got, "the delete of its task branch on origin: look up branch") || strings.Contains(got, "the archive of its records") {
			t.Errorf("notice = %q; want the task branch's delete failed with the lookup's text, and no failed records archive", got)
		}
	})
}
