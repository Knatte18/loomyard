// resetflow_test.go drives the reset verb's cobra command over real git and both origins.

package webstercli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// seedResetRun commits a base and a later commit on the pair's branch and saves a run whose batch 1 started at the base.
// It returns the base commit and the saved state.
func (r *cliRig) seedResetRun(t *testing.T) (string, *websterengine.State) {
	t.Helper()
	base := r.commit(t, "base.txt", "base", "base commit")
	st := r.seedRun(t, oneCardPlan())
	r.commit(t, "later.txt", "later", "later commit")
	st.Batches = map[int]*websterengine.BatchState{1: {Slug: "only", Kind: "fork", StartSHA: base}}
	r.save(t, st)
	return base, st
}

// originTip returns the commit branch names in the bare origin.
func originTip(t *testing.T, origin, branch string) string {
	t.Helper()
	return gitkit.RevParse(t, origin, "refs/heads/"+branch)
}

// wantRecordsPushed fails unless the records origin holds the records worktree's HEAD.
func (r *cliRig) wantRecordsPushed(t *testing.T) {
	t.Helper()
	records := fabricengine.RecordsWorktree(r.loc)
	got := originTip(t, r.hub.RecordsBare, gitkit.CurrentBranch(t, records))
	if want := gitkit.RevParse(t, records, "HEAD"); got != want {
		t.Errorf("records origin's branch = %s; want the pushed records head %s", got, want)
	}
}

// wantNoRun fails unless the run record is archived away.
func (r *cliRig) wantNoRun(t *testing.T) {
	t.Helper()
	if st, err := websterengine.LoadState(r.cli.geom.WebsterDir, r.cli.geom.ScratchDir); st != nil || err != nil {
		t.Errorf("LoadState() = %+v, %v; want the run record archived", st, err)
	}
}

