// judgesnapshot.go records the state of both checkouts and the scratch directory before the judge runs.
// It also compares that state with the current one to name what the judge session changed.

package driftengine

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	// judgeSnapshotFileName is the snapshot record's file name under the snapshot directory.
	judgeSnapshotFileName = "snapshot.json"
	// judgeSnapshotUntrackedDir holds the copies of the untracked files, one subdirectory per checkout.
	judgeSnapshotUntrackedDir = "untracked"
	// judgeSnapshotRecordCopy is the copy of the decision record as the records checkout held it, beside the record.
	judgeSnapshotRecordCopy = "decision-record.md"
	// absentHash is the content hash recorded for a path that is not on disk.
	absentHash = "absent"
)

// CheckoutSnapshot is what one checkout held when the snapshot was taken.
type CheckoutSnapshot struct {
	// Root is the checkout's absolute directory.
	Root string `json:"root"`
	Head string `json:"head"`
	// Changed maps each changed tracked path to the hash of its content, or to the absent marker for a deleted path.
	Changed map[string]string `json:"changed,omitempty"`
	// Untracked maps each untracked path to the hash of its content.
	Untracked map[string]string `json:"untracked,omitempty"`
}

// JudgeSnapshot is the state of both checkouts and the current capture's scratch directory when the judge was spawned.
type JudgeSnapshot struct {
	Code    CheckoutSnapshot `json:"code"`
	Records CheckoutSnapshot `json:"records"`
	// ScratchDir is the current capture's scratch directory.
	ScratchDir string `json:"scratch_dir,omitempty"`
	// Scratch maps each file of the scratch directory, by slash-separated path, to the hash of its content.
	Scratch map[string]string `json:"scratch,omitempty"`
}

// RecordsCommit is one commit of the records checkout.
type RecordsCommit struct {
	// Paths are the records paths the commit changed, relative to the records checkout's root.
	Paths []string
	// LymsOwn is true for a commit lym makes of files it rewrote or moved itself:
	// the hub config reconcile's, and the settle of a run an earlier build started.
	LymsOwn bool
}

// GuardChange is one change the judge snapshot names.
type GuardChange struct {
	// Text names the change, such as "code: a.go was changed".
	Text string
	// Path is the changed file's absolute path, and empty for a moved HEAD or a deleted path.
	Path string
}

// lockDecisionRecord takes the run's decision lock when Deps.DecisionRecord and Deps.LockDecisionRecord are set,
// so no read of the record sees a decision verb's write before its commit.
// It returns the release, which does nothing when no lock was taken.
func lockDecisionRecord(d Deps) (func(), error) {
	if d.DecisionRecord == "" || d.LockDecisionRecord == nil {
		return func() {}, nil
	}
	release, err := d.LockDecisionRecord()
	if err != nil {
		return nil, fmt.Errorf("drift: take the run's decision lock: %w", err)
	}
	return func() { _ = release() }, nil
}

// contentHash returns the sha256 of the file at path, or the absent marker when the file does not exist.
func contentHash(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return absentHash, nil
	}
	if err != nil {
		return "", fmt.Errorf("drift: hash %s: %w", path, err)
	}
	return hashBytes(data), nil
}

// hashBytes returns the sha256 of data, the content hash the snapshot records.
func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// hashDirectory maps each regular file under dir, by slash-separated relative path, to the hash of its content.
func hashDirectory(dir string) (map[string]string, error) {
	hashes := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		hash, err := contentHash(path)
		if err != nil {
			return err
		}
		hashes[filepath.ToSlash(relative)] = hash
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("drift: hash the directory %s: %w", dir, err)
	}
	return hashes, nil
}

