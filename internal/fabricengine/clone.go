// clone.go implements CloneHub, the clone orchestration that tears the hub down when any step fails,
// and the refusal of a hub without its Bolt checkout, as a killed clone or the old layout leaves it.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// staleFabricAnchorName is the old marker filename, which a clone refuses rather than re-anchor at the wrong subpath.
const staleFabricAnchorName = lymcwd.StaleAnchorFileName

const movedHubSuffix = ".old"

// DiscardWorkFlag is the clone flag that lets --reset remove a hub whose stores hold work origin lacks.
const DiscardWorkFlag = fabriccore.CloneDiscardWorkFlag

// hubWorkWayForward spells the way forward of a clone run from cwd into hubPath that is refused over work.
func hubWorkWayForward(cwd, hubPath string, opts fabriclayout.CloneOptions, work fabriccore.HubWork) string {
	return fabriccore.HubWorkWayForward(cwd, moveAsideWayForward(hubPath), opts, work)
}

// hubCloneCompleted reports whether the hub holds what a clone makes after its two repositories:
// the Bolt checkout and a committed anchor marker in the prime's records store.
// A probe that fails reports false.
func hubCloneCompleted(reader *snapshotReader, hubPath string) bool {
	if _, err := os.Lstat(filepath.Join(fabriclayout.BoltDir(hubPath), ".git")); err != nil {
		return false
	}
	marked, err := reader.repo(weftname.SiblingPath(hubPath, primeNameOfHub(hubPath))).TreeHasPath("HEAD", lymcwd.AnchorFileName)
	return err == nil && marked
}

// primeNameOfHub returns the name of the prime worktree of the hub at hubPath.
func primeNameOfHub(hubPath string) string {
	return strings.TrimSuffix(filepath.Base(hubPath), fabriclayout.HubSuffix)
}

// linkedWorktreeNames returns the names of the linked worktrees directly in hubPath.
func linkedWorktreeNames(hubPath string) ([]string, error) {
	entries, err := os.ReadDir(hubPath)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", hubPath, err)
	}
	var names []string
	for _, entry := range entries {
		// A linked worktree's .git is a file naming its repository's git dir.
		if info, err := os.Lstat(filepath.Join(hubPath, entry.Name(), ".git")); err == nil && info.Mode().IsRegular() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// moveAsideWayForward spells the move of the hub out of a clone's way.
// A moved hub's worktree links hold the old absolute paths, so the command repairs them in each store.
func moveAsideWayForward(hubPath string) string {
	moved := hubPath + movedHubSuffix
	command := fmt.Sprintf("mv %s %s", hubPath, moved)

	names, err := linkedWorktreeNames(hubPath)
	if err != nil {
		names = nil
	}
	// A linked worktree's git dir is <store>/.git/worktrees/<id>, which names the store it belongs to.
	// A worktree of any other repository is left out, since a repair of it would fail the command.
	worktreesByStore := map[string][]string{}
	for _, name := range names {
		pointer, err := os.ReadFile(filepath.Join(hubPath, name, ".git"))
		if err != nil {
			continue
		}
		gitDir := filepath.FromSlash(strings.TrimSpace(strings.TrimPrefix(string(pointer), "gitdir:")))
		store := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(gitDir))))
		worktreesByStore[store] = append(worktreesByStore[store], filepath.Join(moved, name))
	}
	prime := primeNameOfHub(hubPath)
	for _, store := range []string{prime, filepath.Base(weftname.SiblingPath(hubPath, prime))} {
		if worktrees := worktreesByStore[store]; len(worktrees) > 0 {
			command += fmt.Sprintf(" && git -C %s worktree repair %s", filepath.Join(moved, store), strings.Join(worktrees, " "))
		}
	}
	return fmt.Sprintf("move it aside with `%s`, choosing another name than %s when that one exists, and run the same clone again", command, moved)
}

// oldLayoutHub reports whether the hub at hubPath holds the old layout's board directory beside its pairs.
// hubPath must hold no Bolt checkout.
func oldLayoutHub(hubPath string) bool {
	info, err := os.Stat(filepath.Join(hubPath, lymdirs.OldLayoutBoardDirName))
	return err == nil && info.IsDir()
}

// oldLayoutCause states that the hub at hubPath holds the old layout, which no lym reads.
func oldLayoutCause(hubPath string) string {
	return fmt.Sprintf("the hub at %s has the old layout, a %s directory and no %s checkout, which this lym does not read",
		hubPath, lymdirs.OldLayoutBoardDirName, fabriclayout.BoltDirName)
}

// oldLayoutWayForward states, for the hub of l when it holds the old layout, why it has no board dir and the way forward:
// the --reset clone that replaces the hub, or a move aside and a fresh clone.
// It returns the empty string for any other hub.
// The clone it names never discards any work of the hub.
func oldLayoutWayForward(l *lymcwd.Location) string {
	if !oldLayoutHub(l.HubPath) {
		return ""
	}
	// A records layout that cannot be read leaves the placeholders the replacement names in place of the URLs.
	replacement, _ := hubReplacementClone(newSnapshotReader(), l, false)
	return oldLayoutCause(l.HubPath) + "; way forward: replace the hub with " + replacement + ", or " + moveAsideWayForward(l.HubPath)
}

