// clone.go implements CloneHub, the clone orchestration that tears the hub down when any step fails.
// It also holds the refusal of a hub a killed clone left without its Bolt checkout, which names the re-clone.
//
// After the weft clone succeeds, the weft primary is checked out onto a "-weft"-suffixed branch.
// For the default branch "main", that branch is "main-weft".
// Every fabric-managed weft branch carries that suffix, so weft:main is never claimed directly.
// The suffixed branch is adopted from origin/<branch>-weft when the remote has one, and created fresh otherwise.
// The default branch itself stays, unclaimed.
//
// Against an empty weft remote, the fresh branch is unborn, because git checkout -b writes no ref on an unborn HEAD.
// bornWeftPrimaryBranch therefore commits an initial empty commit onto it.
// Without that commit, the weft primary would name a branch that does not exist,
// and every pair-creating verb forked from the hub would fail.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// staleFabricAnchorName is the pre-rename lym-anchor marker filename, aliased from lymcwd.StaleAnchorFileName.
// CloneHub looks for it only to refuse a hub that carries it, rather than silently re-anchoring at the wrong subpath.
// The refusal applies only when the prime's weft root carries no marker.
const staleFabricAnchorName = lymcwd.StaleAnchorFileName

// movedHubSuffix is appended to a hub's path to name the directory the printed way forward moves it to.
const movedHubSuffix = ".old"

// DiscardWorkFlag is the clone flag that lets --reset remove a hub whose stores hold work origin lacks.
const DiscardWorkFlag = fabriccore.CloneDiscardWorkFlag

// hubWorkWayForward spells the way forward of a refused clone into the hub at hubPath, which holds work.
func hubWorkWayForward(cwd, hubPath string, opts fabriclayout.CloneOptions, work fabriccore.HubWork) string {
	return fabriccore.HubWorkWayForward(cwd, moveAsideWayForward(hubPath), opts, work)
}

// hubCloneCompleted reports whether the hub at hubPath holds what a clone makes after its two repositories:
// the Bolt checkout and a committed anchor marker in the prime's records store.
// Neither is scratch a cleanup of a finished hub removes.
// A probe that fails reports false.
// The records store is read through reader.
func hubCloneCompleted(reader *snapshotReader, hubPath string) bool {
	if _, err := os.Lstat(filepath.Join(fabriclayout.BoltDir(hubPath), ".git")); err != nil {
		return false
	}
	marked, err := reader.repo(weftname.SiblingPath(hubPath, primeNameOfHub(hubPath))).TreeHasPath("HEAD", lymcwd.AnchorFileName)
	return err == nil && marked
}

// primeNameOfHub returns the name of the prime code store of the hub at hubPath, which the hub is named after.
func primeNameOfHub(hubPath string) string {
	return strings.TrimSuffix(filepath.Base(hubPath), fabriclayout.HubSuffix)
}

// linkedWorktreeNames lists the entries of the hub at hubPath that are linked worktrees, in name order.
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

// moveAsideWayForward spells the move of the hub at hubPath out of a clone's way.
// A moved hub's worktree links hold the old absolute paths, so the command repairs them in each store.
// A hub that cannot be listed is moved with no repair.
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

