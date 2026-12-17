// hostgit.go holds the git verbs the host runs on a pair's own branch for a confined session:
// a commit, the resets and a stage.
// No verb follows the worktree's HEAD to find what it moves.

package fabricengine

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// hostRunReason opens the reflog message of every ref a host verb moves.
const hostRunReason = HostReflogMark + ": "

// The names of the index, its lock and the worktree's HEAD in a git dir.
const (
	indexFileName     = "index"
	indexLockFileName = "index.lock"
	headFileName      = "HEAD"
)

// hostStageLockSuffix follows a stage directory's name in the name of the lock held while the directory is live.
const hostStageLockSuffix = ".lock"

// OwnBranch is a pair's own code branch as read at one moment.
type OwnBranch struct {
	// Name is the branch's short name.
	Name string
	// Ref is the branch's full ref name.
	Ref string
	// Tip is the commit the branch held when read; a move of the branch is refused once it holds another.
	Tip string
}

// PairOwnBranch returns the own branch of slug's pair: the one name of the pair with a local code branch.
// It reads no worktree's HEAD.
// It refuses when the pair has no such branch, or more than one.
func (t *Topology) PairOwnBranch(l *lymcwd.Location, slug string) (OwnBranch, error) {
	snapshot, err := t.runPairBranch(l, slug, fabriccore.PairBranchOwn)
	if err != nil {
		return OwnBranch{}, err
	}
	name, refusal := fabriccore.OwnBranchVerdict(snapshot)
	if refusal != "" {
		return OwnBranch{}, errors.New(refusal)
	}
	ref := "refs/heads/" + name
	tip, err := gitrepo.New(l.WorktreePath()).RefSHA(ref)
	if err != nil {
		return OwnBranch{}, fmt.Errorf("fabricengine: read the tip of %s: %w", name, err)
	}
	return OwnBranch{Name: name, Ref: ref, Tip: tip}, nil
}

// ResetMode selects what a host reset resets beside the branch.
type ResetMode string

// The modes of a host reset, named as git reset names them.
const (
	// ResetModeSoft leaves the index and the worktree.
	ResetModeSoft ResetMode = "soft"
	// ResetModeMixed resets the index and leaves the worktree.
	ResetModeMixed ResetMode = "mixed"
	// ResetModeHard resets the index and the worktree.
	ResetModeHard ResetMode = "hard"
)

// HostGit runs git on the host for one operation on a linked worktree that a confined session writes.
// Every run that reads or writes the worktree or its index is confined under the hub's host git policy.
// Those runs go through one start of tenter, made at the first of them or when the HostGit opens.
// A stage's add is the exception: it has a start of its own, so the add has ended when that start has.
// Another start is made only after a wait on a lock another process holds ended the first.
// One is also made to put the runs under tenter's freeze verb once a start that checks git trees registers.
// Ref moves and commit objects are made outside that confinement, on the common git dir.
// It is not safe for concurrent use, and the caller must call Close.
type HostGit struct {
	worktree    string
	gitDir      string
	commonDir   string
	stageDir    string
	confinement tenting.Confinement
	runner      *gitexec.Runner
	confined    *gitrepo.Repo
	store       *gitrepo.Repo
	stageLock   *lock.FileLock
}

// OpenHostGit prepares a HostGit for the worktree of l.
// It refuses the prime worktree.
// It refuses with nothing changed while the hub's host git policy is missing or not approved.
func OpenHostGit(l *lymcwd.Location) (*HostGit, error) {
	return openHostGitAt(l.HubPath, l.WorktreePath(), true)
}

// HostGitCheck makes a check start of tenter under confinement from dir.
// A start tenter refuses is an error matching tenting.ErrRefused.
type HostGitCheck func(confinement tenting.Confinement, dir string) error

// CheckHostGit reports whether host git can run for the linked worktree at worktree of the hub at hubPath.
// It lets a caller refuse a confined session before the session does work it could never commit.
// tenterPath is the lym binary that runs tenter, and a nil check makes the start every host git operation makes.
// The error for a host git policy missing or not approved names the config directory and how to install and approve it.
// The error for an approved policy whose approval had a layer the machine lacks now names that layer and its repair.
// The prime worktree and one with no git data are errors too.
// It changes nothing in the worktree or its repository.
func CheckHostGit(tenterPath, hubPath, worktree string, check HostGitCheck) error {
	if check == nil {
		check = checkHostGitStart
	}
	host, err := openHostGitUnder(tenterPath, hubPath, worktree, check)
	if err != nil {
		return err
	}
	return host.Close()
}