// hubReplacementClone spells the --reset clone that replaces the hub of l, from the origin URLs its stores record.
// A one-repository hub gets its join and its seed.
// With discardsWork the clone accepts the loss of the work origin lacks.
// An unreadable URL is named by a placeholder.
// The error of a records layout that cannot be read is returned beside the text.
func hubReplacementClone(reader *snapshotReader, l *lymcwd.Location, discardsWork bool) (string, error) {
	codeURL := "<project-url>"
	if url, err := reader.repo(l.WorktreePath()).RemoteURL(originRemoteName); err == nil {
		codeURL = url
	}
	recordsURL := "<records-url>"
	oneRepository := false
	var layoutErr error
	if recordsRoot, err := RecordsRepoRoot(l); err == nil {
		ns, nsErr := originNamespaceAt(reader.repo(recordsRoot), recordsRoot)
		layoutErr = nsErr
		oneRepository = errors.Is(nsErr, ErrRecordsLayout) || ns != (gitrepo.RefNamespace{})
		if !oneRepository {
			if url, err := reader.repo(recordsRoot).RemoteURL(originRemoteName); err == nil {
				recordsURL = url
			}
		}
	}

	parent := filepath.Dir(l.HubPath)
	resetClone := func(opts fabriclayout.CloneOptions) string {
		opts.DiscardWork = discardsWork
		return "`" + fabriccore.CloneResetCommand(parent, opts) + "`"
	}
	if !oneRepository {
		return resetClone(fabriclayout.CloneOptions{WeftURL: recordsURL, WarpURL: codeURL}), layoutErr
	}
	join := resetClone(fabriclayout.CloneOptions{WeftURL: codeURL})
	seed := resetClone(fabriclayout.CloneOptions{SingleRepo: true, Shortname: "<shortname>", WeftURL: codeURL})
	return fmt.Sprintf("%s when origin holds the hub's board, or %s when it holds none", join, seed), layoutErr
}

// noHubWayForward states that the worktree of l is no hub worktree, and the two ways forward.
// It returns the empty string when the folder above the worktree is a hub, a broken one included:
// that folder has the hub suffix, a Bolt checkout or the old layout's board directory.
// A folder whose Bolt checkout cannot be looked for counts as a hub.
func noHubWayForward(l *lymcwd.Location) string {
	if strings.HasSuffix(l.HubPath, fabriclayout.HubSuffix) {
		return ""
	}
	if _, err := os.Lstat(fabriclayout.BoltDir(l.HubPath)); !errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if oldLayoutHub(l.HubPath) {
		return ""
	}
	return fmt.Sprintf("%s is no hub worktree: the folder above it, %s, is no hub; "+
		"way forward: run the command in <hub>/<project>, or make a hub with `lym fabric clone`", l.WorktreePath(), l.HubPath)
}

// RefuseHubWithoutBolt refuses the worktree of l when its hub's Bolt checkout holds no repository.
// A killed clone leaves a hub so, and so does the old layout, whose board directory sits beside the pairs.
// The refusal names which of the two it found and the --reset clone that replaces the hub.
// It also names the work that clone would lose.
// An unreadable URL is named by a placeholder.
// For a worktree in no hub, the refusal says so and names the two ways forward instead.
func RefuseHubWithoutBolt(l *lymcwd.Location) error {
	boltDir := fabriclayout.BoltDir(l.HubPath)
	if _, err := os.Lstat(filepath.Join(boltDir, ".git")); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("fabricengine: look for the repository of the %s checkout at %s: %w", fabriclayout.BoltDirName, boltDir, err)
	}
	if noHub := noHubWayForward(l); noHub != "" {
		return errors.New(noHub)
	}

	reader := newSnapshotReader()
	work, workErr := hubWorkOriginLacks(reader, l.HubPath)
	discardsWork := workErr == nil && len(work.InUse) == 0 && len(work.Stores) > 0
	replacement, layoutErr := hubReplacementClone(reader, l, discardsWork)
	cause := fmt.Sprintf("the hub at %s has no repository at its %s checkout %s, as a clone that stopped before making it leaves",
		l.HubPath, fabriclayout.BoltDirName, boltDir)
	if oldLayoutHub(l.HubPath) {
		cause = oldLayoutCause(l.HubPath)
	}
	refusal := cause + "; way forward: replace the hub with " + replacement
	if discardsWork {
		refusal += "; that clone loses the work origin lacks: " + strings.Join(work.Stores, "; ") +
			"; to keep it, push or commit it first, or " + moveAsideWayForward(l.HubPath)
	}
	if len(work.InUse) > 0 {
		refusal += "; that clone is refused while the hub is in use by " + strings.Join(work.InUse, "; ") +
			": land or remove that work first, or " + moveAsideWayForward(l.HubPath)
	}
	refused := errors.New(refusal)
	if layoutErr != nil {
		refused = fmt.Errorf("%w; the records store's layout also cannot be read: %w", refused, layoutErr)
	}
	if workErr != nil {
		refused = fmt.Errorf("%w; what the hub holds also cannot be read: %w", refused, workErr)
	}
	return refused
}