// snapshotCheckout records the checkout's HEAD and the content of its changed and untracked paths.
// It copies each untracked file under copyDir.
func snapshotCheckout(checkout fabriclayout.CheckoutState, copyDir string) (CheckoutSnapshot, error) {
	snapshot := CheckoutSnapshot{Root: checkout.Root, Head: checkout.Head, Changed: map[string]string{}, Untracked: map[string]string{}}
	for _, rel := range checkout.Changed {
		hash, err := contentHash(filepath.Join(checkout.Root, filepath.FromSlash(rel)))
		if err != nil {
			return CheckoutSnapshot{}, err
		}
		snapshot.Changed[rel] = hash
	}
	for _, rel := range checkout.Untracked {
		source := filepath.Join(checkout.Root, filepath.FromSlash(rel))
		hash, err := contentHash(source)
		if err != nil {
			return CheckoutSnapshot{}, err
		}
		snapshot.Untracked[rel] = hash
		if hash == absentHash {
			continue
		}
		if err := copyFile(source, filepath.Join(copyDir, filepath.FromSlash(rel))); err != nil {
			return CheckoutSnapshot{}, err
		}
	}
	return snapshot, nil
}

// judgeSnapshotLock returns the lock file of the snapshot record, beside it.
func judgeSnapshotLock(d Deps) string {
	return filepath.Join(d.JudgeSnapshotDir, judgeSnapshotFileName+".lock")
}

// TakeJudgeSnapshot records the state of both checkouts and of scratchDir.
// It replaces any earlier snapshot in Deps.JudgeSnapshotDir.
// The record holds each checkout's HEAD and a content hash of every changed tracked path and every untracked path.
// It also holds the path and hash of every file under scratchDir.
// A copy of each untracked file lies beside the record.
// So does a copy of the decision record Deps.DecisionRecord names when the records checkout holds it.
// That copy is never a decision verb's uncommitted write.
// The earlier record is replaced atomically, so a reader never finds the snapshot gone while one is taken.
func TakeJudgeSnapshot(d Deps, scratchDir string) (JudgeSnapshot, error) {
	err := requireSeams("the judge snapshot",
		seam{"Checkouts", d.Checkouts != nil},
		seam{"JudgeSnapshotDir", d.JudgeSnapshotDir != ""},
	)
	if err != nil {
		return JudgeSnapshot{}, err
	}
	release, err := lockDecisionRecord(d)
	if err != nil {
		return JudgeSnapshot{}, err
	}
	defer release()
	code, records, err := d.Checkouts()
	if err != nil {
		return JudgeSnapshot{}, fmt.Errorf("drift: read both checkouts for the judge snapshot: %w", err)
	}
	copies := filepath.Join(d.JudgeSnapshotDir, judgeSnapshotUntrackedDir)
	if err := os.RemoveAll(copies); err != nil {
		return JudgeSnapshot{}, fmt.Errorf("drift: clear the judge snapshot's copies %s: %w", copies, err)
	}
	recordCopy := filepath.Join(d.JudgeSnapshotDir, judgeSnapshotRecordCopy)
	if err := os.Remove(recordCopy); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return JudgeSnapshot{}, fmt.Errorf("drift: clear the judge snapshot's copy of the decision record %s: %w", recordCopy, err)
	}

	snapshot := JudgeSnapshot{ScratchDir: scratchDir}
	if snapshot.Code, err = snapshotCheckout(code, filepath.Join(copies, "code")); err != nil {
		return JudgeSnapshot{}, err
	}
	if snapshot.Records, err = snapshotCheckout(records, filepath.Join(copies, "records")); err != nil {
		return JudgeSnapshot{}, err
	}
	if d.DecisionRecord != "" {
		source, err := recordsCheckoutPath(d, records.Root, d.DecisionRecord)
		if err != nil {
			return JudgeSnapshot{}, err
		}
		if _, statErr := os.Stat(source); statErr == nil {
			if err := copyFile(source, recordCopy); err != nil {
				return JudgeSnapshot{}, err
			}
		}
	}
	if scratchDir != "" {
		if _, statErr := os.Stat(scratchDir); statErr == nil {
			if snapshot.Scratch, err = hashDirectory(scratchDir); err != nil {
				return JudgeSnapshot{}, err
			}
		}
	}
	if err := state.WriteJSON(filepath.Join(d.JudgeSnapshotDir, judgeSnapshotFileName), judgeSnapshotLock(d), snapshot); err != nil {
		return JudgeSnapshot{}, fmt.Errorf("drift: write the judge snapshot: %w", err)
	}
	return snapshot, nil
}