// RefuseHubWithoutBolt refuses the hub of l when its Bolt checkout holds no repository.
// A clone killed after it made the records store and before the Bolt checkout leaves such a hub,
// and every pull or write of the board fails on it with a raw git error.
// The refusal names the clone that replaces the hub: its own origin URLs, re-cloned into its parent with --reset.
// A one-repository hub's clone takes the code store's URL alone.
// Its refusal names the join, for an origin that holds the hub's board, and the seed, for an origin that holds none.
// A records store whose layout is lost is named as a one-repository hub.
// A hub whose stores hold work origin lacks, and that nothing uses, is named with the clone that discards that work;
// the refusal names the work and the move that keeps it.
// A hub in use is refused that clone, so the refusal also names what uses it and the ways past that.
// Any failure to read the layout or the hub's work is carried on the refusal.
// A URL that cannot be read is named by a placeholder, and so is the seed's shortname.
func RefuseHubWithoutBolt(l *lymcwd.Location) error {
	boltDir := fabriclayout.BoltDir(l.HubPath)
	if _, err := os.Lstat(filepath.Join(boltDir, ".git")); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("fabricengine: look for the repository of the %s checkout at %s: %w", fabriclayout.BoltDirName, boltDir, err)
	}

	reader := newSnapshotReader(l.HubPath, nil)
	codeURL := "<code-url>"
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

	work, workErr := hubWorkOriginLacks(reader, l.HubPath)
	discardsWork := workErr == nil && len(work.InUse) == 0 && len(work.Stores) > 0
	parent := filepath.Dir(l.HubPath)
	resetClone := func(opts fabriclayout.CloneOptions) string {
		opts.DiscardWork = discardsWork
		return "`" + fabriccore.CloneResetCommand(parent, opts) + "`"
	}
	replacement := resetClone(fabriclayout.CloneOptions{WeftURL: recordsURL, WarpURL: codeURL})
	if oneRepository {
		join := resetClone(fabriclayout.CloneOptions{WeftURL: codeURL})
		seed := resetClone(fabriclayout.CloneOptions{SingleRepo: true, Shortname: "<shortname>", WeftURL: codeURL})
		replacement = fmt.Sprintf("%s when origin holds the hub's board, or %s when it holds none", join, seed)
	}
	refusal := fmt.Sprintf("the hub at %s has no repository at its %s checkout %s, as a clone that stopped before making it leaves; "+
		"way forward: replace the hub with %s",
		l.HubPath, fabriclayout.BoltDirName, boltDir, replacement)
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

// CloneResult carries the geometry that CloneHub returns once the clone, board worktree and anchor are set up.
// It holds only git and geometry values.
// The CLI layer drives config materialization, the weft:main commit and junction wiring from these fields.
// Those steps go through internal/configsync, which fabricengine cannot import without an import cycle.
// It embeds MutationRecord, which records the mutations made during the call.
type CloneResult struct {
	fabriclayout.MutationRecord
	HubPath  string // HubPath is the created <name>-LYMHUB container directory.
	Anchor   string // Anchor is the resolved lym-anchor subpath (e.g. "backend" or ".").
	BoardDir string // BoardDir is the package-level BoltDir(HubPath) result, the weft:main checkout.
	WeftBase string // WeftBase is the weft-side directory paired with PrimeCwd.
	PrimeCwd string // PrimeCwd is the resolved prime warp worktree path at Anchor.
	// WarpURL is the effective warp URL actually cloned, whether supplied in opts or derived from
	// the recorded binding.
	WarpURL string
	// WarpBindingRecorded is true only when this clone wrote the .lym-warp record (a fresh binding,
	// including the clone-time backfill of a pre-binding hub).
	WarpBindingRecorded bool
	// Shortname is the effective repo shortname, empty when the weft is bound but has no shortname.
	Shortname string
	// ShortnameRecorded is true only when this clone wrote the .lym-shortname record.
	ShortnameRecorded bool
	// Warning is non-empty when the clone succeeded but left something the operator must do.
	Warning string
	// SeamWarning is the warning text of a failed worktree event for the prime, naming the render verb that repairs it.
	// CloneHub leaves it empty; the wiring that follows the clone fires the event and sets it.
	// A clone that fails after the event returns no result, so the warning then travels in the error.
	SeamWarning string
	// seed is set only by a SingleRepo clone.
	// It marks the result for PushCloneBoard and AbandonSeededClone, so no caller reads the layout.
	seed *cloneSeed
}

// cloneSeed holds what a SingleRepo clone's seed push and the teardown of a failed one need.
type cloneSeed struct {
	// container is the directory the hub was created in, and hubPath the hub directory.
	container string
	hubPath   string
	// hubTok proves this clone created hubPath.
	hubTok createdToken
	// recordsPath is the records store, and boardDir the board worktree of it.
	recordsPath string
	boardDir    string
	// recordsBranch is the prime's records branch.
	recordsBranch string
	// observedTip is the tip of recordsBranch under the records namespace on origin at the precondition check.
	// It is empty when origin held no such branch.
	observedTip string
}