// CloneResult carries the geometry of a hub whose clone, board worktree and anchor are set up.
// It holds only git and geometry values.
type CloneResult struct {
	fabriclayout.MutationRecord
	// HubPath is the created <name>-LYMHUB container directory.
	HubPath string
	// Anchor is the resolved lym-anchor subpath, "." for the repository root.
	Anchor string
	// BoardDir is the weft:main checkout.
	BoardDir string
	// WeftBase is the weft-side directory paired with PrimeCwd.
	WeftBase string
	// PrimeCwd is the resolved prime warp worktree path at Anchor.
	PrimeCwd string
	// WarpURL is the effective warp URL actually cloned, whether supplied or derived from the recorded binding.
	WarpURL string
	// WarpBindingRecorded is true only when this clone wrote the .lym-warp record.
	WarpBindingRecorded bool
	// Shortname is the effective repo shortname, empty when the weft is bound but has no shortname.
	Shortname string
	// ShortnameRecorded is true only when this clone wrote the .lym-shortname record.
	ShortnameRecorded bool
	// Warning is non-empty when the clone succeeded but left something the operator must do.
	Warning string
	// SeamWarning is the warning text of a failed worktree event for the prime, naming the render verb that repairs it.
	// CloneHub leaves it empty.
	SeamWarning string
	// seed is set only by a SingleRepo clone, and marks the result as a seeded one.
	seed *cloneSeed
}

// cloneSeed holds what a SingleRepo clone's seed push and the teardown of a failed one need.
type cloneSeed struct {
	// container is the directory the hub was created in.
	container string
	hubPath   string
	// hubTok proves this clone created hubPath.
	hubTok      createdToken
	recordsPath string
	boardDir    string
	// recordsBranch is the prime's records branch.
	recordsBranch string
	// observedTip is the tip of recordsBranch under the records namespace on origin at the precondition check.
	// It is empty when origin held no such branch.
	observedTip string
}

// CloneHub clones the warp and weft repositories into a new hub directory and returns the resolved geometry.
// opts.WeftURL is required; an empty opts.WarpURL is resolved from the warp binding recorded on the weft.
// Reset removes an existing hub only after every argument has been checked,
// so a refused argument leaves it untouched.
// A one-URL clone joins an origin holding the board, or seeds one holding none under opts.SingleRepo.
// The caller pushes a seeded clone with PushCloneBoard.
// Any clone or worktree-add failure removes the half-built hub;
// if removal also fails, the error names both the original failure and the residual hub path.
func CloneHub(cwd string, opts fabriclayout.CloneOptions) (CloneResult, error) {
	_, res, err := runClone(cwd, opts)
	return res, err
}

// validatedRecordedAnchor returns the anchor a marker records, once validated.
// An absolute or escaping anchor would yield a hub whose every weft commit fails.
// source names where the marker was read, for the error text.
func validatedRecordedAnchor(markerData []byte, source string) (string, error) {
	recorded, err := lymcwd.ValidateAnchorRel(strings.TrimSpace(string(markerData)))
	if err != nil {
		return "", fmt.Errorf("recorded anchor in %s %s is unusable: %w", lymcwd.AnchorFileName, source, err)
	}
	return recorded, nil
}

// checkedOutBranch returns the branch checked out at dir, born or unborn.
// role names dir in the error.
func checkedOutBranch(repo *gitrepo.Repo, dir, role string) (string, error) {
	var branch string
	var detached bool
	if refStorageIsNotFiles(dir) {
		head, err := repo.SymbolicRef("HEAD")
		branch, detached = strings.TrimPrefix(head, "refs/heads/"), err != nil
	} else {
		var err error
		if branch, detached, err = repo.HeadRef(); err != nil {
			return "", fmt.Errorf("resolve the branch of %s: %w", role, err)
		}
	}
	if detached || branch == "" {
		return "", fmt.Errorf("%s at %s is on a detached HEAD after clone; cannot derive its records branch", role, dir)
	}
	return branch, nil
}

// refStorageIsNotFiles reports whether the repository at dir keeps refs in a storage that cannot be parsed in-process.
// Any other failure to read the repository reports false.
func refStorageIsNotFiles(dir string) bool {
	_, err := dotgit.ListWorktrees(dir)
	return errors.Is(err, dotgit.ErrRefStorage)
}

// remoteBranchNames lists, sorted, the short names of the remote-tracking branches of remote in the repository at dir.
func remoteBranchNames(repo *gitrepo.Repo, dir, remote string) ([]string, error) {
	if !refStorageIsNotFiles(dir) {
		return repo.BranchNames(remote)
	}
	prefix := "refs/remotes/" + remote + "/"
	entries, err := repo.ForEachRef(prefix)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if name := strings.TrimPrefix(entry.Name, prefix); name != "HEAD" {
			names = append(names, name)
		}
	}
	return names, nil
}