// ReadJudgeSnapshot reads the judge snapshot record, answering found false when it is gone.
func ReadJudgeSnapshot(d Deps) (JudgeSnapshot, bool, error) {
	if err := requireSeams("the judge snapshot", seam{"JudgeSnapshotDir", d.JudgeSnapshotDir != ""}); err != nil {
		return JudgeSnapshot{}, false, err
	}
	snapshot, found, err := state.ReadJSON[JudgeSnapshot](filepath.Join(d.JudgeSnapshotDir, judgeSnapshotFileName), judgeSnapshotLock(d))
	if err != nil {
		return JudgeSnapshot{}, false, fmt.Errorf("drift: read the judge snapshot: %w", err)
	}
	return snapshot, found, nil
}

// The verbs a guard change names a changed, added or deleted path with.
const (
	pathChanged = "changed"
	pathAdded   = "added"
	pathDeleted = "deleted"
)

// pathChangeText names the change verb made to the path rel of the part of the snapshot label names.
func pathChangeText(label, rel, verb string) string {
	return fmt.Sprintf("%s: %s was %s", label, rel, verb)
}

// haltedPaths returns the `<label>:<path>` of each path the guard halt named as changed, added or deleted.
// A nil halt names none.
func haltedPaths(halt *GuardHalt) map[string]bool {
	paths := map[string]bool{}
	if halt == nil {
		return paths
	}
	for _, text := range halt.Changes {
		label, rest, found := strings.Cut(text, ": ")
		if !found {
			continue
		}
		for _, verb := range []string{pathChanged, pathAdded, pathDeleted} {
			if rel, cut := strings.CutSuffix(rest, " was "+verb); cut {
				paths[label+":"+rel] = true
				break
			}
		}
	}
	return paths
}

// parseAcceptSpec splits a spec of `lym drift amend --accept` into the label of its part of the snapshot and its path.
// The spec names its path as the guard's halt does, a space after the colon allowed.
func parseAcceptSpec(spec string) (label, rel string) {
	label, rel, _ = strings.Cut(spec, ":")
	return label, strings.TrimSpace(rel)
}

// acceptedJudgeSnapshot returns the judge snapshot with the current state of each path specs names as its recorded state,
// so the judge guard no longer names a change of it.
// It writes nothing.
// A spec names its path as the guard's halt does, a space after the colon allowed:
// `code:<path>` or `records:<path>`, relative to that checkout's root, or `scratch:<path>` under the scratch directory.
// Each spec must name a path the last guard halt on mark named, so a moved HEAD cannot be accepted.
// mark must be open, and the judge snapshot must exist.
func acceptedJudgeSnapshot(d Deps, mark SessionMark, specs []string) (JudgeSnapshot, error) {
	if !mark.Open {
		return JudgeSnapshot{}, errors.New("drift amend refused: --accept takes a path into the judge's snapshot, and no judge session is open; way forward: lym loom status shows the halt's own ways forward")
	}
	snapshot, found, err := ReadJudgeSnapshot(d)
	if err != nil {
		return JudgeSnapshot{}, err
	}
	if !found {
		return JudgeSnapshot{}, fmt.Errorf("drift amend refused: --accept found no judge snapshot in %s; way forward: lym loom resume, which takes a new snapshot of a session whose snapshot is gone", d.JudgeSnapshotDir)
	}
	halted := haltedPaths(mark.GuardHalt)
	for _, spec := range specs {
		label, rel := parseAcceptSpec(spec)
		target, named := snapshot.fileOf(label, rel)
		if !named {
			return JudgeSnapshot{}, fmt.Errorf("drift amend refused: --accept %q names no path the judge guard checks; way forward: name it as the guard's halt does, code:<path>, records:<path> or scratch:<path>", spec)
		}
		if !halted[label+":"+rel] {
			return JudgeSnapshot{}, fmt.Errorf("drift amend refused: --accept %q names no change the judge guard's last halt named; way forward: name a path as the guard's halt names it, such as records:_lym/config/beam.yaml, and leave out the words after the path", spec)
		}
		hash, err := contentHash(target)
		if err != nil {
			return JudgeSnapshot{}, err
		}
		snapshot.record(label, rel, hash)
	}
	return snapshot, nil
}

