// primeeffects.go holds the effects on the prime of a step that brings it level with origin and runs a command in it.
// It reads the prime's branch, HEAD and uncommitted paths, and whether origin holds its tip.
// It pulls the prime, asks for its push, takes the hub's locks and builds the command's environment.

package battencli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedtransient"
)

// PrimeBranch returns the branch the prime is on.
func PrimeBranch(prime *lymcwd.Location) (string, error) {
	fab, err := fabricengine.Open(prime)
	if err != nil {
		return "", err
	}
	return fab.CurrentBranch()
}

// PrimeHead returns the full SHA of the prime's HEAD.
func PrimeHead(prime *lymcwd.Location) (string, error) {
	fab, err := fabricengine.Open(prime)
	if err != nil {
		return "", err
	}
	return fab.HeadSHA()
}

// PrimeDirty returns the uncommitted tracked paths under the prime's code worktree.
// The records side is left out: its run records change under every batten, and a pull treats its stop as non-fatal.
func PrimeDirty(prime *lymcwd.Location) ([]string, error) {
	fab, err := fabricengine.Open(prime)
	if err != nil {
		return nil, err
	}
	paths, err := fab.DirtyPaths()
	if err != nil {
		return nil, err
	}
	codeRoot := prime.WorktreePath() + string(filepath.Separator)
	return slices.DeleteFunc(paths, func(path string) bool { return !strings.HasPrefix(path, codeRoot) }), nil
}

// PullPrime pulls the prime for the entry slug, with its network calls under ctx.
// A nil error with a non-empty recordsStop means only the records side did not pull.
// An error of the git transport is marked transient.
func PullPrime(ctx context.Context, prime *lymcwd.Location, slug string) (recordsStop string, err error) {
	fab, err := fabricengine.Open(prime)
	if err != nil {
		return "", err
	}
	options := fabricengine.EnvSyncOptions()
	options.Context = ctx
	res, err := fab.Pull(options)
	logger.Info("battencli: prime pull", "slug", slug, "mutations", res.Mutated())
	recordsStop, pullErr := pullStopOutcome(err)
	if shedtransient.Class(pullErr) == shedengine.TransientGitTransport {
		pullErr = shedengine.MarkTransient(shedengine.TransientGitTransport, pullErr)
	}
	return recordsStop, pullErr
}

// PrimeTipOnOrigin reports whether origin's branch holds the prime's HEAD.
// It reads held with git or pushes off, since nothing then pushes the tip.
func PrimeTipOnOrigin(prime *lymcwd.Location, branch string) (bool, error) {
	if options := fabricengine.EnvSyncOptions(); options.SkipGit || options.SkipPush {
		return true, nil
	}
	fab, err := fabricengine.Open(prime)
	if err != nil {
		return false, err
	}
	return fab.HeadOnOrigin(branch)
}

// PushPrimeTip asks the pusher of the prime's landings to push at once, and starts it when none runs.
func PushPrimeTip(prime *lymcwd.Location) error {
	err := pushledger.Update(prime.HubPath, pushledger.LandingKey, func(entry pushledger.Entry, _ bool) (pushledger.Entry, bool, error) {
		entry.PushNow = true
		return entry, true, nil
	})
	if err != nil {
		return fmt.Errorf("battencli: mark the push of the landed tip: %w", err)
	}
	target := runpusher.LandingTarget(prime)
	runpusher.RestartPusher(func() (bool, error) { return runpusher.Start(target) }, prime.WorktreePath()+" landing")
	return nil
}

// HubLock returns the advisory lock at lockPath, whose directory an attempt creates.
func HubLock(lockPath string) battenshed.PrimeLock {
	return battenshed.PrimeLock{Path: lockPath, Holder: holderNoteOf(lockPath), Acquire: tryWriteLock(lockPath, func(*lock.FileLock) {})}
}

// HubLandLock returns the land lock of the hub of l, marked as lasting once taken.
// A landing and an action's script run keep it through a command that may run for many minutes.
func HubLandLock(l *lymcwd.Location) battenshed.PrimeLock {
	lockPath := LandLock(l)
	return battenshed.PrimeLock{Path: lockPath, Holder: holderNoteOf(lockPath), Acquire: tryWriteLock(lockPath, (*lock.FileLock).MarkLasting)}
}

// holderNoteOf returns the closure that names the holder of the lock at lockPath.
func holderNoteOf(lockPath string) func() string {
	return func() string { return lock.HolderNote(lockPath) }
}

// tryWriteLock returns the closure that takes the write lock at lockPath without blocking, creating its directory.
// It hands a lock it took to taken before it answers.
// It answers a nil release and false for a lock held elsewhere.
func tryWriteLock(lockPath string, taken func(*lock.FileLock)) func() (release func() error, ok bool, err error) {
	return func() (func() error, bool, error) {
		if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
			return nil, false, err
		}
		fl, acquired, err := lock.TryAcquireWriteLock(lockPath)
		if err != nil {
			return nil, false, err
		}
		if !acquired {
			return nil, false, nil
		}
		taken(fl)
		return fl.Release, true, nil
	}
}

// pullStopOutcome splits a pull's error into its two outcomes.
// An err that is exactly a records-side stop is a records side that did not pull:
// its message comes back as recordsStop with a nil pullErr.
// Any other error comes back as pullErr, one joining a code-side failure to a records-side stop included.
func pullStopOutcome(err error) (recordsStop string, pullErr error) {
	if message, ok := fabricengine.RecordsStopMessage(err); ok {
		return message, nil
	}
	return "", err
}

// CommandEnv returns environ without the strand-name variable,
// so a command run in the prime never reads as an agent's own, and a gate call inside it runs in-process.
func CommandEnv(environ []string) []string {
	return slices.DeleteFunc(slices.Clone(environ), func(entry string) bool {
		return strings.HasPrefix(entry, agentname.StrandNameEnv+"=")
	})
}
