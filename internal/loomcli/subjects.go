// subjects.go builds the identities a Bouncer re-entry compares.
// It covers the document, code and merge-in subjects of a tapestry, darn or sampler run's review segments.
// It also covers the record head and merge-in-only reads that go with them.
// It also covers the merge base reader of the task's diff.

package loomcli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// harnessOwnFiles are the worktree-relative files the harness itself writes into a task worktree.
// A code subject leaves each out of the task's patch while it is untracked.
var harnessOwnFiles = []string{".scratch_task.json"}

// documentSubject returns the identity of the artifacts paths name, in order.
// A carry-over block or an entry added to the decision record after the discussion never changes it.
// A directory counts as the plan it holds, which is its overview and its top-level card files:
// archived generations, the lens review and every other file are left out.
// Marking the plan approved never changes it.
// Creating an absent path changes it.
// When it returns no error, it always reports found and leaves Base empty.
func documentSubject(location *lymcwd.Location, paths []string) (shedadapters.Subject, bool, error) {
	decisionRecord := loomengine.DiscussionDecisionRecord(location)
	digest := sha256.New()
	for _, path := range paths {
		info, err := os.Stat(path)
		exists := !errors.Is(err, fs.ErrNotExist)
		if exists && err != nil {
			return shedadapters.Subject{}, false, fmt.Errorf("loom: read review artifact %s: %w", path, err)
		}
		kind := loomcore.ClassifySubjectPath(path, decisionRecord, exists, exists && info.IsDir())
		switch kind {
		case loomcore.SubjectPathAbsent:
			writeSubjectPart(digest, path, "absent", nil)
			continue
		case loomcore.SubjectPathPlan:
			if err := hashPlanDirectory(digest, path); err != nil {
				return shedadapters.Subject{}, false, err
			}
			continue
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return shedadapters.Subject{}, false, fmt.Errorf("loom: read review artifact %s: %w", path, err)
		}
		if kind == loomcore.SubjectPathDecisionRecord {
			content = discussionparser.IdentityText(content)
		}
		writeSubjectPart(digest, path, "file", content)
	}
	return shedadapters.Subject{Kind: shedadapters.SubjectDocument, Hash: hex.EncodeToString(digest.Sum(nil))}, true, nil
}

// hashPlanDirectory adds the plan generation in dir to digest.
// It hashes the overview's identity text first, then each top-level card file in name order.
func hashPlanDirectory(digest hash.Hash, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("loom: read review artifact directory %s: %w", dir, err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	for _, name := range loomcore.PlanSubjectFiles(names, planparser.IsTopLevelPlanFile) {
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("loom: read review artifact %s: %w", filepath.Join(dir, name), err)
		}
		if name == runplan.PlanOverviewFile {
			content = planparser.IdentityText(content)
		}
		writeSubjectPart(digest, filepath.Join(dir, name), "file", content)
	}
	return nil
}

// writeSubjectPart adds one named, length-framed part to digest, so no two part sequences share bytes.
func writeSubjectPart(digest hash.Hash, name, kind string, content []byte) {
	fmt.Fprintf(digest, "%s\x00%s\x00%d\x00", name, kind, len(content))
	digest.Write(content)
}

// taskMergeBase returns the reader of the commit the task's diff is taken from.
// That commit is the merge base of the task pair's HEAD with the parent tip the run's merge record names.
// The local parent branch can lag a tip the task merged.
// With no merge record, it is the merge base with that branch.
// An unreadable merge record counts as absent and is only logged at Warn.
// Each call reads the commit as it stands, a merge made after bootstrap included.
func taskMergeBase(l *lymcwd.Location) func() (string, error) {
	fallback := parentMergeBase(l)
	recordPath := landingshed.MergeRecordPath(loomengine.LoomScratchDir(l))
	return func() (string, error) {
		record, found, err := landingshed.ReadMergeRecord(recordPath)
		if err != nil {
			logger.Warn("loom: read the merge record for the task's merge base; falling back to the parent branch", "path", recordPath, "error", err)
			return fallback()
		}
		if !found || record.MergedTip == "" {
			return fallback()
		}
		handle, err := fabricengine.Open(l)
		if err != nil {
			return "", err
		}
		return handle.MergeBase(record.MergedTip)
	}
}