// checkHostGitStart makes a check start that runs no git.
func checkHostGitStart(confinement tenting.Confinement, dir string) error {
	_, err := confinement.CheckLine(dir, "true")
	return err
}

// openHostGitAt prepares a HostGit for the worktree at worktree, which belongs to the hub at hubPath.
// With checkStart set, it makes the first tenter start of its confined git runs now,
// so a policy tenter refuses is refused here with nothing changed.
func openHostGitAt(hubPath, worktree string, checkStart bool) (*HostGit, error) {
	host, err := openHostGitUnder(tenting.Look(), hubPath, worktree, nil)
	if err != nil || !checkStart {
		return host, err
	}
	if err := host.runner.Start(); err != nil {
		refusal := host.asRefusal(err)
		// Only here is it known that a start out of time left everything unchanged.
		if errors.Is(err, tenting.ErrCheckTimedOut) {
			refusal = startTimedOutRefusal(err)
		}
		return nil, errors.Join(refusal, host.Close())
	}
	return host, nil
}

// openHostGitUnder prepares a HostGit for the worktree at worktree, which belongs to the hub at hubPath.
// Its git runs under the tenter at tenterPath.
// A non-nil check makes a start before any wrapped git, and the HostGit opens only once that start goes on;
// a nil check makes no start.
func openHostGitUnder(tenterPath, hubPath, worktree string, check HostGitCheck) (*HostGit, error) {
	geometry, err := dotgit.Read(worktree)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: find the git data of %s: %w", worktree, err)
	}
	if geometry.GitDir == geometry.CommonDir {
		return nil, fmt.Errorf("fabricengine: %s is the repository's prime worktree, where no host git runs", worktree)
	}
	configDir, err := tenting.HostGitConfigDir(hubPath)
	if err != nil {
		return nil, err
	}
	stageDir, stageLock, err := makeStageDir(hubPath)
	if err != nil {
		return nil, err
	}
	h := &HostGit{
		worktree:  worktree,
		gitDir:    geometry.GitDir,
		commonDir: geometry.CommonDir,
		stageDir:  stageDir,
		store:     gitrepo.NewAtGitDir(geometry.CommonDir),
		stageLock: stageLock,
	}
	h.confinement, err = tenting.ForHostGit(tenterPath, configDir, worktree, stageDir)
	if err != nil {
		return nil, errors.Join(err, h.Close())
	}
	if check != nil {
		if err := checkHostGitStartUnder(check, h.confinement, worktree, configDir); err != nil {
			return nil, errors.Join(err, h.Close())
		}
	}
	h.runner = h.newRunner()
	h.confined = gitrepo.NewThroughRunner(worktree, h.runner)
	return h, nil
}

// newRunner returns a runner whose tenter start runs git in the worktree under the confinement.
func (h *HostGit) newRunner() *gitexec.Runner {
	return gitexec.NewRunner(h.confinement.Wrap, h.confinement.KeptEnv, h.worktree, h.stageDir, h.confinement.StartLimit())
}

// addInOwnStart runs add, which stages pathspecs into the index file indexPath, in a tenter start of its own.
// It returns once that start has exited.
// Inside tenter's PID namespace, no process the add left runs after it returns.
func (h *HostGit) addInOwnStart(add func(*gitrepo.Repo, string, []string) error, indexPath string, pathspecs []string) error {
	runner := h.newRunner()
	err := add(gitrepo.NewThroughRunner(h.worktree, runner), indexPath, pathspecs)
	return errors.Join(err, runner.Close())
}

// checkHostGitStartUnder makes check's start under confinement from worktree, before any wrapped git,
// so an unapproved policy in configDir refuses with nothing changed.
func checkHostGitStartUnder(check HostGitCheck, confinement tenting.Confinement, worktree, configDir string) error {
	err := check(confinement, worktree)
	if errors.Is(err, tenting.ErrRefused) {
		return tenting.HostGitStartRefusal(configDir, err)
	}
	if errors.Is(err, tenting.ErrCheckTimedOut) {
		return startTimedOutRefusal(err)
	}
	return err
}

