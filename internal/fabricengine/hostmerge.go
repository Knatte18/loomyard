// hostmerge.go runs the merge steps on a pair's own branch for a confined session:
// a merge-in of the task's parent branch, a stage of resolved paths, a continue and an abort.
// It holds what the merge flow reads and does differently there.

package fabricengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/state"
)

// The files of a worktree's git dir that describe a merge in progress.
const (
	mergeHeadFileName = "MERGE_HEAD"
	mergeMsgFileName  = "MERGE_MSG"
	mergeModeFileName = "MERGE_MODE"
	mergeRRFileName   = "MERGE_RR"
	autoMergeFileName = "AUTO_MERGE"
	squashMsgFileName = "SQUASH_MSG"
)

// mergeStateFiles are the files of a worktree's git dir that git reset removes to end a merge or a pick in progress.
var mergeStateFiles = []string{
	mergeHeadFileName, mergeMsgFileName, mergeModeFileName, mergeRRFileName, autoMergeFileName, squashMsgFileName,
	"CHERRY_PICK_HEAD", "REVERT_HEAD",
}

// hostMergeState is what a host merge step has checked, which its later actions act on.
// The files it comes from can change while the step runs, so no action reads them again.
type hostMergeState struct {
	// parent is the branch merged in, empty for a step that needs none.
	parent string
}

// HostMergeIn merges the parent branch of the task at l into the pair's own branch for a confined session.
// The parent branch is the one the origin records name, fetched from origin first.
// Conflicts are a result state, not an error, and leave the pair mid-merge.
// It refuses a worktree whose HEAD does not resolve to the own branch's tip.
func HostMergeIn(l *lymcwd.Location) (res fabriclayout.MergeResult, err error) {
	res.Conflicts = mergeNoConflicts
	err = onHostFabric(l, func(f *Fabric) error {
		parent, err := hostMergeParent(l)
		if err != nil {
			return err
		}
		f.hostMerge.parent = parent
		if err := f.fetchHostParent(); err != nil {
			return err
		}
		res, err = f.MergeIn(parent)
		return err
	})
	return res, err
}

// HostMergeStage stages the resolved conflict paths of the merge in progress on the pair at l for a confined session.
// A path that is not conflicted is refused.
func HostMergeStage(l *lymcwd.Location, paths []string) (res fabriclayout.StageResult, err error) {
	err = onHostFabric(l, func(f *Fabric) error {
		res, err = f.MergeStageResolved(paths)
		return err
	})
	return res, err
}

// HostMergeContinue concludes the merge in progress on the pair's own branch for a confined session.
// It refuses a merge record whose source is not on the parent branch, and a merge that is no longer in progress.
func HostMergeContinue(l *lymcwd.Location) (res fabriclayout.MergeResult, err error) {
	res.Conflicts = mergeNoConflicts
	err = onHostFabric(l, func(f *Fabric) error {
		parent, err := hostMergeParent(l)
		if err != nil {
			return err
		}
		f.hostMerge.parent = parent
		res, err = f.MergeContinue("")
		return err
	})
	return res, err
}

// HostMergeAbort discards the merge in progress on the pair at l for a confined session, and moves no branch.
// It refuses a merge record whose start is not the own branch's tip.
func HostMergeAbort(l *lymcwd.Location) (res fabriclayout.MergeResult, err error) {
	res.Conflicts = mergeNoConflicts
	err = onHostFabric(l, func(f *Fabric) error {
		res, err = f.MergeAbort()
		return err
	})
	return res, err
}

// onHostFabric runs step on the pair at l, opened for a run on the host.
func onHostFabric(l *lymcwd.Location, step func(f *Fabric) error) (err error) {
	f, err := Open(l)
	if err != nil {
		return err
	}
	cfg, err := LoadConfig(ConfigDirs(l))
	if err != nil {
		return err
	}
	own, err := NewTopology(cfg).PairOwnBranch(l, l.WorktreeName)
	if err != nil {
		return err
	}
	host, err := OpenHostGit(l)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, host.Close()) }()
	if err := f.UseHostRecords(host, own); err != nil {
		return err
	}
	return step(f)
}