// writeAcceptedJudgeSnapshot writes snapshot as the judge snapshot record.
// snapshot must hold the accepted state of each path specs names.
// It also refreshes the snapshot's copy of each accepted untracked checkout path from the path's current file.
// It removes the copy instead when the path is gone, so a restore from the copy writes back the accepted state.
func writeAcceptedJudgeSnapshot(d Deps, snapshot JudgeSnapshot, specs []string) error {
	for _, spec := range specs {
		label, rel := parseAcceptSpec(spec)
		checkout := snapshot.checkoutOf(label)
		if checkout == nil {
			continue
		}
		hash, untracked := checkout.Untracked[rel]
		if !untracked {
			continue
		}
		copied := filepath.Join(d.JudgeSnapshotDir, judgeSnapshotUntrackedDir, label, filepath.FromSlash(rel))
		if hash == absentHash {
			if err := os.Remove(copied); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("drift: remove the judge snapshot's copy %s: %w", copied, err)
			}
			continue
		}
		source, _ := snapshot.fileOf(label, rel)
		if err := copyFile(source, copied); err != nil {
			return err
		}
	}
	if err := state.WriteJSON(filepath.Join(d.JudgeSnapshotDir, judgeSnapshotFileName), judgeSnapshotLock(d), snapshot); err != nil {
		return fmt.Errorf("drift: write the judge snapshot: %w", err)
	}
	return nil
}

// fileOf returns the file that label and rel name, as a judge guard's halt names a path, and false when they name none.
func (s JudgeSnapshot) fileOf(label, rel string) (string, bool) {
	switch {
	case rel == "":
		return "", false
	case label == "code":
		return filepath.Join(s.Code.Root, filepath.FromSlash(rel)), true
	case label == "records":
		return filepath.Join(s.Records.Root, filepath.FromSlash(rel)), true
	case label == "scratch" && s.ScratchDir != "":
		return filepath.Join(s.ScratchDir, filepath.FromSlash(rel)), true
	}
	return "", false
}

// record sets hash as the recorded state of rel in the part of the snapshot label names.
// A checkout path keeps the list it was recorded in, and one recorded in neither joins the changed paths.
// A scratch file that is gone leaves the scratch record.
func (s *JudgeSnapshot) record(label, rel, hash string) {
	if label == "scratch" {
		if hash == absentHash {
			delete(s.Scratch, rel)
			return
		}
		if s.Scratch == nil {
			s.Scratch = map[string]string{}
		}
		s.Scratch[rel] = hash
		return
	}
	checkout := s.checkoutOf(label)
	if _, untracked := checkout.Untracked[rel]; untracked {
		checkout.Untracked[rel] = hash
		return
	}
	if checkout.Changed == nil {
		checkout.Changed = map[string]string{}
	}
	checkout.Changed[rel] = hash
}

// checkoutOf returns the part of the snapshot that records the checkout label names, and nil for the scratch directory.
func (s *JudgeSnapshot) checkoutOf(label string) *CheckoutSnapshot {
	switch label {
	case "code":
		return &s.Code
	case "records":
		return &s.Records
	}
	return nil
}