// CloneHub clones the warp and weft repositories into a new hub directory and returns the resolved geometry.
// It checks out the weft primary's pairing branch and materializes the board worktree.
// It resolves the lym-anchor subpath and records the warp binding when it is new.
// It does not materialize config or wire junctions.
// The CLI layer does that from the returned CloneResult.
// Those steps import internal/configsync, which fabricengine cannot import.
//
// opts.WeftURL is required.
// opts.WarpURL is optional; when empty, it is resolved from the warp binding recorded on the weft candidate.
//
// When opts.WarpURL is set, the hub name is known without the network.
// The hub-exists check, and under Reset the check that the target is a hub, run before the weft probe.
// When it is empty, the weft probe runs first, because the recorded binding supplies the warp URL and so the hub name.
// Either way, Reset removes an existing hub only after the probe has checked the warp binding.
// The probe also checks the shortname and the old-order guard.
// It checks an explicit subpath against staged clones of both remotes.
// A refused argument therefore leaves the existing hub untouched.
//
// A one-URL clone first reads origin's layout with one ls-remote.
// That read comes before the hub-exists check, --reset and anything created.
// Unless the layout refuses the origin, the URL is the code repository of a one-repository hub:
// an origin holding the board is joined, and one holding none is seeded under opts.SingleRepo.
// The records store of such a hub is a git init of its own, fetching only the records namespace.
// A seeded clone sets CloneResult's seed mark, and PushCloneBoard then pushes it.
//
// Any clone or worktree-add failure tears the half-built hub down, which removes the entire hub directory.
// If removal also fails, the error names both the original failure and the residual hub path.
//
// A cwd that is not an existing directory is refused by name before any git runs.
func CloneHub(cwd string, opts fabriclayout.CloneOptions) (CloneResult, error) {
	_, res, err := runClone(cwd, opts)
	return res, err
}

// validatedRecordedAnchor returns the anchor a marker records, once validated.
// source names where the marker was read, for the error text.
// The recorded value is not trusted: adopting an absolute or escaping anchor yields a hub whose every weft commit fails.
func validatedRecordedAnchor(markerData []byte, source string) (string, error) {
	recorded, err := lymcwd.ValidateAnchorRel(strings.TrimSpace(string(markerData)))
	if err != nil {
		return "", fmt.Errorf("recorded anchor in %s %s is unusable: %w", lymcwd.AnchorFileName, source, err)
	}
	return recorded, nil
}

// checkedOutBranch returns the branch checked out at dir, born or unborn.
// The role argument names dir in the error.
// It refuses a detached HEAD, which names no branch to pair with.
// A repository whose ref storage is not files is read through git, and any other in process.
// repo is the handle on dir.
func checkedOutBranch(repo *gitrepo.Repo, dir, role string) (string, error) {
	var branch string
	var detached bool
	if refStorageIsNotFiles(dir) {
		head, err := repo.SymbolicRef("HEAD")
		branch, detached = strings.TrimPrefix(head, "refs/heads/"), err != nil
	} else {
		var err error
		if branch, detached, err = repo.HeadRef(); err != nil {
			return "", fmt.Errorf("resolve %s branch: %w", role, err)
		}
	}
	if detached || branch == "" {
		return "", fmt.Errorf("%s at %s is on a detached HEAD after clone; cannot derive its weft branch", role, dir)
	}
	return branch, nil
}

// refStorageIsNotFiles reports whether the repository at dir keeps its refs in a non-files storage.
// The in-process reads cannot parse such storage.
// Any other failure to read the repository reports false, and the in-process read then reports it.
func refStorageIsNotFiles(dir string) bool {
	_, err := dotgit.ListWorktrees(dir)
	return errors.Is(err, dotgit.ErrRefStorage)
}

// remoteBranchNames lists, sorted, the short names of the remote-tracking branches of remote in the repository at dir.
// A repository whose ref storage is not files is read through git, and any other in process.
// repo is the handle on dir.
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