// UseHostRecords makes f act for a confined session on its own branch.
// Every read and write of the code checkout and its index then runs through host's confinement,
// and no records-side file is opened through a link.
// It refuses, with f unchanged, while a link stands among the records git files a run writes.
// host must stay open while f is used.
func (f *Fabric) UseHostRecords(host *HostGit, own OwnBranch) error {
	if err := refuseLinkedRecordsGitFiles(f.weftPath); err != nil {
		return err
	}
	f.host, f.own, f.hostRecords = host, &own, true
	f.code = host.confined
	return nil
}

// hostMergeParent returns the branch a merge-in of the task at l merges.
// The task's origin record names the beam it was forked from, and that beam's record names its parent branch.
func hostMergeParent(l *lymcwd.Location) (string, error) {
	task, err := readTentOrigin(l, l.WorktreeName)
	if err != nil {
		return "", err
	}
	// The record can be written by the confined session, and a separator in the name would leave the hub.
	beam := task.ParentWorktree
	if beam != filepath.Base(beam) {
		beam = ""
	}
	var parent fabriclayout.Origin
	if beam != "" {
		if parent, err = readTentOrigin(l, beam); err != nil {
			return "", err
		}
	}
	if refusal := fabriccore.HostParentRefusal(beam, parent.ParentBranch); refusal != "" {
		return "", errors.New(refusal)
	}
	return parent.ParentBranch, nil
}

// readTentOrigin reads the origin record of slug's pair without following a link, zero when there is none.
func readTentOrigin(l *lymcwd.Location, slug string) (fabriclayout.Origin, error) {
	dir := RecordsWorktreePath(l, slug)
	name, err := filepath.Rel(dir, OriginRecordPathFor(l, slug))
	if err != nil {
		return fabriclayout.Origin{}, err
	}
	origin, _, err := readTentJSON[fabriclayout.Origin](dir, name)
	return origin, err
}

// readTentJSON decodes the JSON file name below dir without following a link, and reports whether it exists.
// It takes no lock, since every writer of the file replaces it by a rename.
func readTentJSON[T any](dir, name string) (value T, found bool, err error) {
	data, err := ReadTentFile(dir, name)
	if errors.Is(err, fs.ErrNotExist) {
		return value, false, nil
	}
	if err != nil {
		return value, false, err
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return value, false, fmt.Errorf("fabricengine: decode %s: %w", filepath.Join(dir, name), err)
	}
	return value, true, nil
}

// writeTentJSON replaces the file name below dir with value as JSON, following no link.
// It keeps the keys of the file it replaces that T does not declare.
func writeTentJSON[T any](dir, name string, value T) error {
	replaced, err := ReadTentFile(dir, name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	data, err := state.EncodeOver(replaced, value)
	if err != nil {
		return fmt.Errorf("fabricengine: encode %s: %w", filepath.Join(dir, name), err)
	}
	return WriteTentFile(dir, name, data)
}

// recordHostCorrespondence upserts entry into the correspondence index at path without following a link.
func (f *Fabric) recordHostCorrespondence(path string, entry corrEntry) (err error) {
	dir, name := filepath.Dir(path), filepath.Base(path)
	held, err := f.lockHostFile(dir, name+".lock")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, held.Release()) }()
	entries, _, err := readTentJSON[[]corrEntry](dir, name)
	if err != nil {
		return err
	}
	entries = append(slices.DeleteFunc(entries, func(e corrEntry) bool { return e.WarpSHA == entry.WarpSHA }), entry)
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].WarpSeq < entries[j].WarpSeq })
	return writeTentJSON(dir, name, entries)
}

