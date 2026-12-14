// snapshotorigin.go holds the snapshot reader's reads of a run's state from origin's branches as last fetched.
// The reads make no network call.

package fabricengine

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// OriginParentHoldsTaskWork reports whether origin's parent branch holds the pair's task work.
// It reads the branch as this machine last fetched it; a parent branch with no remote-tracking ref reads false.
// It returns an error when the pair has no origin record naming its parent branch or a ref cannot be read.
// It opens its repositories through handles.
func OriginParentHoldsTaskWork(handles *RepoHandles, l, pairLocation *lymcwd.Location, slug string) (bool, error) {
	return parentHoldsTaskWorkAt(sharedSnapshotReader(l.HubPath, handles), l, pairLocation, slug, originRefPrefix)
}

// OriginRunStatus reads the child run record of slug from the tree of its records branch's remote-tracking ref.
// It serves a machine that holds no pair for the run.
// status is the record's bytes; found is false when the ref or the record is absent.
// It refuses a process with no run-records paths installed.
// It opens its repositories through handles.
func OriginRunStatus(handles *RepoHandles, prime *lymcwd.Location, slug string) (status []byte, found bool, err error) {
	if err := refuseUnsuppliedSeams(fabriccore.SeamRunRecordPaths); err != nil {
		return nil, false, err
	}
	reader := sharedSnapshotReader(prime.HubPath, handles)
	recordsRoot, _, tip, held, err := reader.originRecordsTip(prime, slug)
	if err != nil || !held {
		return nil, false, err
	}
	status, _, found, err = originStatusBytesAtTip(reader.repo(recordsRoot), prime, recordsRoot, tip, slug)
	return status, found, err
}

// OriginRecordsPushedAt returns the committer time of the tip of slug's records branch's remote-tracking ref.
// It serves a machine that holds no pair for the run, as the start of the age of the owner's last push.
// found is false when no such ref has been fetched; it fetches nothing.
// It opens its repositories through handles.
func OriginRecordsPushedAt(handles *RepoHandles, prime *lymcwd.Location, slug string) (pushedAt time.Time, found bool, err error) {
	reader := sharedSnapshotReader(prime.HubPath, handles)
	recordsRoot, _, tip, held, err := reader.originRecordsTip(prime, slug)
	if err != nil || !held {
		return time.Time{}, false, err
	}
	commits, err := reader.repo(recordsRoot).Log(tip, gitrepo.LogQuery{FirstParent: true, Limit: 1})
	if err != nil {
		return time.Time{}, false, fmt.Errorf("read the commit %s in %s: %w", tip, recordsRoot, err)
	}
	return commits[0].Committed, true, nil
}

// originRecordsTip finds the first of slug's pair branch names whose records branch origin holds, as last fetched.
// It returns the records repository's root, that branch name and the tip of its remote-tracking ref.
func (r *snapshotReader) originRecordsTip(prime *lymcwd.Location, slug string) (recordsRoot, branch, tip string, found bool, err error) {
	cfg, err := LoadConfig(ConfigDirs(prime))
	if err != nil {
		return "", "", "", false, err
	}
	recordsRoot, err = RecordsRepoRoot(prime)
	if err != nil {
		return "", "", "", false, fmt.Errorf("resolve the records repository: %w", err)
	}
	for _, name := range pairBranchNames(cfg, slug) {
		tip, err := r.refTip(recordsRoot, originRefPrefix+fabriclayout.RecordsBranchName(name))
		if err != nil {
			return "", "", "", false, err
		}
		if tip == "" {
			continue
		}
		return recordsRoot, name, tip, true, nil
	}
	return "", "", "", false, nil
}

