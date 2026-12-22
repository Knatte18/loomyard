// hostgitrequest.go serves one git operation a confined session asks the host to run on its pair's own branch.
// It reads the facts an admission rule judges, and runs an admitted stage, commit, reset, records commit or records pull.

package fabricengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// HostReflogMark opens the reflog message of every ref the host moves.
// A reflog entry opening with it was written by the host.
const HostReflogMark = "lym host run"

// HostGitOpKind names which git operation a HostGitOp asks for.
type HostGitOpKind string

// The operations the host runs.
const (
	// HostGitStage stages into the worktree's index.
	HostGitStage HostGitOpKind = "stage"
	// HostGitCommit commits the index on the own branch.
	HostGitCommit HostGitOpKind = "commit"
	// HostGitReset resets to a commit.
	HostGitReset HostGitOpKind = "reset"
	// HostGitRecordsCommit commits the worktree content of its pathspecs alone on the pair's own records branch.
	HostGitRecordsCommit HostGitOpKind = "records-commit"
	// HostGitRecordsPull fast-forwards the pair's own records branch, with its index and worktree, to the branch's upstream.
	HostGitRecordsPull HostGitOpKind = "records-pull"
	// HostGitBoardCommit commits the worktree content of its pathspecs alone on the branch of the hub's Bolt checkout.
	HostGitBoardCommit HostGitOpKind = "board-commit"
	// HostGitBoardPull brings the hub's Bolt checkout up to date with its upstream.
	HostGitBoardPull HostGitOpKind = "board-pull"
)

// OnBolt reports whether the operation acts in the hub's Bolt checkout rather than in a worktree of the caller's pair.
func (k HostGitOpKind) OnBolt() bool {
	return k == HostGitBoardCommit || k == HostGitBoardPull
}

// HostGitOp is one git operation asked of the host; only the fields of its Kind are read.
type HostGitOp struct {
	Kind HostGitOpKind
	// Pathspecs are a stage's, a records commit's or a board commit's pathspecs, relative to the worktree root.
	Pathspecs []string
	// All stages the whole worktree, as `git add -A` with no pathspec does.
	All bool
	// Update stages the changes of tracked files alone, as `git add -u` does.
	Update bool
	// Message is a commit's message.
	Message string
	// AllowEmpty admits a commit whose tree is the own branch's.
	AllowEmpty bool
	// Mode is what a reset resets beside the branch.
	Mode ResetMode
	// Target is the full id of the commit a reset goes to.
	Target string
}

// HostGitFacts is what is read of a worktree for judging and running one HostGitOp.
type HostGitFacts struct {
	// OwnName and OwnTip are the pair's own branch and the commit it holds.
	OwnName string
	OwnTip  string
	// OwnRefusal is why the own branch could not be read; when set, no other field is.
	OwnRefusal string
	// HeadRef is the branch the worktree's HEAD names, empty when HEAD names none.
	HeadRef string
	// HeadCommit is the commit HEAD resolves to, empty when it resolves to none.
	HeadCommit string
	// InProgress names the files and directories of an unfinished merge, rebase, cherry-pick or revert.
	InProgress []string
	// MergeInProgress reports whether a merge is unfinished.
	MergeInProgress bool
	// Unmerged reports whether the index holds an unresolved conflict; it is read for a soft reset alone.
	Unmerged bool
	// Embedded lists the nested repositories and gitlinks the pathspecs of a stage, records commit or board commit reach.
	Embedded []string
	// TargetIsCommit reports whether a reset's target names a commit; the fields below are read only when it does.
	TargetIsCommit bool
	TargetIsOwnTip bool
	TargetIsHead   bool
	// TargetOnOwn reports whether the target is OwnTip or one of its ancestors.
	TargetOnOwn bool
	// Floor is the commit below which the own branch may not move, empty when none is found.
	Floor            string
	TargetHoldsFloor bool
	// TargetInTrustedReflog reports whether the host itself once moved the own branch to the target.
	TargetInTrustedReflog bool
}

// HostGitResult is what a run of a HostGitOp answers, as a git command would.
type HostGitResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
	// Commit is the commit a records commit or a board commit landed, empty when it landed none.
	Commit string
	// Skip and SkipDetail are why a board pull left the board where it was, both empty when it brought the board up to date.
	Skip       fabriclayout.BoltSkip
	SkipDetail string
}