// suffixWeftPrimaryBranch checks the freshly cloned weft primary at weftPath out onto the records branch of warpBranch.
// When origin already carries that branch, as on a re-clone, it is adopted as a tracking local branch:
// without the upstream, the first push would diverge permanently from an untracked fork.
// Otherwise the branch is created fresh at the current HEAD.
func suffixWeftPrimaryBranch(repo *gitrepo.Repo, weftPath, warpBranch string) error {
	suffixedBranch := fabriclayout.RecordsBranchName(warpBranch)

	// ErrRefNotFound answers "no remote suffixed branch yet"; any other error is a real failure.
	remoteRef := "refs/remotes/origin/" + suffixedBranch
	_, err := repo.RefSHA(remoteRef)
	remoteBranchExists := err == nil
	if err != nil && !errors.Is(err, gitrepo.ErrRefNotFound) {
		return fmt.Errorf("look for the records branch %q on origin: %w", suffixedBranch, err)
	}
	if remoteBranchExists {
		err = checkoutNewBranchFrom(weftPath, suffixedBranch, "origin/"+suffixedBranch)
	} else {
		err = repo.SwitchToNewBranch(suffixedBranch)
	}
	if err != nil {
		return fmt.Errorf("check out the records branch %q: %w", suffixedBranch, err)
	}

	return bornWeftPrimaryBranch(repo, suffixedBranch)
}

// bornWeftPrimaryBranch commits an empty commit onto the weft primary's suffixed branch when the clone leaves it unborn.
// On an empty weft remote `git checkout -b` on an unborn HEAD writes no ref, and nothing later fills it in,
// so every pair-creating verb forked from the hub would fail.
// A branch that already resolves is left untouched.
func bornWeftPrimaryBranch(weft *gitrepo.Repo, branch string) error {
	exists, err := weft.BranchExists(branch)
	if err != nil {
		return fmt.Errorf("verify the records branch %q: %w", branch, err)
	}
	if exists {
		return nil
	}

	if _, err := weft.CommitEmpty("fabric clone: initialise weft primary branch " + branch); err != nil {
		return fmt.Errorf("make the first commit of the records branch %q: %w", branch, err)
	}
	return nil
}