// startTimedOutRefusal is the refusal of a host git start that its time limit ended.
func startTimedOutRefusal(err error) error {
	return fmt.Errorf("fabricengine: check the host git start, with nothing changed: %w; way forward: run the same command again once the machine is less busy", err)
}

// hostStageRoot returns the host-private directory holding the stage directories of the hub at hubPath.
func hostStageRoot(hubPath string) (string, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("fabricengine: resolve the host stage directory: %w", err)
	}
	hash, err := standalonestate.Hash8(hubPath)
	if err != nil {
		return "", fmt.Errorf("fabricengine: name the host stage directory of the hub at %s: %w", hubPath, err)
	}
	return filepath.Join(stateDir, lymdirs.LymHostDirName, hash), nil
}

// makeStageDir makes one operation's private directory and takes the lock that marks it live.
func makeStageDir(hubPath string) (string, *lock.FileLock, error) {
	root, err := hostStageRoot(hubPath)
	if err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", nil, fmt.Errorf("fabricengine: make the host stage directory: %w", err)
	}
	dir, err := os.MkdirTemp(root, "stage-")
	if err != nil {
		return "", nil, fmt.Errorf("fabricengine: make a stage directory: %w", err)
	}
	stageLock, err := lock.AcquireWriteLock(dir + hostStageLockSuffix)
	if err != nil {
		return "", nil, errors.Join(err, removeStageDir(nil, dir))
	}
	// A sweep that took the lock first has removed the directory, and none removes it while the lock is held.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, errors.Join(fmt.Errorf("fabricengine: make a stage directory: %w", err), stageLock.Release())
	}
	return dir, stageLock, nil
}

// Close ends the tenter start of the confined git runs, removes the operation's private directory and releases its lock.
func (h *HostGit) Close() error {
	var runnerErr error
	if h.runner != nil {
		runnerErr = h.runner.Close()
	}
	return errors.Join(runnerErr, removeStageDir(nil, h.stageDir), h.stageLock.Release())
}

// Runner returns the runner that runs every git child of the worktree inside the confinement.
func (h *HostGit) Runner() *gitexec.Runner {
	return h.runner
}

// asRefusal turns the error of a start tenter refused into the policy's refusal.
// Under tenter's freeze verb a refused start exits as a refusal of the verb does, so its output tells them apart.
func (h *HostGit) asRefusal(err error) error {
	var gitErr *gitexec.GitError
	var verbErr *gitexec.FreezeRefusedError
	switch {
	case errors.As(err, &gitErr) && gitErr.ExitCode == tenting.RefusedExitStatus,
		errors.As(err, &verbErr) && tenting.RefusesPolicy(verbErr.Stderr):
		return tenting.HostGitStartRefusal(h.confinement.ConfigDir, err)
	}
	return err
}

// Commit commits the worktree's index on the own branch and returns the commit.
// Its parents are own's tip and then extraParents.
// A branch that no longer holds own's tip is gitrepo.ErrRefMoved, with the branch unmoved.
func (h *HostGit) Commit(rec *Mutations, own OwnBranch, extraParents []string, message string) (string, error) {
	tree, err := h.confined.WriteTreeFromIndex()
	if err != nil {
		return "", h.asRefusal(err)
	}
	return h.commitTree(rec, own, tree, extraParents, message)
}

// commitTree commits tree on the own branch, with own's tip and then extraParents as its parents, and returns the commit.
// A branch that no longer holds own's tip is gitrepo.ErrRefMoved, with the branch unmoved.
func (h *HostGit) commitTree(rec *Mutations, own OwnBranch, tree string, extraParents []string, message string) (string, error) {
	sha, err := h.store.WriteCommitTree(tree, append([]string{own.Tip}, extraParents...), message)
	if err != nil {
		return "", err
	}
	if err := moveOwnRef(rec, h.store, own, sha, hostRunReason+"commit"); err != nil {
		return "", err
	}
	return sha, nil
}

