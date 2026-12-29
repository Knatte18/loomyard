// landingrecord.go keeps Finalize's landing record and index row in the run's kept directory.
// The record holds the task tip kept before each merge-in and the commit that landed the run;
// the row summarises a landed run and is written once the landing commit is final.

package landingshed

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// keptRecordFailure ends the call as a failed stop for a landing record or index row that could not be kept.
// Every field of both comes from durable records, so the resumed landing writes the same.
func (fz *Finalize) keptRecordFailure(ctx context.Context, what string, err error) *ending {
	return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: %s: %w; way forward: run `lym loom resume`, which writes it again from the run's durable records", finalizeName, what, err))
}

// parentHoldsCommit reports whether commit is the parent branch's head or one of its ancestors.
// It reports false for an empty commit, and for every commit when Deps.IsAncestor is nil.
func (fz *Finalize) parentHoldsCommit(commit string) (bool, error) {
	if commit == "" || fz.deps.IsAncestor == nil {
		return false, nil
	}
	return fz.deps.IsAncestor(commit, "refs/heads/"+fz.deps.ParentBranch)
}

// keepTaskTip writes the task branch's tip into the landing record as its kept tip, before a merge-in.
// earlier is the merge record the last merge-in wrote.
// A record with no kept tip always takes the tip.
// A record that holds one keeps it when the task's tip is the commit the last merge-in left.
// It also keeps it when the tip is an ancestor of the parent branch.
// That is the case after a merge-in that fast-forwarded onto a hand merge.
// The record's first tip is the first tip kept, and no later merge-in moves it.
// With no kept directory told it keeps nothing.
func (fz *Finalize) keepTaskTip(earlier MergeRecord) error {
	if fz.deps.KeptDir == "" {
		return nil
	}
	head, err := fz.deps.TaskHead()
	if err != nil {
		return fmt.Errorf("landingshed: %s: read the task head: %w", finalizeName, err)
	}
	rec, _, err := shedrun.ReadLandingRecord(fz.deps.KeptDir)
	if err != nil {
		return fmt.Errorf("landingshed: %s: %w", finalizeName, err)
	}
	if rec.KeptTip != "" {
		stands := (earlier.MergeCommit != "" && head == earlier.MergeCommit) || (earlier.UpToDate && head == earlier.TaskHead)
		if !stands {
			if stands, err = fz.parentHoldsCommit(head); err != nil {
				return fmt.Errorf("landingshed: %s: test whether the parent holds the task tip: %w", finalizeName, err)
			}
		}
		if stands {
			return nil
		}
	}
	rec.FirstTip = cmp.Or(rec.FirstTip, rec.KeptTip, head)
	rec.KeptTip = head
	if err := shedrun.WriteLandingRecord(fz.deps.KeptDir, rec); err != nil {
		return fmt.Errorf("landingshed: %s: %w", finalizeName, err)
	}
	return nil
}

// taskTipBeforeMergeIns returns the task's tip from before its first merge-in: the landing record's first tip.
// A record with no first tip answers its kept tip.
// With no kept directory told, or a record that holds neither, it returns the task branch's ref.
func (fz *Finalize) taskTipBeforeMergeIns() (string, error) {
	branch := "refs/heads/" + fz.deps.TaskBranch
	if fz.deps.KeptDir == "" {
		return branch, nil
	}
	rec, _, err := shedrun.ReadLandingRecord(fz.deps.KeptDir)
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: %w", finalizeName, err)
	}
	return cmp.Or(rec.FirstTip, rec.KeptTip, branch), nil
}

