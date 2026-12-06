// hubpull_integration_test.go drives `lym fabric pull --hub` over a hubforge hub with a beam and a second clone.
// It runs from the beam: the prime resolved from the pair, the real parent lock waited for, taken and released,
// and the envelope on a clean and a stopped pull.

package fabriccli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// moveOrigin commits and pushes file on the second clone's board and prime, so origin holds a commit the hub lacks.
func moveOrigin(t *testing.T, second *hubforge.Hub, file string) {
	t.Helper()
	for _, dir := range []string{second.BoardDir(), second.PrimeWorktree()} {
		gitkit.CommitFile(t, dir, file, "moved on origin", "move origin")
		gitkit.MustRun(t, dir, "git", "push")
	}
}

// pullSides returns the kind and outcome of each side in a pull envelope, as "kind outcome".
func pullSides(env envelope.Envelope) []string {
	sides, _ := env.Raw["sides"].([]any)
	var got []string
	for _, side := range sides {
		fields, _ := side.(map[string]any)
		got = append(got, fields["kind"].(string)+" "+fields["outcome"].(string))
	}
	return got
}

// holdParentLock takes the parent lock of branch as an owner that is not the pull, and returns a release.
func holdParentLock(t *testing.T, h *hubforge.Hub, store *parentlock.Store, branch string) func() {
	t.Helper()
	startTime, _ := proc.StartTime(os.Getpid())
	holder := parentlock.Owner{Slug: "holder", Pair: filepath.Join(h.Path, "holder"), RunID: "holder-run", PID: os.Getpid(), StartTime: startTime}
	if attempt, err := store.TryAcquire(branch, holder); err != nil || !attempt.Granted {
		t.Fatalf("take the parent lock of %s = (%+v, %v); want it granted", branch, attempt, err)
	}
	return func() {
		if _, err := store.Release(branch, holder); err != nil {
			t.Errorf("release the parent lock of %s: %v", branch, err)
		}
	}
}

// waitForTicket polls the store until a waiter queues on branch, and returns its ticket.
func waitForTicket(t *testing.T, store *parentlock.Store, branch string) parentlock.Ticket {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		entries, err := store.List()
		if err != nil {
			t.Fatalf("list the parent locks: %v", err)
		}
		for _, entry := range entries {
			if entry.Record.Branch == branch && len(entry.Waiters) > 0 {
				return entry.Waiters[0]
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no waiter queued on the parent lock of %s within the deadline", branch)
	return parentlock.Ticket{}
}

// TestCommand_PullHub runs the hub pull from a beam three times over one hub and one second clone.
// Each step moves origin again first.
// A held step holds the prime's parent lock and waits for the pull to queue behind it.
// It then releases the lock or cancels the wait.
// The dirty-prime step runs the verb itself and cleans the prime again afterwards.
// The cancelled step runs last, so no later pull meets what a cancelled wait leaves in the lock store.
func TestCommand_PullHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	const beam = "b"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, beam, fabricengine.AddOptions{SkipPush: true, Beam: true})
	second := hubforge.CloneSecond(t, h)
	beamLocation, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(beam))
	if err != nil {
		t.Fatalf("ResolveWorktree(%s): %v", h.PairCodeWorktree(beam), err)
	}
	store := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoardDir(h.Path))}
	primeBranch := strings.TrimSpace(gitkit.Git(t, h.PrimeWorktree(), "rev-parse", "--abbrev-ref", "HEAD"))

	steps := []struct {
		name string
		// holdLock holds the prime's parent lock while the pull starts; cancelWait then cancels the wait instead of releasing.
		holdLock, cancelWait bool
		dirtyPrime           bool
		wantExit             int
		wantOutcomes         []string
		wantMoved            bool
	}{
		{name: "RunsOnceTheHolderReleases", holdLock: true, wantExit: 0,
			wantOutcomes: []string{"board moved", "prime moved", "beam up_to_date"}, wantMoved: true},
		{name: "DirtyPrimeStopsAndFailsTheVerb", dirtyPrime: true, wantExit: 1,
			wantOutcomes: []string{"board moved", "prime stopped", "beam up_to_date"}},
		{name: "CancelledWaitStopsOnlyThePrimeSide", holdLock: true, cancelWait: true, wantExit: 1,
			wantOutcomes: []string{"board moved", "prime stopped", "beam up_to_date"}},
	}
	for i, tt := range steps {
		t.Run(tt.name, func(t *testing.T) {
			movedFile := "moved-" + strconv.Itoa(i) + ".txt"
			moveOrigin(t, second, movedFile)

			var code int
			var output string
			switch {
			case tt.holdLock:
				release := holdParentLock(t, h, store, primeBranch)
				defer release()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var out bytes.Buffer
				done := make(chan int, 1)
				go func() { done <- fabriccli.RunHubPullForTest(ctx, &out, beamLocation) }()

				ticket := waitForTicket(t, store, primeBranch)
				if ticket.Owner.RunID != "fabric-pull" {
					t.Errorf("waiter run id = %q; want fabric-pull", ticket.Owner.RunID)
				}
				select {
				case code := <-done:
					t.Fatalf("hub pull returned %d while the parent lock was held; want it to wait\noutput: %s", code, out.String())
				default:
				}
				if tt.cancelWait {
					cancel()
				} else {
					release()
				}
				code, output = <-done, out.String()
			case tt.dirtyPrime:
				tracked := strings.Split(strings.TrimSpace(gitkit.Git(t, h.PrimeWorktree(), "ls-files")), "\n")[0]
				if err := os.WriteFile(filepath.Join(h.PrimeWorktree(), tracked), []byte("uncommitted"), 0o644); err != nil {
					t.Fatal(err)
				}
				defer gitkit.MustRun(t, h.PrimeWorktree(), "git", "checkout", "--", tracked)
				code, output = runFabric(t, h.PairCodeWorktree(beam), "pull", "--hub")
			}

			if code != tt.wantExit {
				t.Errorf("hub pull = %d; want %d\noutput: %s", code, tt.wantExit, output)
			}
			env := envelope.Decode(t, output)
			if got := pullSides(env); !slices.Equal(got, tt.wantOutcomes) {
				t.Errorf("sides = %v; want %v\noutput: %s", got, tt.wantOutcomes, output)
			}
			if tt.dirtyPrime && !strings.Contains(env.Error, "prime "+h.Location.WorktreeName) {
				t.Errorf("error = %q; want it to name the stopped prime", env.Error)
			}
			_, statErr := os.Stat(filepath.Join(h.PrimeWorktree(), movedFile))
			if moved := statErr == nil; moved != tt.wantMoved {
				t.Errorf("prime pulled = %v; want %v", moved, tt.wantMoved)
			}
			if !tt.cancelWait {
				if entries, err := store.List(); err != nil || len(entries) != 0 {
					t.Errorf("parent locks after the pull = (%v, %v); want none held", entries, err)
				}
			}
		})
	}
}