// refuseLinkedRecordsGitFiles returns a refusal when a link stands among the files a records commit writes.
// The objects directories are not looked at.
// It looks in the records worktree at recordsPath, its git dir and its common git dir.
// A link planted after the check is not seen.
func refuseLinkedRecordsGitFiles(recordsPath string) error {
	geometry, err := dotgit.Read(recordsPath)
	if err != nil {
		return fmt.Errorf("fabricengine: find the git data of %s: %w", recordsPath, err)
	}
	// The whole logs trees are walked, since the confined session chooses the branch the records HEAD names.
	err = refuseLinkedGitFiles(geometry.GitDir, indexFileName, "logs", "COMMIT_EDITMSG", "ORIG_HEAD",
		mergeHeadFileName, mergeMsgFileName, mergeModeFileName, mergeRRFileName, autoMergeFileName, squashMsgFileName)
	if err != nil {
		return err
	}
	common := append([]string{"config", "packed-refs", "refs", "logs", "info/exclude"}, gitrepo.CommonDirLockFiles()...)
	if err := refuseLinkedGitFiles(geometry.CommonDir, common...); err != nil {
		return err
	}
	return refuseLinkedGitFiles(recordsPath, fabriclayout.RecordsLockDirName)
}

// lockHostRecords takes the records write lock without following a link.
// It seeds no git exclude, since that write would follow one.
func (f *Fabric) lockHostRecords() (*lock.FileLock, error) {
	if err := refuseLinkedRecordsGitFiles(f.weftPath); err != nil {
		return nil, err
	}
	rel := filepath.Join(fabriclayout.RecordsLockDirName, weftWriteLockFile)
	signalLockWait(filepath.Join(f.weftPath, rel))
	held, err := f.lockHostFile(f.weftPath, rel)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: acquire weft write lock: %w", err)
	}
	return held, nil
}

// lockHostFile takes the exclusive lock on the file rel below dir without following a link.
// Before it waits for a holder, it ends the start of the host git, which may hold that holder frozen.
func (f *Fabric) lockHostFile(dir, rel string) (*lock.FileLock, error) {
	held, acquired, err := lock.TryAcquireWriteLockNoFollow(dir, rel)
	if err != nil || acquired {
		return held, err
	}
	if err := f.host.runner.Suspend(); err != nil {
		return nil, err
	}
	return lock.AcquireWriteLockNoFollow(dir, rel)
}

// fetchHostParent fetches origin into the code repository, on its common git dir.
// A failed fetch is logged and never fatal, while a linked git file the fetch would write refuses.
func (f *Fabric) fetchHostParent() error {
	written := append([]string{"refs/remotes/" + originRemoteName, "logs/refs/remotes/" + originRemoteName},
		gitrepo.CommonDirLockFiles()...)
	if err := refuseLinkedGitFiles(f.host.commonDir, written...); err != nil {
		return err
	}
	// FETCH_HEAD is left unwritten: a confined session could have planted a link there.
	if _, err := f.host.store.FetchWithArgs("--no-tags", "--no-write-fetch-head", originRemoteName); err != nil {
		logger.Warn("fabricengine: best-effort fetch before a host merge-in failed", "error", err)
	}
	return nil
}

// hostParentTips returns the tips of the parent branch, local and origin's, each empty when its ref is absent.
func (f *Fabric) hostParentTips() (local, remote string, err error) {
	read := func(ref string) (string, error) {
		tip, err := f.host.store.RefSHA(ref)
		if errors.Is(err, gitrepo.ErrRefNotFound) {
			return "", nil
		}
		return tip, err
	}
	if local, err = read("refs/heads/" + f.hostMerge.parent); err != nil {
		return "", "", err
	}
	remote, err = read("refs/remotes/" + originRemoteName + "/" + f.hostMerge.parent)
	return local, remote, err
}

// hostParentHolds reports whether sha is a tip of the parent branch, local or origin's, or an ancestor of one.
func (f *Fabric) hostParentHolds(sha string) (bool, error) {
	local, remote, err := f.hostParentTips()
	if err != nil {
		return false, err
	}
	for _, tip := range []string{local, remote} {
		if tip == "" {
			continue
		}
		holds, err := f.host.store.IsAncestor(sha, tip)
		if err != nil || holds {
			return holds, err
		}
	}
	return false, nil
}

