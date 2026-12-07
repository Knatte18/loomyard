// heavytree_test.go bounds how many of this binary's tests hold a heavy process tree at once.
// The gate's memory guard counts the test binary and every process it starts against one limit.
// This bound, not the -parallel count, sets how much those trees hold together.

package gatecli

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The units of heavy process trees this binary's tests hold at once, and what each kind of test takes.
// A test that starts `lym gate test` processes, whose tiers may build and test Go code, takes gateTreeUnits.
// One that runs a farm server, whose runs build and test Go code beside the calls that reach it, takes farmTreeUnits.
// A rig or test whose own steps build nothing may take lightTreeUnits:
// the detached-run rigs and runner tests over stand-in tier commands, the fallback rows over a scripted farm,
// and the tests of farm servers that take no run.
// A farm server test may still compile the farm server under that weight, since a binary compiles it once.
const (
	heavyTreeUnits = 12
	lightTreeUnits = 1
	gateTreeUnits  = 2
	farmTreeUnits  = 4
)

// heavyTreeWaitShown is the shortest wait for units that a test logs, so a verbose run shows where its time went.
const heavyTreeWaitShown = time.Second

// heavyTrees is the binary's one bound on heavy process trees.
var heavyTrees = newTreeBound(heavyTreeUnits)

// treeBound hands out units of heavy process trees to tests in the order they ask, all of one test's units at once.
// Without that order a test that asks for two units would wait while tests that ask for one keep taking each freed unit.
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
		eventually(t, "the ask to join the order", func() bool {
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