// OriginRunRecordsFile reads the anchor-relative file rel from the tree of slug's records branch's remote-tracking ref.
// It serves a machine that holds no pair for the run.
// found is false when the ref or the file is absent.
// It opens its repositories through handles.
func OriginRunRecordsFile(handles *RepoHandles, prime *lymcwd.Location, slug, rel string) (data []byte, found bool, err error) {
	reader := sharedSnapshotReader(prime.HubPath, handles)
	recordsRoot, _, tip, held, err := reader.originRecordsTip(prime, slug)
	if err != nil || !held {
		return nil, false, err
	}
	names, err := RepoWiredNames(prime)
	if err != nil {
		return nil, false, fmt.Errorf("load the fabric config: %w", err)
	}
	anchor, err := treeAnchor(reader.repo(recordsRoot), recordsRoot, tip, names, prime.AnchorRel)
	if err != nil {
		return nil, false, err
	}
	filePath := path.Join(filepath.ToSlash(anchor), filepath.ToSlash(rel))
	data, err = showFile(reader.repo(recordsRoot), tip, filePath)
	if err != nil {
		return nil, false, fmt.Errorf("read %s at %s in %s: %w", filePath, tip, recordsRoot, err)
	}
	return data, data != nil, nil
}

// originStatusBytesAtTip reads slug's child run record from the tree of the commit tip, with its path in that tree.
// found is false when the tip holds no record.
// It refuses a process with no run-records paths installed.
func originStatusBytesAtTip(records *gitrepo.Repo, prime *lymcwd.Location, recordsRoot, tip, slug string) (data []byte, statusPath string, found bool, err error) {
	if err := refuseUnsuppliedSeams(fabriccore.SeamRunRecordPaths); err != nil {
		return nil, "", false, err
	}
	names, err := RepoWiredNames(prime)
	if err != nil {
		return nil, "", false, fmt.Errorf("load the fabric config: %w", err)
	}
	anchor, err := treeAnchor(records, recordsRoot, tip, names, prime.AnchorRel)
	if err != nil {
		return nil, "", false, err
	}
	statusRel, err := installedRunRecordPaths.Load().TreeStatusRel(slug)
	if err != nil {
		return nil, "", false, err
	}
	statusPath = path.Join(filepath.ToSlash(anchor), statusRel)
	data, err = showFile(records, tip, statusPath)
	if err != nil {
		return nil, "", false, fmt.Errorf("read %s at %s in %s: %w", statusPath, tip, recordsRoot, err)
	}
	if data == nil {
		return nil, statusPath, false, nil
	}
	return data, statusPath, true, nil
}

// OriginCodeTip reads the code tip the last transition of slug on origin names, with no network call.
// The transition comes from origin's fetched records branch.
// Whether the code branch holds the tip comes from its fetched code branch.
// A tip this repository lacks counts as missing from origin, and so does an absent code branch.
// A slug with no records branch on origin reads the zero CodeTipReading, not missing.
// The newest reading per slug is kept for the process and given again while both origin tips stay put.
// It refuses a process with no run-records paths or no status codec installed.
// It opens its repositories through handles.
func OriginCodeTip(handles *RepoHandles, prime *lymcwd.Location, slug string) (fabriclayout.CodeTipReading, error) {
	if err := refuseUnsuppliedSeams(fabriccore.SeamRunRecordPaths, fabriccore.SeamStatusCodec); err != nil {
		return fabriclayout.CodeTipReading{}, err
	}
	reader := sharedSnapshotReader(prime.HubPath, handles)
	recordsRoot, branch, recordsTip, held, err := reader.originRecordsTip(prime, slug)
	if err != nil || !held {
		return fabriclayout.CodeTipReading{}, err
	}
	return reader.codeTipAt(prime, recordsRoot, recordsTip, branch, slug)
}

type codeTipKey struct {
	recordsRoot string
	codeDir     string
	slug        string
}

type keptCodeTip struct {
	recordsTip string
	// originTip is origin's fetched code branch tip, empty when the branch has no remote-tracking ref.
	originTip string
	reading   fabriclayout.CodeTipReading
}

