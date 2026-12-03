// fabric.go defines the Fabric handle, which coordinates a warp checkout with its paired weft checkout.
// Fabric keeps its two gitrepo.Repo instances unexported, so repo-specific operations stay inside this package.
// Cross-repo operations (Commit, Pull, Diff, Status) are Fabric methods.
// A single-sided operation gets a named Fabric method only when a caller outside this package needs it.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// ErrMissingPath is the error for a warp or weft path that does not exist or is not a directory.
// It names the missing path, so a caller can tell which of the two checkouts is absent.
type ErrMissingPath struct {
	Path string
}

// Error implements the error interface, naming the missing path.
func (e *ErrMissingPath) Error() string {
	return fmt.Sprintf("fabricengine: path does not exist or is not a directory: %s", e.Path)
}

// Fabric is the cross-repo coordination handle over paired warp and weft checkouts.
// Its code and records repositories are unexported, so repo-specific operations stay inside this package.
// Cross-repo operations are Fabric methods;
// a single-sided operation gets a Fabric method only when a caller outside this package needs it.
type Fabric struct {
	code    *gitrepo.Repo
	records *gitrepo.Repo

	warpPath string
	weftPath string
}

// newPaired returns a Fabric over the git checkouts at warpPath and weftPath, holding reader's handles on them.
// It checks that both paths exist as directories, returning an *ErrMissingPath naming the first missing path.
// warpPath is checked first.
// It is unexported: callers outside this package build a Fabric through Open.
func newPaired(reader *snapshotReader, warpPath, weftPath string) (*Fabric, error) {
	if err := requireDir(warpPath); err != nil {
		return nil, err
	}
	if err := requireDir(weftPath); err != nil {
		return nil, err
	}

	return &Fabric{
		code:     reader.repo(warpPath),
		records:  reader.repo(weftPath),
		warpPath: warpPath,
		weftPath: weftPath,
	}, nil
}

// requireDir returns an *ErrMissingPath naming path when path does not exist or is not a directory, and nil otherwise.
func requireDir(path string) error {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return &ErrMissingPath{Path: path}
	}
	return nil
}

// SyncOptions controls git sync behavior for weft-touching operations.
type SyncOptions struct {
	// SkipGit skips git operations on the weft side if true.
	// The warp commit and the env-gated async push still run.
	SkipGit  bool
	SkipPush bool // Skip push operations if true; affects push only.
	// BackoffSleep sleeps one delay of the push backoff between a push's retries; nil means sleep.
	BackoffSleep func(time.Duration)
	// Notifier mails a failed push's record to the hub's orch; nil mails through the process's installed notifier.
	Notifier PushNotifier
	// RunSlug names the run a failed push of these options serves, so its failed-push record lists it in Runs.
	// Empty means the push serves no run.
	RunSlug string
	// AfterRecords marks a task pair's code-side push sent once the run's own records side landed.
	// Only such a push resets a code tip that no transition of the run names, when origin's code branch is ahead.
	AfterRecords bool
	// OwedUnrecorded makes a push of an owed class return its error and write no failed-push record or notice.
	// The owed classes are transport, deferred and teardown_lock.
	// A caller that retries the push itself needs no record of them.
	// Every other class is recorded as without it.
	OwedUnrecorded bool
	// SingleAttempt makes a push that cannot reach origin fail after one transport attempt, with no backoff.
	// It serves a caller that retries on its own schedule.
	// A rejection is still retried over the push backoff.
	SingleAttempt bool
	// ceiling is the newest commit a push of one side may send, empty for the branch's tip.
	ceiling string
	// landings are the landing commits a push of a parent branch carries, which its refusal names.
	landings []string
}

// EnvSyncOptions reads FABRIC_SKIP_GIT and FABRIC_SKIP_PUSH and returns the SyncOptions they describe.
// It is the test and CI bypass gate for every weft-touching operation.
func EnvSyncOptions() SyncOptions {
	return SyncOptions{
		SkipGit:  os.Getenv("FABRIC_SKIP_GIT") == "1",
		SkipPush: os.Getenv("FABRIC_SKIP_PUSH") == "1",
	}
}

// RecordsWorktree returns the path to the weft worktree paired with l's warp worktree.
// Code outside this package uses it to find the weft sibling, so that path stays fabric-owned.
func RecordsWorktree(l *lymcwd.Location) string {
	return weftname.SiblingPath(l.HubPath, filepath.Base(l.WorktreePath()))
}

// ErrNotAWarpWorktree is returned when a Location resolves to a fabric checkout, not a warp worktree.
var ErrNotAWarpWorktree = errors.New("fabricengine: not a warp worktree")