// cloneRepo clones a repository from url to dest, running in dest's parent directory.
// The error wraps git's *gitexec.GitError, whose message already carries git's stderr.
func cloneRepo(reader *snapshotReader, url, dest string) error {
	dest = filepath.Clean(dest)
	parentDir := filepath.Dir(dest)
	parentDir = filepath.Clean(parentDir)
	destName := filepath.Base(dest)

	info, err := os.Stat(parentDir)
	if err != nil {
		return fmt.Errorf("parent directory does not exist: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("parent directory does not exist: %s is not a directory", parentDir)
	}

	// Forward slashes, and dest split into parent and basename, so git resolves the target cleanly on Windows.
	gitURL := filepath.ToSlash(url)
	gitDest := filepath.ToSlash(destName)

	if err := reader.repo(parentDir).Clone(gitURL, gitDest, gitrepo.CloneQuery{}); err != nil {
		return fmt.Errorf("clone %q to %q failed: %w", url, dest, err)
	}

	return nil
}

// refuseUncheckedOutWarpClone returns an error when the freshly cloned warp worktree sits on an unborn branch.
// That happens when the remote carries branches but its HEAD names a nonexistent ref.
// git clone reports that as a success, so without this check a hub that can never work would be wired and recorded.
// An enumeration failure answers no refusal, so the check never adds a new way for a clone to fail.
func refuseUncheckedOutWarpClone(warp *gitrepo.Repo, warpWorktreePath, warpURL string) error {
	_, headErr := warp.CurrentSHA()
	headBorn := headErr == nil
	var branches []string
	if !headBorn {
		if listed, listErr := remoteBranchNames(warp, warpWorktreePath, originRemoteName); listErr == nil {
			branches = listed
		}
	}
	return fabriccore.UncheckedOutWarpCloneRefusal(headBorn, branches, warpURL)
}

// resetHub implements --reset: it removes an existing hub at hubPath, but only once it has established it is one.
// The hub name is derived and never typed, so an unconditional removal could delete any directory that shares the name.
// cwd is the parent directory the removal must stay inside.
// An absent path is a silent no-op, so --reset stays idempotent.
func resetHub(rec *Mutations, reader *snapshotReader, cwd, hubPath string, opts fabriclayout.CloneOptions) error {
	present, err := checkResetTarget(reader, cwd, hubPath, opts)
	if err != nil || !present {
		return err
	}

	req := pathRequest{
		what:      "reset hub",
		container: cwd,
		target:    hubPath,
		ownership: ownedFabricHub(),
		dirtiness: dirtinessNA("a hub holding work origin lacks is refused before this removal unless --discard-work accepts its loss, so ownership is the check that matters here"),
		force:     false,
	}
	if err := removePath(rec, req); err != nil {
		return fmt.Errorf("reset: remove hub at %s: %w", hubPath, err)
	}
	return nil
}

// checkResetTarget refuses a --reset target that exists but is not a fabric hub, or holds work origin lacks.
// opts.DiscardWork accepts the loss of that work;
// a hub a pair or an unfinished teardown uses is refused whatever opts says.
// It reports whether the target is present, and removes nothing.
func checkResetTarget(reader *snapshotReader, cwd, hubPath string, opts fabriclayout.CloneOptions) (present bool, err error) {
	info, statErr := os.Stat(hubPath)
	if os.IsNotExist(statErr) {
		return false, nil
	}
	if statErr != nil {
		return false, fmt.Errorf("reset: inspect %s: %w", hubPath, statErr)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("reset: refusing to remove %s: it is not a directory, so it is not a hub", hubPath)
	}
	if !looksLikeHub(hubPath) {
		return false, fmt.Errorf(
			"reset: refusing to remove %s: it has no %s and no %q sibling, so it is not a fabric hub — remove it yourself if that is really what you meant",
			hubPath, fabriclayout.BoltDirName, "*"+weftname.Suffix)
	}
	work, err := hubWorkOriginLacks(reader, hubPath)
	if err != nil {
		return false, fmt.Errorf("reset: what the hub at %s holds cannot be read: %w; way forward: %s", hubPath, err, moveAsideWayForward(hubPath))
	}
	lost := work.All()
	if opts.DiscardWork {
		lost = work.InUse
	}
	if len(lost) > 0 {
		return false, &destructiveRefusal{
			Check: CheckDirtiness, What: "reset hub", Target: hubPath,
			Reason: fmt.Sprintf("it holds work origin lacks: %s; way forward: %s",
				strings.Join(lost, "; "), hubWorkWayForward(cwd, hubPath, opts, work)),
		}
	}
	return true, nil
}

// hubWorkOriginLacks names the work in the hub at hubPath that a replacement would lose and origin does not hold.
// Each linked worktree but the Bolt checkout, and each unfinished teardown, puts the hub in use.
// The records store's commits include the board's branches, since the Bolt checkout is one of its worktrees;
// commits only the Bolt checkout's HEAD holds are named under that checkout.
func hubWorkOriginLacks(reader *snapshotReader, hubPath string) (fabriccore.HubWork, error) {
	linked, err := linkedWorktreeNames(hubPath)
	if err != nil {
		return fabriccore.HubWork{}, err
	}
	var work fabriccore.HubWork
	for _, name := range linked {
		if name != fabriclayout.BoltDirName {
			work.InUse = append(work.InUse, "the pair worktree "+filepath.Join(hubPath, name))
		}
	}

	pending, err := pendingTeardownRecords(reader, hubPath)
	if err != nil {
		return fabriccore.HubWork{}, err
	}
	for _, record := range pending {
		work.InUse = append(work.InUse, fmt.Sprintf("the unfinished teardown of %q (%s)", record.Slug, record.WayForward))
	}

	prime := primeNameOfHub(hubPath)
	stores := []struct {
		dir string
		// ownsRefs reports whether the store's refs are its own, so its stash and commits are read there.
		ownsRefs bool
		// written lists the paths lym itself writes in the store and git ignores.
		written             []string
		mayHoldEarlierLocks bool
	}{
		{dir: filepath.Join(hubPath, prime), ownsRefs: true, written: lymWrittenInPrime(hubPath, prime)},
		{dir: weftname.SiblingPath(hubPath, prime), ownsRefs: true, mayHoldEarlierLocks: true},
		{dir: fabriclayout.BoltDir(hubPath), written: []string{fabriclayout.BoardRenderManifestFile}, mayHoldEarlierLocks: true},
	}
	recordsDir := weftname.SiblingPath(hubPath, prime)
	discarded := originDiscardedArchiveTags(reader, hubPath, prime, recordsDir, time.Now())
	for _, store := range stores {
		var storeDiscarded []string
		if store.dir == recordsDir {
			storeDiscarded = discarded
		}
		storeWork, err := storeWorkOriginLacks(reader.repo(store.dir), store.dir, store.ownsRefs, store.written, store.mayHoldEarlierLocks, storeDiscarded)
		if err != nil {
			return fabriccore.HubWork{}, err
		}
		work.Stores = append(work.Stores, storeWork...)
	}
	return work, nil
}

// lymWrittenInPrime lists the paths lym itself writes in the prime code store and git ignores.
// The paths are relative to the store's root.
// A hub whose anchor or config cannot be read lists fewer paths, so more is named as work.
func lymWrittenInPrime(hubPath, prime string) []string {
	l, err := lymcwd.NamedWorktree(hubPath, prime)
	if err != nil {
		logger.Warn("fabricengine: read the prime's anchor; counting every ignored file as work", "hub", hubPath, "error", err)
		return nil
	}
	anchor := filepath.ToSlash(l.AnchorRel)
	var written []string
	if builder := installedWorkspaceBuilder.Load(); builder != nil {
		for _, built := range builder.Written {
			written = append(written, path.Join(anchor, built))
		}
	}
	cfg, err := LoadConfig(ConfigDirs(l))
	if err != nil {
		logger.Warn("fabricengine: load the fabric config; counting the warp exclude list's files as work", "hub", hubPath, "error", err)
		return written
	}
	for _, listed := range cfg.WarpExcludePaths() {
		written = append(written, path.Join(anchor, listed))
	}
	return written
}

// storeWorkOriginLacks names the work in the checkout at dir that origin does not hold.
// With ownsRefs that includes a stash and every ref's commits; without, only the commits its HEAD alone holds.
// With mayHoldEarlierLocks the ignored lock files earlier layouts left are no work.
// discarded names, in full, the local tags whose commits are no work, since origin's expiry discarded them.
// A dir holding no repository names nothing.
func storeWorkOriginLacks(store *gitrepo.Repo, dir string, ownsRefs bool, written []string, mayHoldEarlierLocks bool, discarded []string) ([]string, error) {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("look for the repository of %s: %w", dir, err)
	}
	var work []string
	// The untracked files are asked for by flag, since a user's status.showUntrackedFiles would hide them.
	status, err := store.Status(gitrepo.StatusQuery{Untracked: gitrepo.UntrackedNormal})
	if err != nil {
		return nil, fmt.Errorf("read the status of %s: %w", dir, err)
	}
	if len(status) > 0 {
		work = append(work, "uncommitted or untracked changes in "+dir)
	}
	ignored, err := ignoredWork(store, dir, written, mayHoldEarlierLocks)
	if err != nil {
		return nil, err
	}
	if len(ignored) > 0 {
		work = append(work, fabriccore.NamedIgnoredWork(dir, ignored))
	}
	if !ownsRefs {
		// The branches and tags are counted where the refs are owned; a detached HEAD is seen only from here.
		count, err := store.CountCommits(gitrepo.CommitQuery{
			Tips:          []string{"HEAD"},
			HideRefs:      []gitrepo.RefSet{gitrepo.LocalBranches, gitrepo.Tags, gitrepo.RemoteBranches},
			IgnoreMissing: true,
		})
		if err != nil {
			return nil, fmt.Errorf("count the commits of %s's HEAD that origin lacks: %w", dir, err)
		}
		if count != 0 {
			work = append(work, fmt.Sprintf("%d commit(s) of %s's HEAD that origin lacks", count, dir))
		}
		return work, nil
	}
	stash, err := store.ForEachRef("refs/stash")
	if err != nil {
		return nil, fmt.Errorf("look for a stash in %s: %w", dir, err)
	}
	if len(stash) > 0 {
		work = append(work, "a stash in "+dir)
	}
	count, err := countCommitsOriginLacks(store, discarded)
	if err != nil {
		return nil, fmt.Errorf("count the commits of %s that origin lacks: %w", dir, err)
	}
	if count != 0 {
		work = append(work, fmt.Sprintf("%d commit(s) of %s that origin lacks", count, dir))
	}
	return work, nil
}