// codeSubject returns the identity of the task's diff against its merge base.
// A run with no recorded parent branch, a standalone run, answers not found, so its code segments write no records.
// The diff leaves out the run's own state directories and the files the harness itself writes into the worktree,
// while they are untracked.
// It holds none of the run's records.
// A change confined to those harness files, while they are untracked, reads as an unchanged subject.
func codeSubject(location *lymcwd.Location, runID string) (shedadapters.Subject, bool, error) {
	base, found, err := recordedTaskBase(location)
	if err != nil || !found {
		return shedadapters.Subject{}, false, err
	}
	handle, err := fabricengine.Open(location)
	if err != nil {
		return shedadapters.Subject{}, false, err
	}
	patch, err := handle.ReadTaskPatch(base, patchSkipEntries(location, runID))
	if err != nil {
		return shedadapters.Subject{}, false, err
	}
	return shedadapters.Subject{
		Kind:      shedadapters.SubjectCode,
		MergeBase: base,
		Head:      patch.Head,
		FullHash:  patch.FullHash,
		PatchID:   patch.PatchID,
		Base:      base,
		Patch:     patch.Full,
	}, true, nil
}

// recordedTaskBase returns the commit the task's diff is taken from.
// A run with no recorded parent branch, a standalone run, answers not found.
func recordedTaskBase(location *lymcwd.Location) (string, bool, error) {
	origin, found, err := fabricengine.ReadOrigin(location)
	if err != nil {
		return "", false, err
	}
	if !found || origin.ParentBranch == "" {
		return "", false, nil
	}
	base, err := taskMergeBase(location)()
	if err != nil {
		return "", false, err
	}
	return base, true, nil
}

// committedCodeDiff returns the reader of the task's committed diff, from its merge base to HEAD.
// It holds no uncommitted edit and no untracked file.
// A standalone run, which records no parent branch, reads as no diff.
// Each call reads the base and HEAD as they stand, commits made since the reader was returned included.
func committedCodeDiff(location *lymcwd.Location) func() (string, error) {
	return func() (string, error) {
		base, found, err := recordedTaskBase(location)
		if err != nil || !found {
			return "", err
		}
		handle, err := fabricengine.Open(location)
		if err != nil {
			return "", err
		}
		return handle.ReadCommittedDiff(base)
	}
}

// patchSkipEntries returns the skip entries of a code subject's patch.
// They are each of the run's own state directories under the worktree, as `/`-ended entries,
// then the files the harness writes into the worktree.
// A standalone run keeps those directories inside the worktree, which is where they would show as untracked.
func patchSkipEntries(location *lymcwd.Location, runID string) []string {
	geometry := hubgeom.WeaverGeometry(location)
	var skip []string
	for _, dir := range []string{geometry.RunDir, geometry.PlanDir, geometry.ScratchDir, shedrun.ScratchDir(location, runID)} {
		rel, err := filepath.Rel(location.WorktreePath(), dir)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		skip = append(skip, filepath.ToSlash(rel)+"/")
	}
	return append(skip, harnessOwnFiles...)
}

// recordHead returns the reader of the commit the run records' checkout stands at.
// Each call reads the head as it stands, one that moved included.
func recordHead(location *lymcwd.Location) func() (string, error) {
	return func() (string, error) {
		handle, err := fabricengine.Open(location)
		if err != nil {
			return "", err
		}
		return handle.RecordsHeadSHA()
	}
}

// parentMergeInOnly returns the seam that reports whether the task's history since a commit holds only merge-ins.
// The merge-ins are of the recorded parent branch, read against its tip as it stands on each call.
func parentMergeInOnly(location *lymcwd.Location) func(since string) (bool, error) {
	return func(since string) (bool, error) {
		parent, err := readRecordedParentBranch(location)
		if err != nil {
			return false, err
		}
		handle, err := fabricengine.Open(location)
		if err != nil {
			return false, err
		}
		tips, err := handle.ReadParentTips(parent, false)
		if err != nil {
			return false, err
		}
		return handle.MergeInOnly(since, tips.Local)
	}
}

// documentSubjectWithHead returns the seam that reports the identity of the given paths.
// Its Base is the record head, read after the paths are hashed.
func documentSubjectWithHead(location *lymcwd.Location, head func() (string, error)) func(paths []string) (shedadapters.Subject, bool, error) {
	return func(paths []string) (shedadapters.Subject, bool, error) {
		subject, found, err := documentSubject(location, paths)
		if err != nil || !found {
			return subject, found, err
		}
		subject.Base, err = head()
		if err != nil {
			return shedadapters.Subject{}, false, err
		}
		return subject, true, nil
	}
}