// keptCodeTips holds the newest code-tip reading per key for the life of the process.
// A reading is a function of the commits its two tips name, so it stays true while neither ref moves.
// Its machine comes from a status record located by the config's wired names and the prime's anchor.
// The key leaves both out, so a change to either shows only once a ref moves.
var keptCodeTips = struct {
	sync.Mutex
	readings map[codeTipKey]keptCodeTip
}{readings: map[codeTipKey]keptCodeTip{}}

// codeTipAt reads the code tip of slug's last transition on the records branch tip recordsTip.
// While recordsTip and the code branch's fetched origin ref are those of the previous read, it answers that read again,
// so a caller that polls an unchanged run reads two refs and no history.
func (r *snapshotReader) codeTipAt(prime *lymcwd.Location, recordsRoot, recordsTip, branch, slug string) (fabriclayout.CodeTipReading, error) {
	codeDir := prime.WorktreePath()
	originTip, err := r.refTip(codeDir, originRefPrefix+branch)
	if err != nil {
		return fabriclayout.CodeTipReading{}, err
	}

	key := codeTipKey{recordsRoot: recordsRoot, codeDir: codeDir, slug: slug}
	keptCodeTips.Lock()
	kept, found := keptCodeTips.readings[key]
	keptCodeTips.Unlock()
	if found && fabriccore.CodeTipReadKept(kept.recordsTip, kept.originTip, recordsTip, originTip) {
		return kept.reading, nil
	}

	reading, err := readCodeTipFromHistory(r, prime, recordsRoot, recordsTip, codeDir, originTip, slug)
	if err != nil {
		return fabriclayout.CodeTipReading{}, err
	}
	keptCodeTips.Lock()
	keptCodeTips.readings[key] = keptCodeTip{recordsTip: recordsTip, originTip: originTip, reading: reading}
	keptCodeTips.Unlock()
	return reading, nil
}

// readCodeTipFromHistory reads the code tip of slug's last transition from the records history at recordsTip.
// The tip is missing when originTip is empty or neither is nor descends from it.
func readCodeTipFromHistory(reader *snapshotReader, prime *lymcwd.Location, recordsRoot, recordsTip, codeDir, originTip, slug string) (fabriclayout.CodeTipReading, error) {
	records := reader.repo(recordsRoot)
	commit, found, err := lastTransitionCommitOn(records, recordsTip, slug)
	if err != nil || !found {
		return fabriclayout.CodeTipReading{}, err
	}
	tip, _ := fabriccore.TrailerValue(commit.Message, fabriclayout.WarpSHATrailerKey)
	machineOf := func() (string, error) {
		status, statusPath, statusFound, err := originStatusBytesAtTip(records, prime, recordsRoot, commit.SHA, slug)
		if err != nil || !statusFound {
			return "", err
		}
		machine, err := installedStatusCodec.Load().LastMachine(status)
		if err != nil {
			return "", fmt.Errorf("parse %s at %s in %s: %w", statusPath, commit.SHA, recordsRoot, err)
		}
		return machine, nil
	}
	code := reader.repo(codeDir)
	originHolds := func() (bool, error) { return isAncestorOrEqual(code, tip, originTip) }
	return fabriccore.CodeTipFromTransition(tip, commit.Committed, originTip, machineOf, originHolds)
}

// FetchedTaskBranchOnOrigin reports whether slug's task branch has a remote-tracking ref under origin.
// It matches the branch under the current branch prefix, or the bare slug of a pair made before the prefix was set.
// It makes no network call, so a branch deleted on origin since the last fetch still reads present.
// It opens its repositories through handles.
func FetchedTaskBranchOnOrigin(handles *RepoHandles, prime *lymcwd.Location, slug string) (bool, error) {
	cfg, err := LoadConfig(ConfigDirs(prime))
	if err != nil {
		return false, err
	}
	reader := sharedSnapshotReader(prime.HubPath, handles)
	branches, err := reader.repo(prime.WorktreePath()).BranchNames(originRemoteName)
	if err != nil {
		return false, err
	}
	names := pairBranchNames(cfg, slug)
	for _, branch := range branches {
		if slices.Contains(names, branch) {
			return true, nil
		}
	}
	return false, nil
}