// ResetMoveOptions holds what a ref-moving reset takes beside its target and mode.
type ResetMoveOptions struct {
	// Floor is the commit the target must contain, empty for none.
	// With one, the target must also contain origin's tip of the branch.
	Floor string
	// ReadFloor, when set, reads the floor once no push or fetch can run, and its answer takes Floor's place.
	// A failed or empty read refuses the reset.
	ReadFloor func() (string, error)
	// Push moves origin's branch to the target too.
	Push bool
	// PushLease is the origin tip the caller's own check of origin read, and empty when origin holds no such branch.
	PushLease string
}

// ResetMoving moves the own branch from own's tip to target and resets what mode names from target's tree.
// ResetModeMixed and ResetModeHard also remove the state of a merge in progress.
// It refuses with nothing changed while a push of the repository runs.
// It refuses the same way when a git file of the branch is a link and when the target falls below the floor.
// ResetModeMixed and ResetModeHard refuse the same way while the index lock is held.
// A branch that no longer holds own's tip is gitrepo.ErrRefMoved.
// A push of the environment's push skip is not sent.
// When the index reset fails after the move, the branch is moved back if nothing was pushed.
// Otherwise the error says that origin and the branch are at target and the worktree is not reset.
func (h *HostGit) ResetMoving(rec *Mutations, own OwnBranch, target string, mode ResetMode, opts ResetMoveOptions) (err error) {
	linkable := append([]string{
		"refs/heads/" + own.Name,
		"refs/remotes/" + originRemoteName + "/" + own.Name,
		"logs/refs/heads/" + own.Name,
		"logs/refs/remotes/" + originRemoteName + "/" + own.Name,
	}, gitrepo.CommonDirLockFiles()...)
	if err := refuseLinkedGitFiles(h.commonDir, linkable...); err != nil {
		return err
	}
	if mode != ResetModeSoft {
		if err := h.refuseHeldIndex(); err != nil {
			return err
		}
	}

	releaseRound, held, err := h.store.TryHoldPushRound()
	if err != nil {
		return err
	}
	if !held {
		return errors.New("fabricengine: a push of this repository is running, so nothing was changed; way forward: retry once it ends")
	}
	defer func() { err = errors.Join(err, releaseRound()) }()
	releaseRefs, held, err := h.store.TryHoldRemoteRefs()
	if err != nil {
		return err
	}
	if !held {
		return errors.New("fabricengine: a fetch or push of this repository is running, so nothing was changed; way forward: retry once it ends")
	}
	defer func() { err = errors.Join(err, releaseRefs()) }()

	pushSkip := EnvSyncOptions().SkipPush
	floor := opts.Floor
	if opts.ReadFloor != nil {
		if floor, err = opts.ReadFloor(); err != nil {
			return fmt.Errorf("fabricengine: the floor of %s could not be read, so nothing was changed: %w; way forward: retry", own.Name, err)
		}
		if floor == "" {
			return fmt.Errorf("fabricengine: %s has no floor to check the target against, so nothing was changed; "+
				"way forward: the operator's reset from a host shell", own.Name)
		}
	}
	if floor != "" {
		if err := h.refuseBelowFloor(own, target, floor, pushSkip); err != nil {
			return err
		}
	}
	pushed := opts.Push && opts.PushLease != "" && !pushSkip
	if pushed {
		if err := pushOwnBranchLeased(rec, h.store, own, target, opts.PushLease); err != nil {
			return err
		}
	}
	if err := moveOwnRef(rec, h.store, own, target, hostRunReason+"reset"); err != nil {
		if pushed {
			return fmt.Errorf("origin's %s moved to %s and the local branch did not: %w; way forward: re-run this reset, which converges", own.Name, target, err)
		}
		return err
	}
	if mode == ResetModeSoft {
		return nil
	}
	if err := resetIndexAndWorktree(rec, h.confined, h.worktree, target, mode == ResetModeHard); err != nil {
		return h.unfinishedReset(rec, own, target, mode, pushed, h.asRefusal(err))
	}
	return removeMergeState(rec, h.gitDir)
}