// hostOwnHead returns the commit the own branch holds now, read by the branch's name.
func (f *Fabric) hostOwnHead() (string, error) {
	return f.host.store.RefSHA(f.own.Ref)
}

// hostMergeHeads returns the commits the code checkout's MERGE_HEAD names, none without the file.
func (f *Fabric) hostMergeHeads() ([]string, error) {
	data, err := ReadTentFile(f.host.gitDir, mergeHeadFileName)
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	return dotgit.ParseMergeHead(data), nil
}

// checkHostRecord refuses a merge record that a host continue or abort may not act on.
// A record it passes is what the later actions of the step act on.
func (m *mergeRun) checkHostRecord(record *fabriccore.MergeRecord) error {
	f, verb := m.f, m.facts.Verb
	if f.host == nil || record == nil || (verb != fabriccore.MergeVerbContinue && verb != fabriccore.MergeVerbAbort) {
		return nil
	}
	facts := fabriccore.HostMergeFacts{OwnTip: f.own.Tip}
	if verb == fabriccore.MergeVerbContinue {
		onParent, err := f.hostParentHolds(record.WarpSource)
		if err != nil {
			return err
		}
		facts.SourceOnParent = onParent
	}
	if refusal := fabriccore.HostMergeRecordRefusal(verb, *record, facts); refusal != "" {
		return newMergeGuardError([]string{refusal})
	}
	return nil
}

// hostConcludeAnswer reads into facts the one answer a check of the code side asked for.
// It reads no state of a merge or a HEAD through git.
func (m *mergeRun) hostConcludeAnswer(ask fabriccore.MergeAsk, facts *fabriccore.ConcludeSideFacts) error {
	f := m.f
	var err error
	switch ask {
	case fabriccore.MergeAskHead:
		facts.Head, err = f.hostOwnHead()
	case fabriccore.MergeAskMergeHeads:
		facts.MergeHeads, err = f.hostMergeHeads()
		facts.MergeHeadsRead = err == nil
	case fabriccore.MergeAskMergeHeadExists:
		var heads []string
		heads, err = f.hostMergeHeads()
		present := len(heads) > 0
		facts.MergeHeadPresent = &present
	case fabriccore.MergeAskHeadParents:
		facts.HeadParents, err = f.host.store.CommitParents(facts.Head)
		facts.HeadParentsRead = err == nil
	case fabriccore.MergeAskSourceInHead:
		var landed bool
		landed, err = f.host.store.IsAncestor(facts.Source, facts.Head)
		facts.SourceInHead = &landed
	case fabriccore.MergeAskTrackedDirty:
		var entries []gitrepo.StatusEntry
		entries, err = f.code.Status(gitrepo.StatusQuery{Untracked: gitrepo.UntrackedNone})
		dirty := len(entries) > 0
		facts.TrackedDirty = &dirty
	default:
		return fmt.Errorf("fabricengine: classify host merge state: unknown read %q", ask)
	}
	if err != nil {
		return fmt.Errorf("fabricengine: read %q of the own branch: %w", ask, err)
	}
	return nil
}

// runHostMergeStart starts the merge of the Record's source into the own branch.
// A fast-forward moves the index, the worktree and then the branch.
// Any other merge writes its result and its conflict stages into the checkout and moves no ref.
func runHostMergeStart(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	own, source := *f.own, action.Record.WarpSource
	descends, err := f.host.store.IsAncestor(own.Tip, source)
	if err != nil {
		return fabriccore.Produced{}, err
	}

	if fabriccore.HostMergeFastForwards(action.NoFastForward, descends) {
		if err := f.code.ReadTreeMove(own.Tip, source); err != nil {
			return fabriccore.Produced{}, f.host.asRefusal(err)
		}
		if err := moveOwnRef(env.rec, f.host.store, own, source, hostRunReason+"merge-in"); err != nil {
			return fabriccore.Produced{}, errors.Join(err, f.code.ReadTreeMove(source, own.Tip))
		}
		env.rec.Append(fabriclayout.KindMergeStaged, f.warpPath, source)
		return fabriccore.Produced{Attempt: fabriccore.MergeOutcomeFastForwarded}, nil
	}

	outcome, err := f.writeHostMerge(own, source)
	if err != nil {
		return fabriccore.Produced{}, f.host.asRefusal(err)
	}
	env.rec.Append(fabriclayout.KindMergeStaged, f.warpPath, source)
	return fabriccore.Produced{Attempt: outcome}, nil
}