// Changes names each change the judge session made.
// It compares both checkouts and the scratch directory with the snapshot, and it sorts the names within each part.
// It names a moved code HEAD and each changed, added or deleted path of either checkout that is not exempt.
// Both tracked and untracked paths count.
// It also names each changed, added or deleted scratch file, and a scratch directory that is gone is left out.
// The exempt paths are the judgement file, which the judge writes, and its timestamped siblings.
// The siblings keep an earlier judge's file when the next judge starts.
// On the records checkout, the exempt paths are what lym writes itself around a session:
// every path under a loom records directory or starting with one of its prefixes, and the drift logs.
// The scope.json and judged.json records are exempt only while both match their newest Drift-Records commit,
// so a hand edit of either is still a change.
// The decision record is exempt when the records checkout holds it committed.
// It must also differ only by entries added after the Discussion.
// The base is its copy in the snapshot,
// or the record as the newest `lym loom decision replace` commit made since the snapshot's records head wrote it.
// Every entry and carry-over block that base held must be kept unchanged.
// The copies lym keeps of the parent-review asks are exempt while every ask they add or change is the spawn's own.
// The spawn is the one the open session mark names.
// The exempt copies are the ask record's copy and the report copy of each of that spawn's asks it holds.
// The record must keep, in its place, every ask that its copy in the snapshot held.
// A records path that only commits of lym's own changed since the snapshot's head is exempt too.
// Those are the config reconcile's and the settle's, which are made whatever session is open.
// Such a path counts again once it holds an uncommitted change.
// An agent's file that a settle committed is not exempt, and is judged by content.
// A file moved with its content unchanged from the place an earlier build kept it in is no change.
// The comparison holds the run's decision lock, so a decision verb's write is read only once committed.
// A path is judged by content.
// A path the snapshot recorded is a change only when its content now differs from the recorded content,
// so a later commit of content that was already there is no change.
// A deletion already uncommitted at the snapshot and still absent is no change either.
// A records path the snapshot did not record is judged against its content at the snapshot's records head,
// so a committed change whose content was restored is no change.
// A moved records HEAD counts only through the records paths that changed since the snapshot's head.
// Of those, only the paths that are not exempt and not unchanged count.
func (s JudgeSnapshot) Changes(d Deps) ([]GuardChange, error) {
	err := requireSeams("the judge snapshot",
		seam{"Checkouts", d.Checkouts != nil},
		seam{"RecordsChangedSince", d.RecordsChangedSince != nil},
		seam{"RecordsCommitsSince", d.RecordsCommitsSince != nil},
		seam{"RecordsFileAt", d.RecordsFileAt != nil},
		seam{"TrailerCommit", d.TrailerCommit != nil},
		seam{"FileAt", d.FileAt != nil},
	)
	if err != nil {
		return nil, err
	}
	release, err := lockDecisionRecord(d)
	if err != nil {
		return nil, err
	}
	defer release()
	code, records, err := d.Checkouts()
	if err != nil {
		return nil, fmt.Errorf("drift: read both checkouts for the judge snapshot: %w", err)
	}
	judgementRel, err := worktreeRel(d, d.Paths.Judgement)
	if err != nil {
		return nil, err
	}
	lymWritten, err := lymWrittenRecords(d)
	if err != nil {
		return nil, err
	}
	appendedRecord, err := appendedDecisionRecord(d, records, s.Records.Head)
	if err != nil {
		return nil, err
	}
	keptAsks, err := keptAsksDir(d)
	if err != nil {
		return nil, err
	}

	var changes []GuardChange
	if code.Head != s.Code.Head {
		changes = append(changes, GuardChange{Text: fmt.Sprintf("code: HEAD moved from %q to %q", s.Code.Head, code.Head)})
	}
	codeChanges, err := checkoutChanges("code", s.Code, code, nil, func(rel string) bool { return isJudgementPath(judgementRel, rel) }, nil)
	if err != nil {
		return nil, err
	}
	changes = append(changes, codeChanges...)

	var committed []string
	reconciled := map[string]bool{}
	if records.Head != s.Records.Head && s.Records.Head != "" {
		if committed, err = d.RecordsChangedSince(s.Records.Head); err != nil {
			return nil, fmt.Errorf("drift: list the records paths changed since the snapshot: %w", err)
		}
		if reconciled, err = lymCommittedPaths(d, s.Records.Head); err != nil {
			return nil, err
		}
	}
	recordsExempt := func(rel string) bool {
		uncommitted := slices.Contains(records.Changed, rel) || slices.Contains(records.Untracked, rel)
		return isJudgementPath(judgementRel, rel) || isLoomRecordsPath(lymWritten, rel) || rel == appendedRecord ||
			(keptAsks != "" && strings.HasPrefix(rel, keptAsks+"/")) || (reconciled[rel] && !uncommitted) || vacated(records.Root, rel)
	}
	recordsBase := func(rel string) (string, error) {
		if s.Records.Head == "" {
			return absentHash, nil
		}
		data, found, err := d.RecordsFileAt(s.Records.Head, rel)
		if earlier, moved := agentdirs.EarlierPlace(rel); err == nil && !found && moved {
			data, found, err = d.RecordsFileAt(s.Records.Head, filepath.ToSlash(earlier))
		}
		if err != nil {
			return "", fmt.Errorf("drift: read %s at the snapshot's records head: %w", rel, err)
		}
		if !found {
			return absentHash, nil
		}
		return hashBytes(data), nil
	}
	recordsChanges, err := checkoutChanges("records", s.Records, records, committed, recordsExempt, recordsBase)
	if err != nil {
		return nil, err
	}
	changes = append(changes, recordsChanges...)

	scratchChanges, err := s.scratchChanges()
	if err != nil {
		return nil, err
	}
	return append(changes, scratchChanges...), nil
}