// unfinishedReset answers for a reset that moved the own branch to target and then failed with cause.
// With nothing pushed it moves the branch back to own's tip.
func (h *HostGit) unfinishedReset(rec *Mutations, own OwnBranch, target string, mode ResetMode, pushed bool, cause error) error {
	// The target is named, since the confined session can move HEAD.
	command := "git read-tree --reset "
	if mode == ResetModeHard {
		command += "-u "
	}
	finish := fmt.Sprintf("way forward: from a host shell, run `%s%s` in the worktree and then re-run the reset", command, target)
	if pushed {
		return fmt.Errorf("origin's %s and the local branch are at %s, but the worktree was not reset: %w; %s",
			own.Name, target, cause, finish)
	}
	moved := OwnBranch{Name: own.Name, Ref: own.Ref, Tip: target}
	if err := moveOwnRef(rec, h.store, moved, own.Tip, hostRunReason+"reset undo"); err != nil {
		// The move's error is not wrapped, so a caller does not read it as the reset's own refused move.
		return fmt.Errorf("the reset of %s failed: %w; the branch could not be moved back from %s: %v; %s",
			own.Name, cause, target, err, finish)
	}
	return fmt.Errorf("the reset of %s failed, so the branch was moved back to %s: %w; way forward: re-run the reset once the cause is gone",
		own.Name, own.Tip, cause)
}

// heldIndexRefusal is the refusal of a write of the index while another git holds its lock.
func (h *HostGit) heldIndexRefusal() error {
	return fmt.Errorf("fabricengine: %s exists, so another git holds the index; way forward: retry once that git ends, "+
		"and when no git runs in the worktree, remove the stale file from a host shell", filepath.Join(h.gitDir, indexLockFileName))
}

// refuseHeldIndex returns the held-index refusal when the index lock stands.
func (h *HostGit) refuseHeldIndex() error {
	_, err := os.Lstat(filepath.Join(h.gitDir, indexLockFileName))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("fabricengine: look for the index lock of %s: %w", h.worktree, err)
	}
	return h.heldIndexRefusal()
}

// refuseBelowFloor returns a refusal unless target contains floor and origin's tip of the own branch.
// With pushSkip set, origin is not read and the floor alone counts.
func (h *HostGit) refuseBelowFloor(own OwnBranch, target, floor string, pushSkip bool) error {
	facts := fabriccore.ResetFloorFacts{Target: target, Floor: floor}
	var err error
	if facts.TargetHoldsFloor, err = h.store.IsAncestor(floor, target); err != nil {
		return err
	}
	if !pushSkip {
		ref := "refs/heads/" + own.Name
		listing, err := h.store.ListRemote(originRemoteName, gitrepo.RemoteQuery{Patterns: []string{ref}})
		if err != nil {
			facts.OriginReadErr = err.Error()
		} else if tip, found := listing.Tip(ref); found {
			facts.OriginTip = tip
			// A tip this repository does not hold cannot lie in the target's history.
			known, err := h.store.HasCommit(tip)
			if err != nil {
				return err
			}
			if known {
				if facts.TargetHoldsOrigin, err = h.store.IsAncestor(tip, target); err != nil {
					return err
				}
			}
		}
	}
	if refusal := fabriccore.ResetFloorRefusal(facts); refusal != "" {
		return errors.New(refusal)
	}
	return nil
}

// resetTo resets the index, and for ResetModeHard the worktree, from target's tree, then removes the merge state.
func (h *HostGit) resetTo(rec *Mutations, target string, mode ResetMode) error {
	if err := resetIndexAndWorktree(rec, h.confined, h.worktree, target, mode == ResetModeHard); err != nil {
		return h.asRefusal(err)
	}
	return removeMergeState(rec, h.gitDir)
}

// ResetInPlace resets what mode names from target's tree and moves no branch.
// ResetModeMixed and ResetModeHard also remove the state of a merge in progress.
// While HEAD is detached, every mode also writes target to HEAD.
func (h *HostGit) ResetInPlace(rec *Mutations, target string, mode ResetMode) error {
	head, err := ReadTentFile(h.gitDir, headFileName)
	if err != nil {
		return err
	}
	if mode != ResetModeSoft {
		if err := h.resetTo(rec, target, mode); err != nil {
			return err
		}
	}
	if _, detached := dotgit.ParseHead(head); !detached {
		return nil
	}
	return writeDetachedHead(rec, h.gitDir, target)
}

// hostStageHook is a test seam, nil in production, called with a stage's directory once its add has run.
var hostStageHook atomic.Pointer[func(stageDir string)]