// TestResetVerbFlow drives the reset verb's moves and refusals over a hub holding one pair.
func TestResetVerbFlow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("start moves both branches back, archives the run and pushes the records", func(t *testing.T) {
		t.Parallel()
		r := newCLIRig(t)
		base, _ := r.seedResetRun(t)
		branch := gitkit.CurrentBranch(t, r.root)
		gitkit.Git(t, r.root, "push", "-q", "origin", branch)

		envelope := r.run(t, "reset", "--to", "start")

		requireKeys(t, envelope, true, "target", "sha", "moved")
		if envelope["target"] != "start" || envelope["sha"] != base || envelope["moved"] != true || envelope["push_error"] != nil {
			t.Errorf("envelope = %v; want target start moved to %s with no push_error", envelope, base)
		}
		if got := gitkit.RevParse(t, r.root, "HEAD"); got != base {
			t.Errorf("HEAD = %s; want %s", got, base)
		}
		if got := originTip(t, r.hub.CodeBare, branch); got != base {
			t.Errorf("origin's branch = %s; want %s", got, base)
		}
		r.wantNoRun(t)
		r.wantRecordsPushed(t)
		// The run's last transition names the tip the reset moved to, not the tip it dropped.
		message := gitkit.Git(t, fabricengine.RecordsWorktree(r.loc), "log", "-1", "--format=%B")
		if want := "Run-Transition: " + r.loc.WorktreeName; !strings.Contains(message, want) {
			t.Errorf("records HEAD message = %q; want it to hold %q", message, want)
		}
		if tip, ok := fabricengine.TaskCommitOf(message); !ok || tip != base {
			t.Errorf("TaskCommitOf(records HEAD message) = %q, %v; want %q, true", tip, ok, base)
		}
	})

	t.Run("an unreachable records origin leaves an owed push of the run", func(t *testing.T) {
		t.Parallel()
		r := newCLIRig(t)
		r.seedResetRun(t)
		records := fabricengine.RecordsWorktree(r.loc)
		gitkit.AllowHTTPTransport(t, records)
		gitkit.Git(t, records, "remote", "set-url", "origin", "http://127.0.0.1:1/x")
		r.cli.pushRecords = pushPairRecords(r.loc, r.loc.WorktreeName, func(time.Duration) {})

		envelope := r.run(t, "reset", "--to", "start")

		requireKeys(t, envelope, true, "push_error")
		owed, err := fabricengine.FailedPushesOwedBy(r.loc.HubPath, r.loc.WorktreeName)
		if err != nil || len(owed) == 0 {
			t.Errorf("FailedPushesOwedBy() = %+v, %v; want an owed push of the run", owed, err)
		}
	})

	t.Run("a checkout rewrite failing after the remote moved is partial and a re-run converges", func(t *testing.T) {
		t.Parallel()
		r := newCLIRig(t)
		base, _ := r.seedResetRun(t)
		branch := gitkit.CurrentBranch(t, r.root)
		gitkit.Git(t, r.root, "push", "-q", "origin", branch)
		indexLock := gitkit.Git(t, r.root, "rev-parse", "--path-format=absolute", "--git-path", "index.lock")
		if err := os.WriteFile(indexLock, nil, 0o644); err != nil {
			t.Fatal(err)
		}

		envelope := r.run(t, "reset", "--to", "start")

		requireKeys(t, envelope, false, "mutations")
		if envelope["partial"] != true {
			t.Errorf("envelope = %v; want partial true", envelope)
		}
		if got := originTip(t, r.hub.CodeBare, branch); got != base {
			t.Errorf("origin's branch = %s; want %s", got, base)
		}
		if err := os.Remove(indexLock); err != nil {
			t.Fatal(err)
		}
		envelope = r.run(t, "reset", "--to", "start")
		requireKeys(t, envelope, true, "partial")
		if got := gitkit.RevParse(t, r.root, "HEAD"); got != base || envelope["partial"] != false {
			t.Errorf("re-run = %v, HEAD %s; want a whole reset at %s", envelope, got, base)
		}
	})

	t.Run("a standalone reset keeps uncommitted changes and refuses to overwrite one", func(t *testing.T) {
		t.Parallel()
		r := newCLIRig(t)
		base, _ := r.seedResetRun(t)
		r.cli.openFabric, r.cli.parentBranch, r.cli.pushRecords = nil, nil, nil
		head := gitkit.RevParse(t, r.root, "HEAD")
		later := filepath.Join(r.root, "later.txt")
		if err := os.WriteFile(later, []byte("dirty"), 0o644); err != nil {
			t.Fatal(err)
		}

		requireKeys(t, r.run(t, "reset", "--to", "start"), false)

		if got := gitkit.RevParse(t, r.root, "HEAD"); got != head {
			t.Errorf("a refused reset moved HEAD from %s to %s", head, got)
		}
		if got, err := os.ReadFile(later); err != nil || string(got) != "dirty" {
			t.Errorf("later.txt = %q, %v; want the uncommitted change kept", got, err)
		}

		gitkit.Git(t, r.root, "checkout", "--", "later.txt")
		if err := os.WriteFile(filepath.Join(r.root, "untracked.txt"), []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		envelope := r.run(t, "reset", "--to", "start")
		requireKeys(t, envelope, true, "uncommitted")
		if got, _ := envelope["uncommitted"].([]any); len(got) != 1 || got[0] != "untracked.txt" {
			t.Errorf("uncommitted = %v; want only untracked.txt", envelope["uncommitted"])
		}
		if got := gitkit.RevParse(t, r.root, "HEAD"); got != base {
			t.Errorf("HEAD = %s; want %s", got, base)
		}
	})

	t.Run("each recorded target moves to its commit", func(t *testing.T) {
		t.Parallel()
		finished := func(st *websterengine.State, base string) {
			st.Batches[1].Terminal, st.Batches[1].Status = true, websterengine.DigestStatusDone
			st.Batches[1].Digest = &websterengine.Digest{Status: websterengine.DigestStatusDone, HeadSHA: base}
		}
		tests := []struct {
			target string
			args   []string
			// record writes what the target reads, naming base.
			record func(t *testing.T, r *cliRig, st *websterengine.State, base string)
		}{
			{"pre-fix", []string{"reset", "--to", "pre-fix"}, func(_ *testing.T, _ *cliRig, st *websterengine.State, base string) {
				st.PreFixHead = base
			}},
			{"last-batch-head", []string{"reset", "--to", "last-batch-head"}, func(_ *testing.T, _ *cliRig, st *websterengine.State, base string) {
				finished(st, base)
			}},
			{"batch-start", []string{"reset", "--to", "batch-start", "--batch", "1"}, func(_ *testing.T, _ *cliRig, st *websterengine.State, base string) {
				finished(st, base)
			}},
			{"report-head", []string{"reset", "--to", "report-head", "--batch", "1"}, func(t *testing.T, r *cliRig, _ *websterengine.State, base string) {
				if err := os.MkdirAll(r.cli.geom.ReportsDir, 0o755); err != nil {
					t.Fatal(err)
				}
				report := &websterengine.Report{Status: websterengine.ReportStatusOK, HeadSHA: base}
				if err := websterengine.WriteReport(filepath.Join(r.cli.geom.ReportsDir, websterengine.ReportFileName(1, "only")), report); err != nil {
					t.Fatalf("WriteReport: %v", err)
				}
			}},
		}
		for _, tt := range tests {
			t.Run(tt.target, func(t *testing.T) {
				t.Parallel()
				r := newCLIRig(t)
				base, st := r.seedResetRun(t)
				tt.record(t, r, st, base)
				st.PreFixHead, st.FixedBase, st.FixedHead = base, base, base
				st.Batches[1].Recoveries, st.Batches[1].RecoveryStartSHA = 2, base
				st.Batches[1].EarlierSignatureChanges = []websterengine.ReportSignatureChange{{Target: "a#F", Built: "()"}}
				r.save(t, st)

				envelope := r.run(t, tt.args...)

				requireKeys(t, envelope, true, "target", "sha")
				if envelope["target"] != tt.target || envelope["sha"] != base || envelope["push_error"] != nil {
					t.Errorf("envelope = %v; want target %s at %s with no push_error", envelope, tt.target, base)
				}
				if got := gitkit.RevParse(t, r.root, "HEAD"); got != base {
					t.Errorf("HEAD = %s; want %s", got, base)
				}
				after := r.state(t)
				if after.PreFixHead != "" || after.FixedBase != "" || after.FixedHead != "" {
					t.Errorf("PreFixHead, FixedBase, FixedHead = %q, %q, %q; want them cleared", after.PreFixHead, after.FixedBase, after.FixedHead)
				}
				// Only the batch-start move gives the batch its recoveries back and drops the signatures its commits built.
				wantRecoveries, wantChanges := 2, 1
				if tt.target == "batch-start" {
					wantRecoveries, wantChanges = 0, 0
				}
				if bs := after.Batches[1]; bs.Recoveries != wantRecoveries || len(bs.EarlierSignatureChanges) != wantChanges {
					t.Errorf("batch 1 = %d recoveries, %v; want %d recoveries and %d signature changes", bs.Recoveries, bs.EarlierSignatureChanges, wantRecoveries, wantChanges)
				}
			})
		}
	})

	t.Run("refuses off the task branch", func(t *testing.T) {
		t.Parallel()
		r := newCLIRig(t)
		r.seedResetRun(t)
		branch := gitkit.CurrentBranch(t, r.root)
		tip := gitkit.RevParse(t, r.root, "HEAD")
		parent, err := r.cli.parentBranch()
		if err != nil {
			t.Fatalf("parentBranch: %v", err)
		}
		refused := func(args ...string) {
			t.Helper()
			gitkit.Git(t, r.root, args...)
			head := gitkit.RevParse(t, r.root, "HEAD")
			requireKeys(t, r.run(t, "reset", "--to", "start"), false)
			if got := gitkit.RevParse(t, r.root, "HEAD"); got != head {
				t.Errorf("a refused reset moved HEAD from %s to %s", head, got)
			}
			if got := gitkit.RevParse(t, r.root, "refs/heads/"+branch); got != tip {
				t.Errorf("a refused reset moved the task branch from %s to %s", tip, got)
			}
		}

		refused("checkout", "-q", "--detach")
		refused("switch", "-q", "--ignore-other-worktrees", parent)
	})

	t.Run("a failed correspondence record refuses and still pushes the records", func(t *testing.T) {
		t.Parallel()
		r := newCLIRig(t)
		base, _ := r.seedResetRun(t)
		r.failCorrespondenceRecord(t)

		envelope := r.run(t, "reset", "--to", "start")

		requireKeys(t, envelope, false)
		if envelope["push_error"] != nil {
			t.Errorf("push_error = %v; want the records pushed", envelope["push_error"])
		}
		if got := gitkit.RevParse(t, r.root, "HEAD"); got != base {
			t.Errorf("HEAD = %s; want %s", got, base)
		}
		if got := r.recordsSubject(t); got != "webster: reset" {
			t.Errorf("records HEAD subject = %q; want the reset's commit", got)
		}
		r.wantRecordsPushed(t)
	})
}