// inProgressEntries are the entries of an admin dir that mark an unfinished git operation.
var inProgressEntries = []string{mergeHeadFileName, "rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD", "REVERT_HEAD"}

// ReadUnfinishedOperations names the entries of the admin dir gitDir that mark an unfinished git operation.
// It also reports whether a merge is among them.
// Only the InProgress and MergeInProgress fields of the answer are set.
func ReadUnfinishedOperations(gitDir string) (HostGitFacts, error) {
	var facts HostGitFacts
	for _, name := range inProgressEntries {
		_, err := os.Lstat(filepath.Join(gitDir, name))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return HostGitFacts{}, fmt.Errorf("fabricengine: look for %s in %s: %w", name, gitDir, err)
		default:
			facts.InProgress = append(facts.InProgress, name)
		}
	}
	facts.MergeInProgress = slices.Contains(facts.InProgress, mergeHeadFileName)
	return facts, nil
}

// OpenHostGitFor prepares a HostGit for running an operation of kind in the worktree of l.
// It refuses the prime worktree and a missing host git policy with nothing changed.
// The confined git runs of the operation share a tenter start, but for a stage's add, which has one of its own.
// A stage or a commit makes that start at its first confined git run, which changes nothing:
// a policy tenter refuses is refused at that run, with the same refusal.
// Every other kind makes it here, so a policy tenter refuses is refused before any read.
func OpenHostGitFor(l *lymcwd.Location, kind HostGitOpKind) (*HostGit, error) {
	return openHostGitAt(l.HubPath, l.WorktreePath(), kind != HostGitStage && kind != HostGitCommit)
}

// ReadHostGitFacts reads what judging op in the worktree of l takes, with host open on that worktree.
// The own branch is found by the worktree's name, never by following HEAD.
// No read runs a filter of the worktree or of a repository nested in it.
// It refuses the prime worktree, which has no own branch.
func ReadHostGitFacts(host *HostGit, l *lymcwd.Location, op HostGitOp) (HostGitFacts, error) {
	own, refusal, err := readOwnBranch(l)
	if err != nil || refusal != "" {
		return HostGitFacts{OwnRefusal: refusal}, err
	}
	facts, err := host.readWorktreeFacts(HostGitFacts{OwnName: own.Name, OwnTip: own.Tip}, op)
	if err != nil || op.Kind != HostGitReset {
		return facts, err
	}
	if op.Mode == ResetModeSoft {
		if facts.Unmerged, err = host.confined.HasUnmergedEntries(); err != nil {
			return HostGitFacts{}, host.asRefusal(err)
		}
	}
	if err := readTargetFacts(host, l, own, op.Target, &facts); err != nil {
		return HostGitFacts{}, err
	}
	return facts, nil
}

// readOwnBranch reads the own code branch of the pair at l, or the refusal that says why it cannot be read.
// It refuses the prime worktree, which has no own branch.
func readOwnBranch(l *lymcwd.Location) (own OwnBranch, refusal string, err error) {
	prime, err := IsPrimeWorktree(l)
	if err != nil {
		return OwnBranch{}, "", err
	}
	if text, hard := fabriccore.HostOwnBranchRefusal(prime, ""); hard {
		return OwnBranch{}, "", fmt.Errorf("fabricengine: %s %s", l.WorktreeName, text)
	}
	cfg, err := LoadConfig(ConfigDirs(l))
	if err != nil {
		return OwnBranch{}, "", err
	}
	own, err = NewTopology(cfg).PairOwnBranch(l, l.WorktreeName)
	if err != nil {
		refusal, _ = fabriccore.HostOwnBranchRefusal(false, err.Error())
		return OwnBranch{}, refusal, nil
	}
	return own, "", nil
}

