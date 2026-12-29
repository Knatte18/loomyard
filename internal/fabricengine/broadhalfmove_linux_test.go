// broadhalfmove_linux_test.go drives a commit and a push over the files a replay's failed branch move left half written.
// A child of the test binary runs the replay under a file size limit only Linux sets.
// The limit fails git's write part-way, as a full disk does.

package fabricengine_test

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/fsizekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The child operations that replay local commits onto a moved origin.
const (
	pushPairOperation  = "push-pair-on-a-full-disk"
	pullBoardOperation = "pull-board-on-a-full-disk"
)

// init registers the child operations.
func init() {
	register := func(name string, operation func(dir string) error) {
		fsizekit.Register(name, func(dir string) error {
			// The git processes inherit the ignored signal, so a write past the limit fails there and git ends by itself.
			signal.Ignore(syscall.SIGXFSZ)
			hubforge.InstallRequiredSeams()
			fabricengine.RegisterBoltReplayer(endedLedger{})
			return operation(dir)
		})
	}
	register(pushPairOperation, func(worktree string) error {
		location, err := lymcwd.ResolveWorktree(worktree)
		if err != nil {
			return err
		}
		_, err = fabricengine.PushPairAnchored(location, syncPushOptions(), fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded})
		return err
	})
	register(pullBoardOperation, func(board string) error {
		_, _, err := fabricengine.NewBolt(board).Pull(fabricengine.SyncOptions{}, fabricengine.NewMutations(filepath.Dir(board)))
		return err
	})
}

func TestReplay_AFailedMoveNeverLandsItsHalfWrittenFiles(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const limitBytes = 100_000
	// Each line differs, so a merge can tell where a cut-off file ends.
	var lines strings.Builder
	for i := 0; lines.Len() < 2*limitBytes; i++ {
		fmt.Fprintf(&lines, "line %d\n", i)
	}
	unchanged := lines.String()
	const notes = "_lym/notes.md"

	type verbError struct {
		verb string
		err  error
	}
	tests := []struct {
		name      string
		operation string
		// sides returns the directory the operation runs on, the checkout it replays, and that checkout's origin.
		sides  func(p syncPair) (dir, checkout, bare string)
		commit func(p syncPair, checkout string) error
		push   func(t *testing.T, p syncPair, checkout string) error
		// others runs the checkout's other writers, in an order in which none that got through would hide the next.
		others func(t *testing.T, p syncPair, checkout string) []verbError
	}{
		{
			name: "Records", operation: pushPairOperation,
			sides: func(p syncPair) (dir, checkout, bare string) { return p.code, p.records, p.hub.RecordsBare },
			commit: func(p syncPair, _ string) error {
				_, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(p.hub.Path), p.location, []string{"_lym"}, "records sync", fabricengine.SyncOptions{})
				return err
			},
			push: func(t *testing.T, p syncPair, _ string) error {
				_, err := syncPush(t, p)
				return err
			},
			others: func(_ *testing.T, p syncPair, _ string) []verbError {
				_, _, err := fabricengine.CommitEmptyWithTrailers(fabricengine.NewMutations(p.hub.Path), p.location, "_lym/local.md", "record the round", nil, fabricengine.SyncOptions{})
				return []verbError{{"trailer commit", err}}
			},
		},
		{
			name: "Board", operation: pullBoardOperation,
			sides: func(p syncPair) (dir, checkout, bare string) {
				return p.hub.BoardDir(), p.hub.BoardDir(), p.hub.RecordsBare
			},
			commit: func(_ syncPair, checkout string) error {
				_, _, err := fabricengine.NewBolt(checkout).Commit("board sync", fabricengine.SyncOptions{})
				return err
			},
			push: func(_ *testing.T, _ syncPair, checkout string) error {
				_, err := fabricengine.NewBolt(checkout).Push(syncPushOptions())
				return err
			},
			others: func(t *testing.T, p syncPair, checkout string) []verbError {
				_, stencilErr := fabricengine.CommitSeededStencils(p.hub.Path, "_lym/stencils", filepath.Join(checkout, "_lym", "stencils"),
					[]string{"a.md"}, "seed stencils", fabricengine.NewMutations(p.hub.Path))
				_, _, shortnameErr := fabricengine.CommitShortname(p.hub.Path, "nv", "record the shortname", fabricengine.NewMutations(p.hub.Path))
				_, _, writtenErr := fabricengine.NewBolt(checkout).CommitWritten("write a file", func() ([]string, error) {
					t.Error("the write of a refused board commit ran; want it never run")
					return nil, nil
				}, fabricengine.SyncOptions{})
				return []verbError{{"stencil commit", stencilErr}, {"shortname commit", shortnameErr}, {"written commit", writtenErr}}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := newSyncPair(t)
			dir, checkout, bare := tt.sides(p)
			branch := headBranch(t, checkout)
			commitFile(t, checkout, notes, "first\n"+unchanged)
			syncGit(t, checkout, "push", "--quiet", "origin", branch)
			commitFile(t, checkout, "_lym/local.md", "local\n")
			commitFromOtherMachine(t, bare, branch, notes, "first on origin\n"+unchanged)

			child := execkit.Command(os.Args[0], "-test.run=^$")
			child.Env = append(os.Environ(), fsizekit.ChildEnviron(tt.operation, limitBytes, dir)...)
			child.Env = append(child.Env, standalonestate.StateHomeEnv+"="+t.TempDir())
			failure, err := child.CombinedOutput()
			if half, readErr := os.ReadFile(filepath.Join(checkout, notes)); err != nil || readErr != nil || len(half) != limitBytes {
				t.Fatalf("child running %s = %v and left %d bytes of %s, %v; want the file cut short at %d\n%s",
					tt.operation, err, len(half), notes, readErr, limitBytes, failure)
			}

			commitErr := tt.commit(p, checkout)
			refusals := []verbError{{"commit", commitErr}, {"push", tt.push(t, p, checkout)}}
			if tt.others != nil {
				refusals = append(refusals, tt.others(t, p, checkout)...)
			}

			for _, r := range refusals {
				if r.err == nil || !strings.Contains(r.err.Error(), "set-aside/half-move/"+branch+"/") || !strings.Contains(r.err.Error(), notes) {
					t.Errorf("%s over the half-written file error = %v; want one naming the move's tag and %s", r.verb, r.err, notes)
				}
			}
			syncGit(t, checkout, "restore", "--staged", "--worktree", "--", notes)
			if err := tt.push(t, p, checkout); err != nil {
				t.Errorf("push once the file is restored error = %v", err)
			}
			if got := syncGit(t, bare, "show", branch+":"+notes); got != strings.TrimSpace("first on origin\n"+unchanged) {
				t.Errorf("origin's %s holds %d bytes; want origin's whole file", notes, len(got))
			}
			requireSyncTip(t, bare, "refs/heads/"+branch, refAt(t, checkout, "HEAD"))
			requireStands(t, filepath.Join(checkout, "_lym", "local.md"), true)
			if tags := syncGit(t, checkout, "tag", "--list", "set-aside/*"); tags != "" {
				t.Errorf("set-aside tags = %q; want none", tags)
			}
		})
	}
}
