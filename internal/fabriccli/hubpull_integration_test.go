// hubpull_integration_test.go drives `lym fabric pull --hub` from a beam, over a hub and a second clone of it.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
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

// TestCommand_PullHub runs the hub pull from a beam twice over one hub.
// A second clone moves origin before each pull.
// The first pull queues behind a held parent lock of the prime and moves the prime once the lock is free.
// The second meets an uncommitted change in the prime and leaves the prime as it is.
func TestCommand_PullHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	const beam = "beam"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, beam, fabricengine.AddOptions{SkipPush: true, Beam: true})
	second := hubforge.CloneSecond(t, h)
	prime := h.PrimeWorktree()

	// A failed first step ends the test, since its pull may still wait for the lock.
	if !t.Run("RunsOnceTheHolderReleases", func(t *testing.T) {
		const file = "moved-under-lock.txt"
		moveOrigin(t, second, file)
		store := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoardDir(h.Path))}
		branch := gitkit.CurrentBranch(t, prime)
		startTime, _ := proc.StartTime(os.Getpid())
		holder := parentlock.Owner{Slug: "holder", Pair: filepath.Join(h.Path, "holder"), RunID: "holder-run", PID: os.Getpid(), StartTime: startTime}
		if attempt, err := store.TryAcquire(branch, holder); err != nil || !attempt.Granted {
			t.Fatalf("take the parent lock of %s = (%+v, %v); want it granted", branch, attempt, err)
		}

		var code int
		var output string
		done := make(chan struct{})
		release := sync.OnceFunc(func() {
			if _, err := store.Release(branch, holder); err != nil {
				t.Errorf("release the parent lock of %s: %v", branch, err)
			}
		})
		go func() {
			defer close(done)
			code, output = runFabric(t, h.PairCodeWorktree(beam), "pull", "--hub")
		}()
		// A step that fails early must still free the lock, or the pull waits forever.
		t.Cleanup(func() {
			release()
			<-done
		})
		ticket := waitForTicket(t, store, branch)
		if ticket.Owner.RunID != "fabric-pull" {
			t.Errorf("waiter run id = %q; want fabric-pull", ticket.Owner.RunID)
		}
		if _, err := os.Stat(filepath.Join(prime, file)); !os.IsNotExist(err) {
			t.Errorf("stat %s while the lock is held = %v; want the prime not pulled", file, err)
		}
		release()
		<-done

		if code != 0 {
			t.Fatalf("Execute(pull --hub) = %d; want 0\noutput: %s", code, output)
		}
		if got, want := pullSides(envelope.Decode(t, output)), []string{"board moved", "prime moved", "beam up_to_date"}; !slices.Equal(got, want) {
			t.Errorf("sides = %v; want %v\noutput: %s", got, want, output)
		}
		if _, err := os.Stat(filepath.Join(prime, file)); err != nil {
			t.Errorf("stat %s after the pull = %v; want the prime pulled", file, err)
		}
		if entries, err := store.List(); err != nil || len(entries) != 0 {
			t.Errorf("parent locks after the pull = (%v, %v); want none held", entries, err)
		}
	}) {
		return
	}

	t.Run("DirtyPrimeStopsAndFailsTheVerb", func(t *testing.T) {
		moveOrigin(t, second, "moved-past-dirt.txt")
		head := gitkit.RevParse(t, prime, "HEAD")
		dirty := filepath.Join(prime, strings.Split(gitkit.Git(t, prime, "ls-files"), "\n")[0])
		if err := os.WriteFile(dirty, []byte("uncommitted"), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		code, output := runFabric(t, h.PairCodeWorktree(beam), "pull", "--hub")

		if code == 0 {
			t.Errorf("Execute(pull --hub) over a dirty prime = 0; want a failure\noutput: %s", output)
		}
		env := envelope.RequireErr(t, output, "prime "+h.Location.WorktreeName)
		if got, want := pullSides(env), []string{"board moved", "prime stopped", "beam up_to_date"}; !slices.Equal(got, want) {
			t.Errorf("sides = %v; want %v\noutput: %s", got, want, output)
		}
		if got := gitkit.RevParse(t, prime, "HEAD"); got != head {
			t.Errorf("prime HEAD = %s; want unchanged %s", got, head)
		}
		if got, err := os.ReadFile(dirty); err != nil || string(got) != "uncommitted" {
			t.Errorf("uncommitted file after the pull = %q, %v; want it kept", got, err)
		}
	})
}