// readWorktreeFacts adds to facts, whose own branch is read already, what is read of the worktree for op:
// its HEAD, its unfinished operations, and the repositories a stage or a records commit reaches.
func (h *HostGit) readWorktreeFacts(facts HostGitFacts, op HostGitOp) (HostGitFacts, error) {
	if err := readHeadFacts(h.worktree, h.gitDir, h.store, &facts); err != nil {
		return HostGitFacts{}, err
	}
	unfinished, err := ReadUnfinishedOperations(h.gitDir)
	if err != nil {
		return HostGitFacts{}, err
	}
	facts.InProgress, facts.MergeInProgress = unfinished.InProgress, unfinished.MergeInProgress
	// A records commit with no pathspec stages nothing, and an empty pathspecs would reach the whole worktree.
	if op.Kind == HostGitStage || (op.Kind == HostGitRecordsCommit && len(op.Pathspecs) > 0) {
		if facts.Embedded, err = h.embeddedUnder(op); err != nil {
			return HostGitFacts{}, err
		}
	}
	return facts, nil
}

// readHeadFacts fills the HEAD fields of facts from the HEAD in gitDir, the admin dir of worktree.
// It reads HEAD without following a link.
// store is the repository whose refs HEAD names.
func readHeadFacts(worktree, gitDir string, store *gitrepo.Repo, facts *HostGitFacts) error {
	head, err := ReadTentFile(gitDir, headFileName)
	if err != nil {
		return fmt.Errorf("fabricengine: read HEAD of %s: %w", worktree, err)
	}
	branch, detached := dotgit.ParseHead(head)
	if detached {
		facts.HeadCommit = strings.TrimSpace(string(head))
		return nil
	}
	if branch == "" {
		return nil
	}
	facts.HeadRef = branch
	tip, err := store.RefSHA("refs/heads/" + branch)
	if errors.Is(err, gitrepo.ErrRefNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("fabricengine: read the tip of %s: %w", branch, err)
	}
	facts.HeadCommit = tip
	return nil
}

// embeddedUnder returns, sorted, the nested repositories and index gitlinks the stage or records commit op reaches.
func (h *HostGit) embeddedUnder(op HostGitOp) ([]string, error) {
	pathspecs := op.Pathspecs
	if op.All || op.Update {
		pathspecs = nil
	}
	nested, err := embeddedRepositories(h.confined, h.worktree, pathspecs)
	if err != nil {
		return nil, h.asRefusal(err)
	}
	gitlinks, err := h.confined.IndexGitlinks(filepath.Join(h.gitDir, indexFileName), pathspecs)
	if err != nil {
		return nil, h.asRefusal(err)
	}
	embedded := append(nested, gitlinks...)
	slices.Sort(embedded)
	return slices.Compact(embedded), nil
}

// readTargetFacts fills the fields of facts that describe a reset to target.
func readTargetFacts(host *HostGit, l *lymcwd.Location, own OwnBranch, target string, facts *HostGitFacts) error {
	if facts.TargetIsCommit = host.store.SHAExists(target); !facts.TargetIsCommit {
		return nil
	}
	facts.TargetIsOwnTip = target == own.Tip
	facts.TargetIsHead = target == facts.HeadCommit
	var err error
	if facts.TargetOnOwn, err = host.store.IsAncestor(target, own.Tip); err != nil {
		return err
	}
	if facts.Floor, err = hostGitFloor(host, l, own); err != nil {
		return err
	}
	if facts.Floor != "" {
		if facts.TargetHoldsFloor, err = host.store.IsAncestor(facts.Floor, target); err != nil {
			return err
		}
	}
	facts.TargetInTrustedReflog, err = trustedReflogHolds(host.store, own, target)
	return err
}

// hostGitFloor returns the commit below which own may not move: origin's tracking tip of the branch.
// With none, it is the merge base of own's tip with the parent branch the pair's origin record names.
// It answers empty when neither is found.
func hostGitFloor(host *HostGit, l *lymcwd.Location, own OwnBranch) (string, error) {
	facts := fabriccore.HostGitFloorFacts{Remote: originRemoteName, OwnName: own.Name}
	tracking := fabriccore.HostGitFloorSource(facts)
	tracked, found, err := refTip(host.store, tracking)
	if err != nil || found {
		return tracked, err
	}
	// The records worktree is one a confined session writes, so the record is read without following a link.
	origin, err := readTentOrigin(l, l.WorktreeName)
	if err != nil {
		return "", err
	}
	facts.ParentBranch, facts.Missing = origin.ParentBranch, []string{tracking}
	for ref := fabriccore.HostGitFloorSource(facts); ref != ""; ref = fabriccore.HostGitFloorSource(facts) {
		parent, found, err := refTip(host.store, ref)
		if err != nil {
			return "", err
		}
		if found {
			return host.store.MergeBase(own.Tip, parent)
		}
		facts.Missing = append(facts.Missing, ref)
	}
	return "", nil
}