// suffixWeftPrimaryBranch checks the freshly cloned weft primary at weftPath out onto RecordsBranchName(warpBranch).
// On a re-clone of a hub with synced weft history, origin already carries the branch;
// it is adopted as a tracking local branch.
// The fresh hub inherits the accumulated weft state, including its _lym content.
// Its first push rebase-recovers through the configured upstream;
// without that upstream, it would diverge permanently from an untracked fork.
// Only when origin has no such branch yet is it created fresh at the current HEAD.
// It returns an error if any git call fails.
// repo is the handle on weftPath.
func suffixWeftPrimaryBranch(repo *gitrepo.Repo, weftPath, warpBranch string) error {
	suffixedBranch := fabriclayout.RecordsBranchName(warpBranch)

	// Adopt path: origin already carries the suffixed branch, as on a re-clone of a hub with existing weft history.
	// Starting the local branch from origin/<suffixed> checks out that history.
	// It sets the upstream, as git's default branch.autoSetupMerge does for a remote-tracking start point.
	// The create path below leaves the upstream to the first push.
	// ErrRefNotFound answers "no remote suffixed branch yet"; any other error is a real failure.
	remoteRef := "refs/remotes/origin/" + suffixedBranch
	_, err := repo.RefSHA(remoteRef)
	remoteBranchExists := err == nil
	if err != nil && !errors.Is(err, gitrepo.ErrRefNotFound) {
		return fmt.Errorf("check for remote weft primary branch: %w", err)
	}
	if remoteBranchExists {
		err = checkoutNewBranchFrom(weftPath, suffixedBranch, "origin/"+suffixedBranch)
	} else {
		err = repo.SwitchToNewBranch(suffixedBranch)
	}
	if err != nil {
		return fmt.Errorf("checkout -b %q in weft primary: %w", suffixedBranch, err)
	}

	return bornWeftPrimaryBranch(repo, suffixedBranch)
}

// bornWeftPrimaryBranch gives the weft primary's suffixed branch a real commit when the clone leaves it UNBORN.
// So refs/heads/<suffixed> resolves by the time the clone returns.
//
// On a genuinely empty weft remote, the first-ever setup path leaves HEAD unborn.
// `git checkout -b <branch>` on an unborn HEAD succeeds but creates another unborn branch, and no ref is written.
// Nothing later fills it in either:
// the clone-time commit the CLI lands through Bolt goes to the Bolt checkout's own unsuffixed branch.
// Left that way, the hub's weft primary sits on a branch that does not exist, and forking a new pair from it fails.
//
// A branch that already resolves is left untouched, so a clone of a non-empty remote is unaffected.
// weft is the handle on the weft primary.
func bornWeftPrimaryBranch(weft *gitrepo.Repo, branch string) error {
	// A missing branch is an answer, the still-unborn case this function exists to fix; a failed read is an error.
	exists, err := weft.BranchExists(branch)
	if err != nil {
		return fmt.Errorf("verify weft primary branch %q: %w", branch, err)
	}
	if exists {
		return nil
	}

	if _, err := weft.CommitEmpty("fabric clone: initialise weft primary branch " + branch); err != nil {
		return fmt.Errorf("initialise unborn weft primary branch %q: %w", branch, err)
	}
	return nil
}

// cloneRepo clones a repository from url to dest.
//
// The clone runs in the parent directory of dest and names the basename of dest as its destination.
// Paths are cleaned and normalized.
// A non-zero git exit at a clone is always a failure, not an answer, so there is nothing to recover with errors.As.
// The error wraps git's *gitexec.GitError, whose message already carries git's stderr.
// The clone runs through reader's handle on the parent directory.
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

	// Convert paths to forward slashes for git compatibility on Windows.
	// dest is split into parent and basename so git resolves the target cleanly on Windows.
	gitURL := filepath.ToSlash(url)
	gitDest := filepath.ToSlash(destName)

	if err := reader.repo(parentDir).Clone(gitURL, gitDest, gitrepo.CloneQuery{}); err != nil {
		return fmt.Errorf("clone %q to %q failed: %w", url, dest, err)
	}

	return nil
}

// refuseUncheckedOutWarpClone returns an error when the freshly cloned warp worktree sits on an unborn branch.
// That is the case when the remote carries branches but its HEAD names a nonexistent ref.
//
// git clone treats such a remote as a success.
// It warns on stderr, exits 0, and leaves a worktree with no files on a branch that has no commits.
// Without this check the caller would wire every junction and record the anchor and binding.
// It would then report success for a hub that can never work.
//
// The branches are listed only when HEAD is unborn.
// An enumeration failure answers no refusal, so the check never adds a new way for a clone to fail.
// warp is the handle on warpWorktreePath.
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