// Stage stages every change under pathspecs into the worktree's index.
// The pathspecs keep git's pathspec meaning, and an empty list stages nothing.
// It holds the index lock while git adds to a private copy of the index, which then replaces the index.
// It refuses with the index unchanged while the lock is held.
// It refuses the same way an index that is not a regular file.
// Pathspecs that reach a submodule or a nested repository are refused too.
func (h *HostGit) Stage(rec *Mutations, pathspecs []string) error {
	return h.stageThroughCopy(rec, pathspecs, (*gitrepo.Repo).StageIntoIndex)
}

// StageUpdate stages the changes of the tracked files under pathspecs into the worktree's index, adding no new file.
// An empty list stages nothing.
// It locks, refuses and replaces the index as a stage of every change does.
func (h *HostGit) StageUpdate(rec *Mutations, pathspecs []string) error {
	return h.stageThroughCopy(rec, pathspecs, (*gitrepo.Repo).StageUpdateIntoIndex)
}

// stageThroughCopy runs add on a private copy of the index under the index lock and renames the copy over the index.
func (h *HostGit) stageThroughCopy(rec *Mutations, pathspecs []string, add func(*gitrepo.Repo, string, []string) error) (err error) {
	if len(pathspecs) == 0 {
		return nil
	}
	indexLock, err := fsx.OpenBelow(h.gitDir, indexLockFileName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return h.heldIndexRefusal()
	}
	if err != nil {
		return fmt.Errorf("fabricengine: lock the index of %s: %w", h.worktree, err)
	}
	replaced := false
	defer func() {
		if replaced {
			err = errors.Join(err, indexLock.Close())
			return
		}
		err = errors.Join(err, releaseIndexLock(h.gitDir, indexLock))
	}()

	copyPath, err := h.copyIndex()
	if err != nil {
		return err
	}
	if err := h.refuseGitlinks(copyPath, pathspecs); err != nil {
		return err
	}
	if err := h.addInOwnStart(add, copyPath, pathspecs); err != nil {
		return h.asRefusal(err)
	}
	if err := h.refuseGitlinks(copyPath, pathspecs); err != nil {
		return err
	}
	if hook := hostStageHook.Load(); hook != nil {
		(*hook)(h.stageDir)
	}
	if err := replaceIndex(rec, h.gitDir, indexLock, copyPath); err != nil {
		return err
	}
	replaced = true
	return nil
}

// copyIndex copies the worktree's index into the stage directory and returns the copy's path.
// The copy keeps the index's modification time, by which git tells which entries it must read again.
func (h *HostGit) copyIndex() (copyPath string, err error) {
	index, err := fsx.OpenBelow(h.gitDir, indexFileName, os.O_RDONLY, 0)
	if err != nil {
		return "", fmt.Errorf("fabricengine: open the index of %s: %w", h.worktree, err)
	}
	defer index.Close()
	info, err := index.Stat()
	if err != nil {
		return "", fmt.Errorf("fabricengine: stat the index of %s: %w", h.worktree, err)
	}
	// A confined child writes the stage directory, so the copy is created without following what it left there.
	if err := removeStageIndex(h.stageDir); err != nil {
		return "", err
	}
	indexCopy, err := fsx.OpenBelow(h.stageDir, indexFileName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("fabricengine: create the index copy: %w", err)
	}
	defer func() { err = errors.Join(err, indexCopy.Close()) }()
	if _, err := io.Copy(indexCopy, index); err != nil {
		return "", fmt.Errorf("fabricengine: copy the index of %s: %w", h.worktree, err)
	}
	if err := fsx.SetModTime(indexCopy, info.ModTime()); err != nil {
		return "", err
	}
	return indexCopy.Name(), nil
}

// refuseGitlinks returns a refusal when the index file indexPath holds a gitlink under pathspecs.
func (h *HostGit) refuseGitlinks(indexPath string, pathspecs []string) error {
	gitlinks, err := h.confined.IndexGitlinks(indexPath, pathspecs)
	if err != nil {
		return h.asRefusal(err)
	}
	if refusal := fabriccore.HostStageRefusal(gitlinks); refusal != "" {
		return errors.New(refusal)
	}
	return nil
}