// refTip returns the commit of the full ref name ref, and whether the ref exists.
func refTip(store *gitrepo.Repo, ref string) (string, bool, error) {
	tip, err := store.RefSHA(ref)
	if errors.Is(err, gitrepo.ErrRefNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: read %s: %w", ref, err)
	}
	return tip, true, nil
}

// trustedReflogHolds reports whether an entry the host wrote in own's reflog moved the branch to target.
func trustedReflogHolds(store *gitrepo.Repo, own OwnBranch, target string) (bool, error) {
	entries, err := store.Reflog("refs/heads/" + own.Name)
	// git refuses to show a ref that has no reflog.
	var gitErr *gitexec.GitError
	if errors.As(err, &gitErr) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(entries, func(entry gitrepo.ReflogEntry) bool {
		return entry.Value == target && strings.HasPrefix(entry.Subject, HostReflogMark)
	}), nil
}

// embeddedRepositories returns the directories below worktree that hold a `.git` entry and that pathspecs reach.
// The result is sorted and relative to worktree.
// An empty pathspecs reaches the whole worktree.
// The walk follows no symlink.
// It enters no listed directory and no `.git`.
// It skips every directory that the ignore rules of confined ignore.
func embeddedRepositories(confined *gitrepo.Repo, worktree string, pathspecs []string) ([]string, error) {
	if len(pathspecs) == 0 {
		pathspecs = []string{"."}
	}
	var found, level []string
	for _, pathspec := range pathspecs {
		start, nested, err := walkStart(worktree, pathspec)
		if err != nil {
			return nil, err
		}
		switch {
		case nested:
			found = append(found, start)
		case start != "":
			level = append(level, start)
		}
	}
	for len(level) > 0 {
		var children []string
		for _, dir := range level {
			entries, err := os.ReadDir(filepath.Join(worktree, dir))
			// A running build may remove a directory after its parent listed it.
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("fabricengine: list %s of %s: %w", dir, worktree, err)
			}
			for _, entry := range entries {
				if entry.IsDir() && entry.Name() != gitEntryName {
					// The leading ./ keeps git from reading a name that opens with ':' as pathspec magic.
					children = append(children, "./"+path.Join(dir, entry.Name()))
				}
			}
		}
		ignored, err := confined.IgnoredPaths(children, gitrepo.IgnoreQuery{})
		if err != nil {
			return nil, err
		}
		level = nil
		for _, child := range children {
			if slices.Contains(ignored, child) {
				continue
			}
			dir := strings.TrimPrefix(child, "./")
			nested, err := holdsGitEntry(worktree, dir)
			if err != nil {
				return nil, err
			}
			if nested {
				found = append(found, dir)
			} else {
				level = append(level, dir)
			}
		}
	}
	slices.Sort(found)
	return slices.Compact(found), nil
}