// ignoredWork lists the ignored paths of the checkout at dir that may hold work, in git's order.
// A wholly ignored directory is one entry ending in a slash, replaced by its other files when it holds a written path.
// Git cannot tell a build output from a kept secret, so every ignored path counts but lym's own and links.
func ignoredWork(repo *gitrepo.Repo, dir string, written []string, mayHoldEarlierLocks bool) ([]string, error) {
	entries, err := ignoredPaths(repo, dir, true)
	if err != nil {
		return nil, err
	}
	var paths []string
	seen := map[string]bool{}
	for _, entry := range entries {
		candidates := []string{entry}
		isDirectory := strings.HasSuffix(entry, "/")
		switch {
		case isDirectory && slices.ContainsFunc(written, func(own string) bool { return strings.HasPrefix(own, entry) }):
			if candidates, err = ignoredPaths(repo, dir, false, ":(literal)"+entry); err != nil {
				return nil, err
			}
		case isDirectory && mayHoldEarlierLocks && mayHoldWork(dir, entry, written, mayHoldEarlierLocks):
			files, err := ignoredPaths(repo, dir, false, ":(literal)"+entry)
			if err != nil {
				return nil, err
			}
			holdsOther := slices.ContainsFunc(files, func(file string) bool { return !fabriccore.IsEarlierLayoutLockFile(file) })
			// An empty directory lists no file and stays named.
			if len(files) > 0 && !holdsOther {
				continue
			}
		}
		for _, candidate := range candidates {
			if !seen[candidate] && mayHoldWork(dir, candidate, written, mayHoldEarlierLocks) {
				seen[candidate] = true
				paths = append(paths, candidate)
			}
		}
	}
	return paths, nil
}

// ignoredPaths returns the ignored untracked paths of the checkout at dir that match pathspec, all when it is empty.
// With collapseDirs, a wholly ignored directory is one entry ending in a slash.
func ignoredPaths(repo *gitrepo.Repo, dir string, collapseDirs bool, pathspec ...string) ([]string, error) {
	paths, err := repo.Files(gitrepo.FileQuery{Untracked: true, Ignored: true, CollapseDirs: collapseDirs, Pathspec: pathspec})
	if err != nil {
		return nil, fmt.Errorf("list the ignored files of %s: %w", dir, err)
	}
	return paths, nil
}

// mayHoldWork reports whether the ignored path entry of the checkout at dir may hold work.
// A link holds none, nor does a path lym itself writes, among them those in written.
// With mayHoldEarlierLocks neither does a lock file an earlier layout left.
// entry is slash-separated and relative to dir, and a directory ends in a slash.
func mayHoldWork(dir, entry string, written []string, mayHoldEarlierLocks bool) bool {
	if !fabriccore.IgnoredPathIsWork(entry, written, mayHoldEarlierLocks) {
		return false
	}
	trimmed := strings.TrimSuffix(entry, "/")
	isLink, err := fslink.IsLink(filepath.Join(dir, filepath.FromSlash(trimmed)))
	return err != nil || !isLink
}