// resetHub implements --reset: it removes an existing hub at hubPath, but only once it has
// established that hubPath is one.
//
// The hub name is derived, never typed: from the warp URL in the two-argument form, and from the
// warp URL recorded in the weft's own `.lym-warp` binding in the one-argument form.
// In that form the operator never sees the name of the directory being deleted.
// A derived name says nothing about the directory it points at.
// An unconditional removal on that path could delete any directory that merely shares the name, user content and all.
//
// cwd is the parent directory the removal must stay inside.
// No location is resolved this early, so cwd is the only containment anchor available.
//
// The hub predicate is structural and cheap.
// A fabric hub always holds the Bolt checkout and at least one `*-weft` sibling.
// Either is enough.
// A hub whose Bolt checkout was hand-deleted is still recognisably a hub.
// So is one whose board is not yet materialised mid-clone.
// An absent path is a silent no-op, so --reset stays idempotent.
// rec records the mutations of the enclosing clone and is passed through to removePath.
// opts is the clone's, and its DiscardWork accepts the loss of the work the hub's stores hold.
// The hub's stores are read through reader.
func resetHub(rec *Mutations, reader *snapshotReader, cwd, hubPath string, opts fabriclayout.CloneOptions) error {
	present, err := checkResetTarget(reader, cwd, hubPath, opts)
	if err != nil || !present {
		return err
	}

	req := pathRequest{
		what:      "reset hub",
		container: cwd,
		target:    hubPath,
		slug:      nil,
		ownership: ownedFabricHub(),
		dirtiness: dirtinessNA("a hub holding work origin lacks is refused before this removal unless --discard-work accepts its loss, so ownership is the check that matters here"),
		force:     false,
	}
	if err := removePath(rec, req); err != nil {
		return fmt.Errorf("reset: remove hub at %s: %w", hubPath, err)
	}
	return nil
}

// checkResetTarget refuses a --reset target that exists but is not a fabric hub.
// It also refuses a hub holding work origin lacks, naming that work and the ways to keep or discard it.
// opts.DiscardWork accepts the loss of the work the hub's stores hold;
// a hub a pair or an unfinished teardown uses is refused whatever opts says.
// cwd and opts spell the clone a refusal names.
// It reports whether the target is present.
// It removes nothing.
// It reads a store's origin only when the store holds a commit no remote-tracking ref holds.
// The hub is removed only once every argument has been checked against the remotes.
// The hub's stores are read through reader.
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
// Each linked worktree but the Bolt checkout is a pair's side, and puts the hub in use.
// So does each unfinished teardown, a running one included, whose tip this machine's tag alone may hold.
// The work its stores hold is read from the prime code store, the prime's records store and the Bolt checkout:
// in each, uncommitted or untracked changes and ignored files lym did not write;
// in the records store and the Bolt checkout, the lock files earlier layouts left are no work;
// in the code store and the records store, a stash and commits origin lacks.
// The records store's commits include the board's branches, since the Bolt checkout is one of its worktrees;
// commits only the Bolt checkout's HEAD holds are read there.
// A store with no repository names nothing.
// The stores are read through reader.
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
		written []string
		// mayHoldEarlierLocks reports whether an earlier layout left ignored lock files in the store.
		mayHoldEarlierLocks bool
	}{
		{dir: filepath.Join(hubPath, prime), ownsRefs: true, written: lymWrittenInPrime(hubPath, prime)},
		{dir: weftname.SiblingPath(hubPath, prime), ownsRefs: true, mayHoldEarlierLocks: true},
		{dir: fabriclayout.BoltDir(hubPath), written: []string{fabriclayout.BoardRenderManifestFile}, mayHoldEarlierLocks: true},
	}
	for _, store := range stores {
		storeWork, err := storeWorkOriginLacks(reader.repo(store.dir), store.dir, store.ownsRefs, store.written, store.mayHoldEarlierLocks)
		if err != nil {
			return fabriccore.HubWork{}, err
		}
		work.Stores = append(work.Stores, storeWork...)
	}
	return work, nil
}

