// fabric.go defines the Fabric handle, which coordinates a warp checkout with its paired weft checkout.

package fabricengine

import (
	"context"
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

// newPaired returns a Fabric over the checkouts at warpPath and weftPath.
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

// requireDir checks that path is an existing directory, and returns an *ErrMissingPath when it is not.
func requireDir(path string) error {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return &ErrMissingPath{Path: path}
	}
	return nil
}

// SyncOptions controls git sync behavior for weft-touching operations.
type SyncOptions struct {
	// SkipGit skips git operations on the weft side.
	// The warp commit and the env-gated async push still run.
	SkipGit bool
	// SkipPush skips push operations only.
	SkipPush bool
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
	OwedUnrecorded bool
	// SingleAttempt makes a push that cannot reach origin fail after one transport attempt, with no backoff.
	// A rejection is still retried over the push backoff.
	SingleAttempt bool
	// WriteLockWait is how long a rejected board push waits for the board write lock before it is deferred.
	// Zero tries once.
	WriteLockWait time.Duration
	// Context carries the network gate a pull's or push's pause admission goes through, ahead of the installed gate.
	// The remote calls of a pull and of a push go through it too.
	// A wait there that the carried gate's context ends fails that call with the context's error.
	// Its end also ends a remote call that runs, an unbounded wait for a push lock and a backoff.
	// A push it ends is owed, and writes no failed-push record or notice.
	// nil carries none.
	Context context.Context
	// ceiling is the newest commit a push of one side may send, empty for the branch's tip.
	ceiling string
	// landings are the landing commits a push of a parent branch carries, which its refusal names.
	landings []string
}

// callContext returns the context the options' network calls go out under, the background when they carry none.
func (o SyncOptions) callContext() context.Context {
	if o.Context == nil {
		return context.Background()
	}
	return o.Context
}

// waitBackoff waits out one delay of the push backoff through BackoffSleep, or for real when it is nil.
// The end of the options' context ends a real wait early.
func (o SyncOptions) waitBackoff(delay time.Duration) {
	if o.BackoffSleep != nil {
		o.BackoffSleep(delay)
		return
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-o.callContext().Done():
	}
}

// callEnded reports whether err is a call that the end of its own context stopped, which says nothing of origin.
func callEnded(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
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
func RecordsWorktree(l *lymcwd.Location) string {
	return weftname.SiblingPath(l.HubPath, filepath.Base(l.WorktreePath()))
}

// ErrNotAWarpWorktree is returned when a Location resolves to a fabric checkout, not a warp worktree.
var ErrNotAWarpWorktree = errors.New("fabricengine: not a warp worktree")

// RequireWarpWorktree returns ErrNotAWarpWorktree when l names a weft sibling or the Bolt checkout.
// A Location resolves from the cwd alone, so it can name either,
// and a mutating verb run there would act on invented geometry.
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

// RequireDrivableWorktree returns ErrNotAWarpWorktree when l does not name a legal warp worktree.
func RequireDrivableWorktree(l *lymcwd.Location) error {
	return RequireWarpWorktree(l)
}

// PairComplete reports whether the pair of l is complete.
// l must be the warp worktree's own resolved Location, not the hub's prime.
// A complete pair has three things:
// its sibling worktree present, its junctions resolving into it, and an origin record naming a parent branch.
// The record tells a finished pair from one whose creation was interrupted, such as by a SIGKILL.
// When ok is false with a nil err, reason names the first of the three that does not hold, in fabric's own vocabulary.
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
func (f *Fabric) OriginURL() (string, error) {
	return f.code.RemoteURL("origin")
}

// CodeDirAt returns the names of the regular files directly in dir of the code checkout's commit rev, sorted.
// dir is slash-separated and relative to the checkout's root; "" or "." names the root.
// A directory absent at rev gives an empty list and no error.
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
func (f *Fabric) ExportCodeTreeAt(rev, dest string) error {
	if err := f.code.WriteTreeAtRevision(rev, dest); err != nil {
		return fmt.Errorf("fabricengine: export the tree of %s: %w", rev, err)
	}
	return nil
}

// CodeFileAt returns rel as stored in the code checkout's commit rev, unaffected by any later change to the file.
// rel is slash-separated and relative to the checkout's root.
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
