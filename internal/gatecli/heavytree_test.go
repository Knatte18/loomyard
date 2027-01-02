// heavytree_test.go bounds how many of this binary's tests hold a heavy process tree at once.
// The gate's memory guard counts the test binary and every process it starts against one limit.
// This bound, not the -parallel count, sets how much those trees hold together.

package gatecli

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// Weights, in units, of the heavy process trees that this binary's tests hold at once.
// heavyTreeUnits is the most units the tests hold together.
// lightTreeUnits weighs a tree whose steps build nothing.
// A farm server test may still compile the farm server under it, since a binary compiles it once.
// gateTreeUnits weighs a tree whose tiers may build and test Go code, one run at a time.
// farmTreeUnits weighs a tree with a farm that may serve several such runs at once.
// It is also the weight of a farm rig whose test takes no lighter one.
const (
	heavyTreeUnits = 18
	lightTreeUnits = 1
	gateTreeUnits  = 2
	farmTreeUnits  = 4
)

// heavyTreeWaitShown is the shortest wait for units that a test logs, so a verbose run shows where its time went.
const heavyTreeWaitShown = time.Second

// heavyTrees is the binary's one bound on heavy process trees.
var heavyTrees = newTreeBound(heavyTreeUnits)

// treeBound is a bound on the units of heavy process trees that tests hold at once.
// It serves asks in the order they were made, so a test asking for many units is not starved by tests asking for few.
// A test takes all of its units together.
// It is safe for concurrent use.
type treeBound struct {
	mu      sync.Mutex
	changed *sync.Cond
	free    int
	// nextTicket is the ticket the next asking test draws, and servedTicket the ticket of the one test that may take units.
	nextTicket, servedTicket uint64
	// holders names each test that holds units.
	holders map[string]bool
}

// newTreeBound returns a bound of units free units.
func newTreeBound(units int) *treeBound {
	bound := &treeBound{free: units, holders: map[string]bool{}}
	bound.changed = sync.NewCond(&bound.mu)
	return bound
}

func TestTreeBoundServesAsksInTheOrderTheyWereMade(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	bound := newTreeBound(2)
	held, release := make(chan struct{}), make(chan struct{})
	served := make(chan int, 2)
	var asking sync.WaitGroup
	// Sibling subtests ask, since a subtest of a holding test takes no units.
	ask := func(name string, steps func(t *testing.T)) {
		asking.Go(func() { t.Run(name, steps) })
	}
	// awaitAsks returns once count asks have drawn their place in the order, which no channel reports.
	awaitAsks := func(count uint64) {
		pollkit.WaitFor(t, eventualBound, eventualInterval, "the ask to join the order", func() bool {
			bound.mu.Lock()
			defer bound.mu.Unlock()
			return bound.nextTicket == count
		})

	}

	ask("holder", func(t *testing.T) {
		bound.hold(t, 1)
		close(held)
		<-release
	})
	<-held
	ask("two units", func(t *testing.T) {
		bound.hold(t, 2)
		served <- 2
	})
	awaitAsks(2)
	ask("one unit", func(t *testing.T) {
		bound.hold(t, 1)
		served <- 1
	})
	awaitAsks(3)
	close(release)
	asking.Wait()

	if first, second := <-served, <-served; first != 2 || second != 1 {
		t.Errorf("asks served = %d then %d units; want the earlier ask of 2 before the later one of 1", first, second)
	}
}

// holdHeavyTree waits until units are free and holds them until t ends.
// A test that holds units already, or runs inside a test that does, takes none:
// a wait there could leave every unit with tests that wait on their own subtests.
func holdHeavyTree(t *testing.T, units int) {
	t.Helper()
	heavyTrees.hold(t, units)
}

// hold takes units for t, or none when t or a test enclosing it holds some, and frees them when t ends.
func (b *treeBound) hold(t *testing.T, units int) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	for name := t.Name(); ; {
		if b.holders[name] {
			return
		}
		cut := strings.LastIndex(name, "/")
		if cut < 0 {
			break
		}
		name = name[:cut]
	}
	waitStart := time.Now()
	ticket := b.nextTicket
	b.nextTicket++
	for b.servedTicket != ticket || b.free < units {
		b.changed.Wait()
	}
	if waited := time.Since(waitStart); waited >= heavyTreeWaitShown {
		t.Logf("waited %s for %d heavy-tree units", waited.Round(100*time.Millisecond), units)
	}
	b.free -= units
	b.servedTicket++
	// The next ticket's test may find enough units free already.
	b.changed.Broadcast()
	name := t.Name()
	b.holders[name] = true
	t.Cleanup(func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.holders, name)
		b.free += units
		b.changed.Broadcast()
	})
}