// writeHostMerge writes the merge of source into own's tip to the index, the worktree and the git dir.
// It returns the MergeOutcome string the merge ended in.
func (f *Fabric) writeHostMerge(own OwnBranch, source string) (string, error) {
	merged, err := f.code.MergeTreeStages(own.Tip, source)
	if err != nil {
		return "", err
	}
	if err := f.code.ReadTreeMove(own.Tip, merged.Tree); err != nil {
		return "", err
	}
	outcome := fabriccore.MergeOutcomeStaged
	if !merged.Clean {
		outcome = fabriccore.MergeOutcomeConflicted
		if err := f.code.UpdateIndexInfo(merged.Stages); err != nil {
			return "", err
		}
	}
	message := fabriccore.HostMergeMessage("", "", "", f.hostMerge.parent, own.Name)
	for _, file := range []struct{ name, content string }{
		{mergeHeadFileName, source + "\n"},
		{mergeMsgFileName, message + "\n"},
		{mergeModeFileName, ""},
	} {
		if err := WriteTentFile(f.host.gitDir, file.name, []byte(file.content)); err != nil {
			return "", err
		}
	}
	return outcome, nil
}

// runHostMergeConclude commits the index on the own branch with the checked source as second parent.
// It then removes the merge state and produces the commit.
// It makes no commit once the checked record's merge is no longer in progress.
func runHostMergeConclude(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	own, record := *f.own, *action.Record
	heads, err := f.hostMergeHeads()
	if err != nil {
		return fabriccore.Produced{}, err
	}
	// A commit made by plumbing succeeds with no merge in progress, so this check is what stops it.
	if refusal := fabriccore.HostConcludeRefusal(record, heads, own.Tip); refusal != "" {
		return fabriccore.Produced{}, errors.New(refusal)
	}
	prepared, err := ReadTentFile(f.host.gitDir, mergeMsgFileName)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fabriccore.Produced{}, err
	}
	message := fabriccore.HostMergeMessage(action.Message, record.Message, string(prepared), record.Source, own.Name)
	sha, err := f.host.Commit(env.rec, own, []string{record.WarpSource}, message)
	if err != nil {
		// The record stays for a continue, as after any failed conclude.
		return fabriccore.Produced{}, fmt.Errorf("%w: %w", &ErrMergeIncomplete{}, err)
	}
	if err := removeMergeState(env.rec, f.host.gitDir); err != nil {
		return fabriccore.Produced{}, err
	}
	return fabriccore.Produced{Commit: sha}, nil
}

// stageHostResolved stages each of paths in the code checkout, matched literally.
func stageHostResolved(env *runEnv, paths []string) (fabriccore.Produced, error) {
	f := env.fabric
	pathspecs := make([]string, len(paths))
	for i, path := range paths {
		pathspecs[i] = ":(literal)" + path
	}
	if err := f.host.Stage(env.rec, pathspecs); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("fabricengine: stage resolved paths: %w", err)
	}
	env.rec.Append(fabriclayout.KindMergeResolvedStaged, f.warpPath, "")
	return fabriccore.Produced{}, nil
}

// runMergeResetFor resets the code checkout of the run's pair to the action's SHA.
// On the host it resets the index and the worktree, removes the merge state and moves no ref.
func runMergeResetFor(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	host := env.fabric.host
	if host == nil {
		return runMergeReset(env, action)
	}
	return fabriccore.Produced{}, host.ResetInPlace(env.rec, action.SHA, ResetModeHard)
}