// walkStart returns the directory the walk for pathspec starts at, the longest prefix of it without a glob character.
// nested reports that a directory on the way there holds a `.git` entry, and start then names that directory.
// An empty start means pathspec reaches no directory.
func walkStart(worktree, pathspec string) (start string, nested bool, err error) {
	start = "."
	for _, element := range strings.Split(path.Clean(pathspec), "/") {
		if element == "." || strings.ContainsAny(element, `*?[\`) {
			break
		}
		if element == gitEntryName {
			return "", false, nil
		}
		start = path.Join(start, element)
		info, err := os.Lstat(filepath.Join(worktree, start))
		// ENOTDIR means a plain file stands where a directory of the path would.
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return "", false, nil
		}
		if err != nil {
			return "", false, fmt.Errorf("fabricengine: look at %s of %s: %w", start, worktree, err)
		}
		if !info.IsDir() {
			return "", false, nil
		}
		nested, err := holdsGitEntry(worktree, start)
		if err != nil || nested {
			return start, nested, err
		}
	}
	return start, false, nil
}

// holdsGitEntry reports whether the directory dir of worktree holds a `.git` entry of any type.
func holdsGitEntry(worktree, dir string) (bool, error) {
	_, err := os.Lstat(filepath.Join(worktree, dir, gitEntryName))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("fabricengine: look for a repository at %s of %s: %w", dir, worktree, err)
	}
	return true, nil
}

// RunHostGitOperation runs op, which the caller admitted on facts, with host open on the worktree of l.
// The own branch moves only from the tip facts holds, whatever HEAD names by then.
// A failure answers exit status 1 with its text, which names the way forward.
func RunHostGitOperation(host *HostGit, l *lymcwd.Location, op HostGitOp, facts HostGitFacts) HostGitResult {
	rec := NewMutations(l.HubPath)
	own := OwnBranch{Name: facts.OwnName, Ref: "refs/heads/" + facts.OwnName, Tip: facts.OwnTip}
	var stdout, commit string
	var err error
	switch op.Kind {
	case HostGitStage:
		err = runHostStage(rec, host, op)
	case HostGitCommit:
		stdout, err = runHostCommit(rec, host, own, op)
	case HostGitReset:
		stdout, err = runHostReset(rec, host, l, own, op, facts)
	case HostGitRecordsCommit:
		commit, err = runHostRecordsCommit(rec, host, own, op)
	case HostGitRecordsPull:
		err = runHostRecordsPull(rec, host, own)
	default:
		err = fmt.Errorf("fabricengine: no host git operation %q", op.Kind)
	}
	if errors.Is(err, gitrepo.ErrRefMoved) {
		retry := "run the git command again"
		if op.Kind == HostGitRecordsCommit || op.Kind == HostGitRecordsPull {
			retry = "run the lym verb again"
		}
		err = fmt.Errorf("fabricengine: %s moved since it was read, so it was not moved; way forward: %s: %w", own.Name, retry, err)
	}
	if err != nil {
		return HostGitResult{ExitCode: 1, Stderr: err.Error() + "\n"}
	}
	return HostGitResult{Stdout: stdout, Commit: commit}
}

// runHostStage stages what op names.
func runHostStage(rec *Mutations, host *HostGit, op HostGitOp) error {
	pathspecs := op.Pathspecs
	if op.All || len(pathspecs) == 0 {
		pathspecs = []string{"."}
	}
	if op.Update {
		return host.StageUpdate(rec, pathspecs)
	}
	return host.Stage(rec, pathspecs)
}

// runHostCommit commits the index on own and returns the line git prints for the commit.
func runHostCommit(rec *Mutations, host *HostGit, own OwnBranch, op HostGitOp) (string, error) {
	tree, err := host.confined.WriteTreeFromIndex()
	if err != nil {
		return "", host.asRefusal(err)
	}
	tipTree, err := host.store.CommitTree(own.Tip)
	if err != nil {
		return "", err
	}
	if refusal := fabriccore.HostCommitRefusal(tree == tipTree, op.AllowEmpty); refusal != "" {
		return "", errors.New(refusal)
	}
	sha, err := host.commitTree(rec, own, tree, nil, op.Message)
	if err != nil {
		return "", err
	}
	short, subject, err := commitLine(host.store, sha)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("[%s %s] %s\n", own.Name, short, subject), nil
}

// runHostReset resets as op says and returns what git prints for it.
// A target that is neither own's tip nor HEAD's commit moves own; any other moves no branch.
func runHostReset(rec *Mutations, host *HostGit, l *lymcwd.Location, own OwnBranch, op HostGitOp, facts HostGitFacts) (string, error) {
	var err error
	if fabriccore.HostResetMoves(op.Target, facts.OwnTip, facts.HeadCommit) {
		readFloor := func() (string, error) { return hostGitFloor(host, l, own) }
		err = host.ResetMoving(rec, own, op.Target, op.Mode, ResetMoveOptions{ReadFloor: readFloor})
	} else {
		err = host.ResetInPlace(rec, op.Target, op.Mode)
	}
	if err != nil || op.Mode != ResetModeHard {
		return "", err
	}
	short, subject, err := commitLine(host.store, op.Target)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("HEAD is now at %s %s\n", short, subject), nil
}

// commitLine returns the abbreviated id and the subject of the commit sha.
func commitLine(store *gitrepo.Repo, sha string) (short, subject string, err error) {
	subjects, err := store.CommitSubjects([]string{sha})
	if err != nil {
		return "", "", err
	}
	return subjects[0].ShortSHA, subjects[0].Subject, nil
}
