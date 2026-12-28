// pushedwrite.go holds the one way a board write is committed and pushed before its writer returns.

package boardengine

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
)

// pushedWrite is a change of the board at boardDir that is committed and pushed before its writer returns.
type pushedWrite struct {
	boardDir string
	// message is the message of the commit.
	message string
	// write changes the board's files and returns the board-relative paths it changed, none for no change.
	write func() ([]string, error)
	// subject names the write in a refusal, such as "owner write"; empty reads as "write".
	subject string
	// actor is who the hub's event record names for a local change the pull loses; it may be empty.
	actor string
	// claim marks the write of a run's claim, whose commit may be left for a later push.
	claim bool
	// beforePush runs once between the commit and the first push, and not at all when no push is made; nil runs nothing.
	beforePush func()
	// sleep waits between the retries of a push that a held lock deferred; nil sleeps in real time.
	sleep func(time.Duration)
}

// envSyncOptions returns the options of a write that takes its skip settings from the environment alone.
// The write's pull and pushes go through the pause gate ctx carries.
func envSyncOptions(ctx context.Context) fabricengine.SyncOptions {
	skip := ApplySkipEnv(Config{})
	return fabricengine.SyncOptions{SkipGit: skip.SkipGit, SkipPush: skip.SkipPush, Context: ctx}
}

// commitAndPush brings the board level with its upstream, commits the write and pushes the commit.
// A skip setting in opts leaves out the pull and the push, and SkipGit the commit too.
// The pull and the pushes go through the pause gate the context of opts carries, else the process's.
// The end of that context also ends a remote git call that runs under it.
// An unreachable origin returns an error that wraps ErrOwnerOriginUnreachable with its detail.
func (w pushedWrite) commitAndPush(opts fabricengine.SyncOptions) error {
	bolt := fabricengine.NewBolt(w.boardDir)
	if opts.SkipGit || opts.SkipPush {
		_, _, err := bolt.CommitWritten(w.message, w.write, opts)
		return err
	}
	rec := fabricengine.NewMutations(filepath.Dir(w.boardDir))
	result, err := bolt.PullThenCommitWritten(networkContext(opts.Context), []fabricengine.BoltWrite{{Message: w.message, Write: w.write}}, rec)
	AppendReplayLosses(w.boardDir, w.actor, rec.TakeReplayLosses())
	if err != nil {
		return err
	}
	refusal := fmt.Sprintf("board: the %s was refused, since the board could not be brought up to date", cmp.Or(w.subject, "write"))
	if err := boltSkipError(result.Skipped, result.SkipDetail, refusal); err != nil {
		return err
	}
	if w.beforePush != nil {
		w.beforePush()
	}
	sleep := w.sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	return pushOwnerCommit(w.boardDir, bolt, result.Head, opts, rec, sleep, w.claim)
}