// countCommitsOriginLacks counts the commits reachable from HEAD, the branches and the tags that origin lacks.
// An origin that cannot be read holds nothing more than the tracking refs do.
// A local tag counts as pushed when origin holds a tag of the same name whose commit records the same tree.
// A rewrite of origin's history leaves such tags.
// The tags discarded names in full count as no work once origin is read.
func countCommitsOriginLacks(store *gitrepo.Repo, discarded []string) (int, error) {
	// IgnoreMissing passes over an unborn HEAD, and an advertised object this repository never fetched.
	query := gitrepo.CommitQuery{
		Tips:          []string{"HEAD"},
		TipRefs:       []gitrepo.RefSet{gitrepo.LocalBranches, gitrepo.Tags},
		HideRefs:      []gitrepo.RefSet{gitrepo.RemoteBranches},
		IgnoreMissing: true,
	}
	count, err := store.CountCommits(query)
	if err != nil || count == 0 {
		return count, err
	}
	advertised, err := store.ListRemote(originRemoteName, gitrepo.RemoteQuery{})
	if err != nil {
		return count, nil
	}
	// An annotated tag is advertised twice, and its peeled entry names the commit.
	originTags := map[string]string{}
	for _, ref := range advertised.Refs {
		// A host's pull-request refs are many and are no place the owner's work is kept.
		if !strings.HasPrefix(ref.Name, "refs/pull/") {
			query.Hide = append(query.Hide, ref.SHA)
		}
		if name, isTag := strings.CutPrefix(ref.Name, tagRefPrefix); isTag && (ref.Peeled || originTags[name] == "") {
			originTags[name] = ref.SHA
		}
	}
	tagTips, err := tagsOriginLacksByTree(store, originTags)
	if err != nil {
		return 0, err
	}
	tagTips = slices.DeleteFunc(tagTips, func(name string) bool { return slices.Contains(discarded, name) })
	query.TipRefs = []gitrepo.RefSet{gitrepo.LocalBranches}
	query.Tips = append(query.Tips, tagTips...)
	return store.CountCommits(query)
}

// tagRefPrefix opens the full name of every tag.
const tagRefPrefix = "refs/tags/"

// tagsOriginLacksByTree returns the full names of the local tags of store that origin does not hold by tree.
// Origin holds a tag by tree when it holds a tag of the same name whose commit records the same tree as the local one.
// originTags maps each tag name origin advertises to the commit it names.
// The commits of origin's differing tags that store lacks are fetched first, into FETCH_HEAD alone.
// A tag whose fetch or tree read fails is returned, so it still counts as work.
func tagsOriginLacksByTree(store *gitrepo.Repo, originTags map[string]string) ([]string, error) {
	local, err := store.ForEachRef(strings.TrimSuffix(tagRefPrefix, "/"))
	if err != nil {
		return nil, err
	}
	// commitPair holds the commits one tag name stands for, here and on origin.
	type commitPair struct{ local, origin string }
	// differing maps a local tag that origin names under another commit to the two commits.
	differing := map[string]commitPair{}
	var tips, fetch []string
	for _, ref := range local {
		// A tag of no commit holds no commit to count.
		commit, isCommit := ref.Commit()
		if !isCommit {
			continue
		}
		tips = append(tips, ref.Name)
		originCommit := originTags[strings.TrimPrefix(ref.Name, tagRefPrefix)]
		if originCommit == "" || originCommit == commit {
			continue
		}
		differing[ref.Name] = commitPair{local: commit, origin: originCommit}
		if held, err := store.HasCommit(originCommit); err != nil {
			return nil, err
		} else if !held {
			fetch = append(fetch, ref.Name)
		}
	}
	if len(fetch) > 0 {
		if _, err := store.FetchUnderHeldRemoteRefs(append([]string{"--quiet", "--no-tags", "--refmap=", originRemoteName}, fetch...)...); err != nil {
			logger.Warn("fabricengine: fetch origin's tags of the local tags it holds under another commit; counting them as work", "tags", fetch, "error", err)
		}
	}
	return slices.DeleteFunc(tips, func(name string) bool {
		pair, differs := differing[name]
		return differs && sameTree(store, pair.local, pair.origin)
	}), nil
}

// sameTree reports whether the commits a and b of store record the same tree; a commit it cannot read records none.
func sameTree(store *gitrepo.Repo, a, b string) bool {
	treeA, errA := store.CommitTree(a)
	treeB, errB := store.CommitTree(b)
	return errA == nil && errB == nil && treeA == treeB
}

// looksLikeHub reports whether hubPath carries the Bolt checkout entry or at least one weft sibling directory.
// An unreadable directory is not a hub, since recursive removal is least defensible where contents cannot be enumerated.
func looksLikeHub(hubPath string) bool {
	if _, err := os.Stat(filepath.Join(hubPath, fabriclayout.BoltDirName)); err == nil {
		return true
	}

	entries, err := os.ReadDir(hubPath)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, ok := fabriclayout.WeftWarpSlug(entry.Name()); ok {
			return true
		}
	}
	return false
}