// RequireWarpWorktree reports whether l names a legal warp worktree, returning ErrNotAWarpWorktree when it does not.
//
// lymcwd resolves coordinates from the cwd alone and cannot tell fabric's own checkouts from ordinary worktrees.
// Standing in a weft sibling, or in the Bolt checkout fabric installs at every anchor, passes the cwd gate.
// The resulting Location then drives every verb against invented geometry:
// a `<slug>-weft-weft` sibling, which cannot exist;
// a weft sibling of the Bolt checkout;
// or a hub whose warp worktrees are the weft repo's own checkouts.
// Refusing here keeps such a Location away from mutating verbs.
func RequireWarpWorktree(l *lymcwd.Location) error {
	name := filepath.Base(l.WorktreePath())

	if strings.HasSuffix(name, weftname.Suffix) {
		return fmt.Errorf("%w: %s is the records sibling of a pair, not a warp worktree; run lym from the paired warp worktree instead",
			ErrNotAWarpWorktree, l.WorktreePath())
	}
	if name == fabriclayout.BoltDirName {
		return fmt.Errorf("%w: %s is the hub's %s checkout, not a warp worktree; run lym from a warp worktree instead",
			ErrNotAWarpWorktree, l.WorktreePath(), fabriclayout.BoltDirName)
	}
	return nil
}

// RequireDrivableWorktree reports whether l names a legal warp worktree, returning ErrNotAWarpWorktree when it does not.
// A caller outside fabric uses it to refuse fabric's own checkouts without naming the fabric-owned word.
// It adds no behaviour of its own.
func RequireDrivableWorktree(l *lymcwd.Location) error {
	return RequireWarpWorktree(l)
}

// PairComplete reports whether the pair of l is complete.
// l must be the warp worktree's own resolved Location, not the hub's prime.
// A complete pair has its paired sibling worktree present and its warp junctions resolving into it.
// Its origin record must also name a parent branch, because the pair's creation writes it last, before pushing.
// A pair without it makes every later reader of the parent branch refuse.
// A SIGKILL can interrupt the creation partway through, and no rollback runs in a killed process.
// So a bare check that the warp worktree directory resolves cannot tell a finished pair from an interrupted one.
// ok is true only when every check passes; reason names the first one that did not, in fabric's own vocabulary.
// A caller outside fabric should not repeat reason verbatim in its operator-facing text.
func PairComplete(l *lymcwd.Location) (ok bool, reason string, err error) {
	siblingPath := RecordsWorktree(l)
	if _, statErr := os.Stat(siblingPath); statErr != nil {
		if os.IsNotExist(statErr) {
			return false, "the pair's other-side worktree is missing", nil
		}
		return false, "", statErr
	}
	healthy, unhealthyReason := checkJunctionHealth(l)
	if !healthy {
		return false, unhealthyReason, nil
	}
	origin, found, err := ReadOrigin(l)
	if err != nil {
		return false, "", err
	}
	if !found || origin.ParentBranch == "" {
		return false, "the pair's origin record is missing", nil
	}
	return true, "", nil
}

// OriginURL returns the URL of the warp side's configured "origin" remote.
// It is a single-sided operation that a caller outside this package needs, so it is a named method.
func (f *Fabric) OriginURL() (string, error) {
	return f.code.RemoteURL("origin")
}

// CodeDirAt returns the names of the regular files directly in dir of the code checkout's commit rev, sorted.
// dir is slash-separated and relative to the checkout's root; "" or "." names the root.
// A directory absent at rev gives an empty list and no error.
// rev is a hex commit name, such as the one HeadSHA returns.
func (f *Fabric) CodeDirAt(rev, dir string) ([]string, error) {
	names, err := f.code.FilesInDirAtRevision(rev, dir)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: list %s at %s: %w", dir, rev, err)
	}
	return names, nil
}

// ExportCodeTreeAt writes every regular file of the code checkout's commit rev under dest.
// The working tree does not affect what it writes.
// An executable file keeps its executable bit; a symbolic link and a submodule are not written.
// rev is a hex commit name, such as the one HeadSHA returns.
func (f *Fabric) ExportCodeTreeAt(rev, dest string) error {
	if err := f.code.WriteTreeAtRevision(rev, dest); err != nil {
		return fmt.Errorf("fabricengine: export the tree of %s: %w", rev, err)
	}
	return nil
}

// CodeFileAt returns rel as stored in the code checkout's commit rev, unaffected by any later change to the file.
// rel is slash-separated and relative to the checkout's root, and rev is a hex commit name.
// found is false with a nil error when rel is absent at rev.
func (f *Fabric) CodeFileAt(rev, rel string) (data []byte, found bool, err error) {
	data, err = f.code.FileAtRevision(rev, rel)
	if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("fabricengine: read %s at %s: %w", rel, rev, err)
	}
	return data, true, nil
}