// vacated reports whether rel, a path in the records checkout at root, is a place an earlier build kept a file in,
// and no file is there any more.
func vacated(root, rel string) bool {
	if agentdirs.Place(rel) == rel {
		return false
	}
	_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
	return errors.Is(err, fs.ErrNotExist)
}

// lymCommittedPaths returns the records paths that only commits of lym's own changed since the records commit since.
// It leaves out the place of an agent's file, old or present.
func lymCommittedPaths(d Deps, since string) (map[string]bool, error) {
	commits, err := d.RecordsCommitsSince(since)
	if err != nil {
		return nil, fmt.Errorf("drift: list the records commits since the snapshot: %w", err)
	}
	reconciled, other := map[string]bool{}, map[string]bool{}
	for _, commit := range commits {
		for _, rel := range commit.Paths {
			_, moved := agentdirs.EarlierPlace(rel)
			switch {
			case !commit.LymsOwn:
				other[rel] = true
			case !moved && agentdirs.Place(rel) == rel:
				reconciled[rel] = true
			}
		}
	}
	for rel := range other {
		delete(reconciled, rel)
	}
	return reconciled, nil
}

// worktreeRel returns path relative to the worktree root, slash-separated, the form a checkout's listed paths take.
func worktreeRel(d Deps, path string) (string, error) {
	rel, err := filepath.Rel(d.WorktreeRoot, path)
	if err != nil {
		return "", fmt.Errorf("drift: relate %s to the worktree: %w", path, err)
	}
	return filepath.ToSlash(rel), nil
}

// recordsCheckoutPath returns the file of the records checkout rooted at recordsRoot that path names in the worktree.
func recordsCheckoutPath(d Deps, recordsRoot, path string) (string, error) {
	rel, err := worktreeRel(d, path)
	if err != nil {
		return "", err
	}
	return filepath.Join(recordsRoot, filepath.FromSlash(rel)), nil
}