// teardownHub removes the hub directory and returns cause, joined with the residual hub when the removal fails.
// cwd is the parent directory the removal must stay inside.
// Ownership is proved by tok, minted when this invocation created hubPath, and not by the hub pattern:
// the earliest failures come before any board or weft sibling exists, so a pattern check would refuse the half-built hub.
func teardownHub(rec *Mutations, cwd, hubPath string, tok createdToken, cause error) error {
	req := pathRequest{
		what:      "teardown hub",
		container: cwd,
		target:    hubPath,
		ownership: ownedFreshlyCreatedPath(tok),
		dirtiness: dirtinessNA("gate-created within this invocation; nothing pre-existing to lose"),
		force:     false,
	}
	if err := removePath(rec, req); err != nil {
		return residualHubError(cause, hubPath)
	}
	return cause
}

// residualHubError returns cause wrapped with the path of the hub left behind, to be removed by hand.
func residualHubError(cause error, hubPath string) error {
	return fmt.Errorf("%w; residual hub left at %s; remove it manually before retrying", cause, hubPath)
}

// initRecordsStore makes the one-repository records store at dir from the origin at url.
// The fetch and push refspecs are limited to the records namespace, so the store never fetches or holds a code ref.
// With fetch it then fetches the namespaced branches and tags.
func initRecordsStore(store *gitrepo.Repo, url, dir string, fetch bool) error {
	ns := oneRepositoryNamespace()
	remoteKey := "remote." + originRemoteName
	branches := "+" + ns.Heads + "*:refs/remotes/" + originRemoteName + "/*"
	tags := "+" + ns.Tags + "*:" + tagRefPrefix + "*"
	steps := []struct {
		command string
		run     func() error
	}{
		{"init", func() error { return store.Init(dir, gitrepo.InitQuery{}) }},
		{"remote", func() error { return store.AddRemoteWithoutTags(originRemoteName, filepath.ToSlash(url)) }},
		{"config", func() error { return store.SetConfig(remoteKey+".fetch", branches) }},
		{"config", func() error { return store.AddConfig(remoteKey+".fetch", tags) }},
		{"config", func() error { return store.SetConfig(remoteKey+".push", "refs/heads/*:"+ns.Heads+"*") }},
		{"config", func() error { return store.AddConfig(remoteKey+".push", "refs/tags/*:"+ns.Tags+"*") }},
	}

	if err := os.Mkdir(dir, 0o755); err != nil {
		return fmt.Errorf("create the records store at %s: %w", dir, err)
	}
	for _, step := range steps {
		if err := step.run(); err != nil {
			return fmt.Errorf("make the records store at %s: git %s: %w", dir, step.command, err)
		}
	}
	if !fetch {
		return nil
	}
	if _, err := store.FetchWithArgs(originRemoteName, branches, tags); err != nil {
		return fmt.Errorf("fetch the records of %s into %s: %w", url, dir, err)
	}
	return nil
}

// readJoinedBoardRecords reads the warp binding and the shortname.
// It reads them from the records store's remote-tracking ref of the board branch.
// It reports each as found only when the record is present and usable.
// url names the origin in a warning about an unusable shortname.
func readJoinedBoardRecords(records *gitrepo.Repo, url string) (warp string, warpFound bool, shortname string, shortnameFound bool, err error) {
	boardRef := "refs/remotes/" + originRemoteName + "/" + fabriclayout.OneRepositoryBoardBranch
	read := func(file string) (string, bool, error) {
		content, present, err := records.FileAt(boardRef, file)
		if err != nil {
			return "", false, fmt.Errorf("read %s on the board of %s: %w", file, url, err)
		}
		return string(content), present, nil
	}

	rawWarp, warpPresent, err := read(fabriclayout.WarpBindingFileName)
	if err != nil {
		return "", false, "", false, err
	}
	if trimmed := strings.TrimSpace(rawWarp); warpPresent && trimmed != "" {
		warp, warpFound = trimmed, true
	}
	rawShortname, shortnamePresent, err := read(fabriclayout.ShortnameFileName)
	if err != nil {
		return "", false, "", false, err
	}
	if shortnamePresent {
		shortname, shortnameFound = usableShortname(rawShortname, url)
	}
	return warp, warpFound, shortname, shortnameFound, nil
}

// PushCloneBoard pushes a clone's board to origin once its first commit is made.
// For a seeded SingleRepo clone, the push is the leased, ordered seed of origin's records namespace.
// A failed seed push has already removed the hub, or kept it while origin may still take a pushed ref;
// its error names the way forward.
func PushCloneBoard(res CloneResult, rec *Mutations) error {
	if res.seed == nil {
		return NewBolt(res.BoardDir).PushRecorded(SyncOptions{}, rec)
	}
	// Both tips are checked before the first push, so a refusal leaves origin untouched.
	if err := refuseSecretSeed(res.seed); err != nil {
		return AbandonSeededClone(res, rec, err)
	}
	return pushCloneSeed(rec, newSnapshotReader(), res.seed)
}

// AbandonSeededClone recovers from a SingleRepo clone that fails before its seed is pushed.
// For a seeded clone it removes the hub, so no hub is left to be pushed unleased,
// and returns cause with the same clone as its way forward.
// For any other clone it returns cause unchanged.
func AbandonSeededClone(res CloneResult, rec *Mutations, cause error) error {
	if res.seed == nil {
		return cause
	}
	rerun := fmt.Errorf("%w; way forward: run the same `lym fabric clone --single-repo` again", cause)
	return teardownHub(rec, res.seed.container, res.seed.hubPath, res.seed.hubTok, rerun)
}