// lymWrittenInPrime lists the paths lym itself writes in the prime code store and git ignores.
// They are the paths the installed workspace builder names and the fabric config's warp exclude list.
// Each is under the anchor and relative to the store's root.
// A hub whose anchor or config cannot be read, as a stopped clone leaves, lists fewer paths, so more is named as work.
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

// storeWorkOriginLacks names the work in the checkout at dir that origin does not hold:
// uncommitted or untracked changes, ignored files but the written ones, and commits origin lacks.
// With ownsRefs those are a stash and every ref's commits; without, only the commits its HEAD alone holds.
// With mayHoldEarlierLocks the ignored lock files earlier layouts left are no work.
// A dir holding no repository names nothing.
// store is the handle on dir.
func storeWorkOriginLacks(store *gitrepo.Repo, dir string, ownsRefs bool, written []string, mayHoldEarlierLocks bool) ([]string, error) {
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
	count, err := countCommitsOriginLacks(store)
	if err != nil {
		return nil, fmt.Errorf("count the commits of %s that origin lacks: %w", dir, err)
	}
	if count != 0 {
		work = append(work, fmt.Sprintf("%d commit(s) of %s that origin lacks", count, dir))
	}
	return work, nil
}

// ignoredWork lists the ignored paths of the checkout at dir that may hold work, in git's order.
// A wholly ignored directory is one entry ending in a slash.
// One that holds a written path is replaced by its other files.
// Git cannot tell a build output from a kept secret, so every ignored path counts but lym's own.
// lym's own are the written paths and the never-tracked cache and records lock directories.
// A link is left out too, since its content lives at its target.
// With mayHoldEarlierLocks, so are the lock files earlier layouts left and a directory holding no other file.
// repo is the handle on dir.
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

// ignoredPaths returns the ignored untracked paths of the checkout at dir that match pathspec.
// An empty pathspec matches all of them.
// With collapseDirs, a wholly ignored directory is one entry ending in a slash.
// repo is the handle on dir.
func ignoredPaths(repo *gitrepo.Repo, dir string, collapseDirs bool, pathspec ...string) ([]string, error) {
	paths, err := repo.Files(gitrepo.FileQuery{Untracked: true, Ignored: true, CollapseDirs: collapseDirs, Pathspec: pathspec})
	if err != nil {
		return nil, fmt.Errorf("list the ignored files of %s: %w", dir, err)
	}
	return paths, nil
}

// mayHoldWork reports whether the ignored path entry of the checkout at dir may hold work:
// its name does not make it lym's own, and it is no link.
func mayHoldWork(dir, entry string, written []string, mayHoldEarlierLocks bool) bool {
	if !fabriccore.IgnoredPathIsWork(entry, written, mayHoldEarlierLocks) {
		return false
	}
	trimmed := strings.TrimSuffix(entry, "/")
	isLink, err := fslink.IsLink(filepath.Join(dir, filepath.FromSlash(trimmed)))
	return err != nil || !isLink
}

// countCommitsOriginLacks counts the commits of the repository store that origin lacks.
// It counts from HEAD, the branches and the tags.
// A local tag is no proof that origin holds its commit, and a remote-tracking ref covers no tag.
// So when the tracking refs leave a commit over, origin is asked what it advertises, and that counts as held too.
// An origin that cannot be read holds nothing more than the tracking refs do.
func countCommitsOriginLacks(store *gitrepo.Repo) (int, error) {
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
	for _, ref := range advertised.Refs {
		// A host's pull-request refs are many and are no place the owner's work is kept.
		if !strings.HasPrefix(ref.Name, "refs/pull/") {
			query.Hide = append(query.Hide, ref.SHA)
		}
	}
	return store.CountCommits(query)
}

// looksLikeHub reports whether hubPath carries the structural marks of a fabric hub:
// the Bolt checkout entry, or at least one weft sibling directory.
// An unreadable directory is not reported as a hub.
// That is the conservative direction: recursive removal is least defensible where contents cannot be enumerated.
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

