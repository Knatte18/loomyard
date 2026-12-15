// tentrecords.go sends a tented process's commits of its own pair's records worktree to the host.
// They go through the committer the lym binary installs.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// TentRecordsCommit is one commit of a tented session's own records worktree, which the host makes.
type TentRecordsCommit struct {
	// Pathspecs are the paths whose worktree content the commit takes, relative to the records worktree's root.
	Pathspecs []string
	Message   string
	// AllowEmpty lands the commit when the pathspecs change nothing.
	AllowEmpty bool
}

// TentRecordsCommitter has the host make commit in the records worktree of the pair at own.
// It answers the commit the host landed, empty when it landed none.
type TentRecordsCommitter func(own *lymcwd.Location, commit TentRecordsCommit) (sha string, err error)

var installedTentRecordsCommitter atomic.Pointer[TentRecordsCommitter]

// InstallTentRecordsCommitter stores c as the process's records committer.
// It returns a function that reinstates the previous one.
// A process that commits its own pair's records inside a tent needs one before the commit.
func InstallTentRecordsCommitter(c TentRecordsCommitter) (restore func()) {
	previous := installedTentRecordsCommitter.Swap(&c)
	return func() { installedTentRecordsCommitter.Store(previous) }
}

// commitOwnRecordsOnHost has the host make commit through the installed committer.
// It does so when this process runs inside a tent and weftPath is the records worktree of the session's own pair.
// The tent's worktree variable names that pair.
// routed is false, with nothing done, for every other process and records worktree, which the caller commits itself.
func commitOwnRecordsOnHost(weftPath string, commit TentRecordsCommit) (sha string, routed bool, err error) {
	worktree := os.Getenv(tenting.WorktreeEnv)
	if !tenting.Inside() || worktree == "" {
		return "", false, nil
	}
	own, err := lymcwd.ResolveWorktree(worktree)
	if err != nil {
		// Routed, so the caller returns this error instead of committing in the tent's process.
		return "", true, fmt.Errorf("fabricengine: resolve the tent's own worktree %s: %w", worktree, err)
	}
	if filepath.Clean(RecordsWorktree(own)) != filepath.Clean(weftPath) {
		return "", false, nil
	}
	committer := installedTentRecordsCommitter.Load()
	if committer == nil {
		return "", true, errors.New("fabricengine: this process installed no records committer, " +
			"so its commit of its own records cannot reach the host; way forward: run the verb through the lym binary")
	}
	sha, err = (*committer)(own, commit)
	return sha, true, err
}