// appendedDecisionRecord returns the decision record's path relative to the worktree root, or empty.
// It returns the path when the record is committed in the records checkout.
// The record must differ only by entries added after the Discussion from one of two bases.
// One base is the snapshot's copy.
// The other is the record as the newest `lym loom decision replace` commit made after snapshotHead wrote it,
// so a replace that predates the snapshot is no base.
// Every entry and carry-over block the base held must be kept unchanged.
// It returns empty when Deps.DecisionRecord is unset, neither base exists or the record is gone.
// It also returns empty when the checkout lists the record as changed or untracked, which names an uncommitted write.
// Carry-over blocks the record gained are left out of the comparison, since lym settles them.
func appendedDecisionRecord(d Deps, records fabriclayout.CheckoutState, snapshotHead string) (string, error) {
	if d.DecisionRecord == "" {
		return "", nil
	}
	rel, err := worktreeRel(d, d.DecisionRecord)
	if err != nil {
		return "", err
	}
	if slices.Contains(records.Changed, rel) || slices.Contains(records.Untracked, rel) {
		return "", nil
	}
	current := filepath.Join(records.Root, filepath.FromSlash(rel))
	now, err := os.ReadFile(current)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("drift: read the decision record %s: %w", current, err)
	}
	appendedTo := func(base []byte) bool {
		return bytes.Equal(discussionparser.IdentityText(base), discussionparser.IdentityText(now)) &&
			len(discussionparser.CheckAddedEntriesSubset(now, base)) == 0 &&
			len(discussionparser.CheckCarryOversNotLost(base, now)) == 0
	}

	before, err := os.ReadFile(filepath.Join(d.JudgeSnapshotDir, judgeSnapshotRecordCopy))
	switch {
	case err == nil && appendedTo(before):
		return rel, nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("drift: read the judge snapshot's copy of the decision record: %w", err)
	}
	if d.ReplacedDecisionRecord == nil {
		return "", nil
	}
	replaced, found, err := d.ReplacedDecisionRecord(snapshotHead)
	if err != nil {
		return "", fmt.Errorf("drift: read the decision record as its newest replace wrote it: %w", err)
	}
	if found && appendedTo(replaced) {
		return rel, nil
	}
	return "", nil
}

// keptAsksDir returns the directory of the parent-review ask copies Deps.JudgeParent keeps.
// The path is relative to the worktree root.
// Only lym's ask machinery writes there,
// so its write during a judge session is no change of the judge's, whichever session's ask it is.
// An edit there by any other process goes unseen by the guard.
// It returns empty when Deps.JudgeParent keeps no copies.
func keptAsksDir(d Deps) (string, error) {
	if d.JudgeParent == nil || d.JudgeParent.Files.Kept == "" {
		return "", nil
	}
	return worktreeRel(d, d.JudgeParent.Files.Kept)
}

// lymWrittenRecords returns the records paths lym writes itself around a judge session.
// They are the loom records entries and the drift logs.
// The scope and judged records join them while both match their newest Drift-Records commit.
// They also join them while they differ from it only by a write that stopped before its commit.
// Any other difference from that commit is no write of lym's.
func lymWrittenRecords(d Deps) ([]string, error) {
	logs, err := worktreeRel(d, d.Paths.LogsDir)
	if err != nil {
		return nil, err
	}
	written := append(slices.Clone(d.LoomRecordsDirs), logs)

	records, err := ReadRecords(d)
	if err != nil {
		return nil, err
	}
	if !records.Committed || records.Mismatch {
		return written, nil
	}
	for _, guarded := range []string{d.Paths.Scope, d.Paths.Judged} {
		rel, err := worktreeRel(d, guarded)
		if err != nil {
			return nil, err
		}
		written = append(written, rel)
	}
	return written, nil
}

// isJudgementPath reports whether rel is the judgement file or a timestamped sibling of it.
// A sibling shares the judgement file's directory and extension.
func isJudgementPath(judgementRel, rel string) bool {
	if rel == judgementRel {
		return true
	}
	extension := path.Ext(judgementRel)
	if path.Dir(rel) != path.Dir(judgementRel) || path.Ext(rel) != extension {
		return false
	}
	archivedFrom, archived := shedadapters.ArchivedRunDirSegment(strings.TrimSuffix(path.Base(rel), extension))
	return archived && archivedFrom == strings.TrimSuffix(path.Base(judgementRel), extension)
}