// teardownHub removes the hub directory and returns an error combining the cause with
// information about the failed removal (if applicable).
//
// cwd is the parent directory the removal must stay inside.
// tok is the createdToken minted when this invocation created hubPath.
// Ownership is proved by tok, not by the hub pattern.
// The earliest failures come right after the warp clone, before any board or weft sibling exists,
// so a pattern check would refuse exactly the half-built hub this teardown exists to remove.
// A token is stronger evidence than a name pattern, which a derived name can satisfy by accident.
//
// If removePath succeeds, teardownHub returns cause unchanged.
// If removePath fails, whether on an operational failure or a refusal, teardownHub returns an error.
// That error combines cause with a message about the residual hub.
// rec records the mutations of the enclosing clone and is passed through to removePath.
func teardownHub(rec *Mutations, cwd, hubPath string, tok createdToken, cause error) error {
	req := pathRequest{
		what:      "teardown hub",
		container: cwd,
		target:    hubPath,
		slug:      nil,
		ownership: ownedFreshlyCreatedPath(tok),
		dirtiness: dirtinessNA("gate-created within this invocation; nothing pre-existing to lose"),
		force:     false,
	}
	if err := removePath(rec, req); err != nil {
		return residualHubError(cause, hubPath)
	}
	return cause
}

// residualHubError returns cause with the half-built hub at hubPath, which a teardown could not remove, named beside it.
func residualHubError(cause error, hubPath string) error {
	return fmt.Errorf("%w; residual hub left at %s; remove it manually before retrying", cause, hubPath)
}

// initRecordsStore makes the one-repository records store at dir from the origin at url.
// It runs git init and adds origin with tag auto-following off.
// Before any fetch it replaces the fetch refspecs with the records namespace's branches and tags.
// It also sets the push refspecs, so the store never fetches or holds a code ref.
// With fetch it then fetches the namespaced branches and tags under the remote-refs lock.
// store is the handle on dir.
func initRecordsStore(store *gitrepo.Repo, url, dir string, fetch bool) error {
	ns := oneRepositoryNamespace()
	remoteKey := "remote." + originRemoteName
	steps := []struct {
		command string
		run     func() error
	}{
		{"init", func() error { return store.Init(dir, gitrepo.InitQuery{}) }},
		{"remote", func() error { return store.AddRemoteWithoutTags(originRemoteName, filepath.ToSlash(url)) }},
		{"config", func() error {
			return store.SetConfig(remoteKey+".fetch", "+"+ns.Heads+"*:refs/remotes/"+originRemoteName+"/*")
		}},
		{"config", func() error { return store.AddConfig(remoteKey+".fetch", "+"+ns.Tags+"*:refs/tags/*") }},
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
	if err := store.Fetch(); err != nil {
		return fmt.Errorf("fetch the records of %s into %s: %w", url, dir, err)
	}
	return nil
}

// readJoinedBoardRecords reads the warp binding and the shortname a joined clone's board holds at origin's board tip.
// It reads them from the records store's remote-tracking ref of the board branch.
// It reports each as found only when the record is present and usable.
// url names the origin in a warning about an unusable shortname.
// records is the handle on the records store.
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
// A two-repository clone and a join push it as any board is pushed.
// A SingleRepo clone's result carries the seed mark.
// Its push is the leased, ordered seed of origin's records namespace.
// A failed seed push has already removed the hub, or kept it while origin may still take a pushed ref.
// Its error names the way forward.
func PushCloneBoard(res CloneResult, rec *Mutations) error {
	if res.seed == nil {
		return NewBolt(res.BoardDir).PushRecorded(SyncOptions{}, rec)
	}
	return pushCloneSeed(rec, newSnapshotReader(res.HubPath, nil), res.seed)
}

// AbandonSeededClone is the recovery for a SingleRepo clone that fails after CloneHub and before PushCloneBoard.
// With the seed mark it removes the hub, so no hub is left for a reconcile to push unleased.
// It returns cause with the same clone as its way forward; origin holds nothing of the seed at that point.
// Without the mark it returns cause unchanged.
func AbandonSeededClone(res CloneResult, rec *Mutations, cause error) error {
	if res.seed == nil {
		return cause
	}
	rerun := fmt.Errorf("%w; way forward: run the same `lym fabric clone --single-repo` again", cause)
	return teardownHub(rec, res.seed.container, res.seed.hubPath, res.seed.hubTok, rerun)
}