// settleLanding settles the landing record's landing commit.
// made is a commit known to have landed the run, empty when none is known.
// A non-empty made becomes the landing commit.
// With none, a landing commit the parent holds is kept, and otherwise the commit is found from the kept tip,
// or the task's tip when the record holds no kept tip.
// A search that finds no commit records why there is none.
// With no kept directory told it settles nothing, and with no search told it settles nothing for an empty made.
// It returns the commit that landed the run as far as is known then, empty when none is.
// noneReason says why there is none when a search found no commit, and is empty otherwise.
func (fz *Finalize) settleLanding(made string) (commit, noneReason string, err error) {
	if fz.deps.KeptDir == "" {
		return made, "", nil
	}
	rec, _, err := shedrun.ReadLandingRecord(fz.deps.KeptDir)
	if err != nil {
		return "", "", fmt.Errorf("landingshed: %s: %w", finalizeName, err)
	}
	if made != "" {
		rec.LandingCommit, rec.NoLanding = made, ""
		return made, "", fz.writeLandingRecord(rec)
	}
	held, err := fz.parentHoldsCommit(rec.LandingCommit)
	if err != nil {
		return "", "", fmt.Errorf("landingshed: %s: test whether the parent holds the recorded landing commit: %w", finalizeName, err)
	}
	if held {
		return rec.LandingCommit, "", nil
	}
	if fz.deps.FindLanding == nil {
		return "", "", nil
	}
	tip := rec.KeptTip
	if tip == "" {
		if tip, err = fz.deps.TaskHead(); err != nil {
			return "", "", fmt.Errorf("landingshed: %s: read the task head: %w", finalizeName, err)
		}
	}
	search, err := fz.deps.FindLanding(tip)
	if err != nil {
		return "", "", fmt.Errorf("landingshed: %s: find the landing commit: %w", finalizeName, err)
	}
	rec.LandingCommit, rec.NoLanding = search.Commit, search.None
	return search.Commit, search.None, fz.writeLandingRecord(rec)
}

// writeLandingRecord writes rec as the run's landing record.
func (fz *Finalize) writeLandingRecord(rec shedrun.LandingRecord) error {
	if err := shedrun.WriteLandingRecord(fz.deps.KeptDir, rec); err != nil {
		return fmt.Errorf("landingshed: %s: %w", finalizeName, err)
	}
	return nil
}

// ownCommitToSettle returns the commit a landing of a run the parent already holds settles as its landing commit.
// It is commit when commit is the run's own and the landing record names no landing commit the parent holds.
// It is empty otherwise.
func (fz *Finalize) ownCommitToSettle(commit string, own bool) (string, error) {
	if !own {
		return "", nil
	}
	if fz.deps.KeptDir == "" {
		return commit, nil
	}
	rec, _, err := shedrun.ReadLandingRecord(fz.deps.KeptDir)
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: %w", finalizeName, err)
	}
	held, err := fz.parentHoldsCommit(rec.LandingCommit)
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: test whether the parent holds the recorded landing commit: %w", finalizeName, err)
	}
	if held {
		return "", nil
	}
	return commit, nil
}

// writeIndexRow writes the run's index row into the kept directory.
// The row is the told base, completed with the slug, the parent branch, the pull request's URL,
// and the landing commit with its committer time or why there is none.
// It writes nothing with no kept directory, no base or no commit time told.
func (fz *Finalize) writeIndexRow() error {
	if fz.deps.KeptDir == "" || fz.deps.IndexRowBase == nil || fz.deps.CommitTime == nil {
		return nil
	}
	row, err := fz.deps.IndexRowBase()
	if err != nil {
		return fmt.Errorf("landingshed: %s: read the index row's base: %w", finalizeName, err)
	}
	row.Slug, row.ParentBranch = fz.deps.Slug, fz.deps.ParentBranch
	rec, _, err := shedrun.ReadLandingRecord(fz.deps.KeptDir)
	if err != nil {
		return fmt.Errorf("landingshed: %s: %w", finalizeName, err)
	}
	if rec.LandingCommit != "" {
		committed, err := fz.deps.CommitTime(rec.LandingCommit)
		if err != nil {
			return fmt.Errorf("landingshed: %s: read the time of landing commit %s: %w", finalizeName, rec.LandingCommit, err)
		}
		row.LandingCommit, row.LandingTime = rec.LandingCommit, committed.UTC().Format(time.RFC3339)
	} else {
		row.NoLanding = rec.NoLanding
	}
	if row.PullRequestURL, err = fz.pullRequestURL(); err != nil {
		return fmt.Errorf("landingshed: %s: read the pull request's URL: %w", finalizeName, err)
	}
	if err := shedrun.WriteIndexRow(fz.deps.KeptDir, row); err != nil {
		return fmt.Errorf("landingshed: %s: %w", finalizeName, err)
	}
	return nil
}

// pullRequestURL returns the URL of the run's pull request, empty when it has none.
// The run's own pull request record takes precedence over the beam's landing record.
func (fz *Finalize) pullRequestURL() (string, error) {
	pr := fz.deps.PullRequest
	if pr.RecordPath != "" {
		rec, found, err := pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath)
		if err != nil {
			return "", err
		}
		if found && rec.URL != "" {
			return rec.URL, nil
		}
	}
	if pr.BeamRecord == nil {
		return "", nil
	}
	beam, recorded, err := pr.BeamRecord()
	if err != nil || !recorded {
		return "", err
	}
	return beam.URL, nil
}