// isLoomRecordsPath reports whether rel lies under a loomRecordsDirs directory or starts with one of its `-` prefixes.
func isLoomRecordsPath(loomRecordsDirs []string, rel string) bool {
	for _, entry := range loomRecordsDirs {
		if strings.HasSuffix(entry, "-") {
			if strings.HasPrefix(rel, entry) {
				return true
			}
			continue
		}
		if rel == entry || strings.HasPrefix(rel, entry+"/") {
			return true
		}
	}
	return false
}

// checkoutChanges names each path of one checkout the judge changed, judged by content against the snapshot.
// committed holds paths a later commit changed, which the checkout's own lists no longer show.
// base, when set, hashes a path the snapshot did not record as the snapshot's HEAD held it, absent included;
// nil leaves such a path changed whatever it holds.
func checkoutChanges(label string, snapshot CheckoutSnapshot, now fabriclayout.CheckoutState, committed []string, exempt func(rel string) bool, base func(rel string) (string, error)) ([]GuardChange, error) {
	candidates := map[string]bool{}
	for _, group := range [][]string{now.Changed, now.Untracked, committed} {
		for _, rel := range group {
			candidates[rel] = true
		}
	}
	for _, group := range []map[string]string{snapshot.Changed, snapshot.Untracked} {
		for rel := range group {
			candidates[rel] = true
		}
	}

	var rels []string
	for rel := range candidates {
		if !exempt(rel) {
			rels = append(rels, rel)
		}
	}
	sort.Strings(rels)

	var changes []GuardChange
	for _, rel := range rels {
		path := filepath.Join(now.Root, filepath.FromSlash(rel))
		hash, err := contentHash(path)
		if err != nil {
			return nil, err
		}
		recorded, wasRecorded := snapshot.Changed[rel]
		if untracked, ok := snapshot.Untracked[rel]; ok {
			recorded, wasRecorded = untracked, true
		}
		if !wasRecorded && base != nil {
			if recorded, err = base(rel); err != nil {
				return nil, err
			}
			wasRecorded = true
		}
		switch {
		case wasRecorded && hash == recorded:
		case hash == absentHash:
			changes = append(changes, GuardChange{Text: pathChangeText(label, rel, pathDeleted)})
		case (!wasRecorded || recorded == absentHash) && slices.Contains(now.Untracked, rel):
			changes = append(changes, GuardChange{Text: pathChangeText(label, rel, pathAdded), Path: path})
		default:
			changes = append(changes, GuardChange{Text: pathChangeText(label, rel, pathChanged), Path: path})
		}
	}
	return changes, nil
}

// scratchChanges names each file of the scratch directory that was changed, added or deleted since the snapshot.
// It names none when the directory is gone.
func (s JudgeSnapshot) scratchChanges() ([]GuardChange, error) {
	if s.ScratchDir == "" {
		return nil, nil
	}
	if _, err := os.Stat(s.ScratchDir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	now, err := hashDirectory(s.ScratchDir)
	if err != nil {
		return nil, err
	}
	var changes []GuardChange
	for rel, hash := range now {
		path := filepath.Join(s.ScratchDir, filepath.FromSlash(rel))
		recorded, ok := s.Scratch[rel]
		switch {
		case !ok:
			changes = append(changes, GuardChange{Text: pathChangeText("scratch", rel, pathAdded), Path: path})
		case recorded != hash:
			changes = append(changes, GuardChange{Text: pathChangeText("scratch", rel, pathChanged), Path: path})
		}
	}
	for rel := range s.Scratch {
		if _, ok := now[rel]; !ok {
			changes = append(changes, GuardChange{Text: pathChangeText("scratch", rel, pathDeleted)})
		}
	}
	slices.SortFunc(changes, func(a, b GuardChange) int { return strings.Compare(a.Text, b.Text) })
	return changes, nil
}
