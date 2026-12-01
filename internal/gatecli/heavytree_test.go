// heavytree_test.go bounds how many of this binary's tests hold a heavy process tree at once.
// The gate's memory guard counts the test binary and every process it starts against one limit.
// This bound, not the -parallel count, sets how much those trees hold together.

package gatecli

import (
	"strings"
	"sync"
	"testing"
)

// The units of heavy process trees this binary's tests hold at once, and what each kind of test takes.
// A test that starts `lym gate test` processes takes gateTreeUnits.
// One that runs a farm server, whose runs build and test Go code beside the calls that reach it, takes farmTreeUnits.
const (
	heavyTreeUnits = 6
	gateTreeUnits  = 1
	farmTreeUnits  = 2
)

// heavyTrees is the binary's one bound on heavy process trees.
var heavyTrees = newTreeBound(heavyTreeUnits)

// treeBound hands out units of heavy process trees to tests, all of one test's units at once.
// It is safe for concurrent use.
type treeBound struct {
	mu      sync.Mutex
	changed *sync.Cond
	free    int
	// holders names each test that holds units.
	holders map[string]bool
}

// newTreeBound returns a bound of units free units.
func newTreeBound(units int) *treeBound {
	bound := &treeBound{free: units, holders: map[string]bool{}}
	bound.changed = sync.NewCond(&bound.mu)
	return bound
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
	for b.free < units {
		b.changed.Wait()
	}
	b.free -= units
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
