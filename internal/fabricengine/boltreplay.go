// boltreplay.go declares the process-wide registry of Bolt replayers, which also holds the run ledger.

package fabricengine

import (
	"errors"
	"fmt"
	"slices"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// BoltReplayer re-applies, by entry, a local commit's changes to its own files onto the Bolt checkout at origin's tip.
// Name identifies the replayer in the registry and in a set-aside tag.
// Claims reports whether a Bolt-root-relative slash path is one of its files.
// Apply re-applies the request's files onto the directory it names, under its caller's locks.
type BoltReplayer interface {
	Name() string
	Claims(path string) bool
	Apply(req fabriclayout.ReplayRequest) (fabriclayout.ReplayResult, error)
}

// RunLedger is the part of a Bolt file that records the hub's runs, which one registered replayer may also implement.
// CommitRuns returns the slugs of the runs a commit of paths touches.
// It takes the ledger file's bytes before and after the commit, each nil when the commit leaves the file alone.
type RunLedger interface {
	File() string
	Runs(data []byte) ([]fabriclayout.LedgerRun, error)
	CommitRuns(before, after []byte, paths []string) ([]string, error)
}

// ErrReplayerMissing is returned by a read that needs the run ledger while none is registered.
// It is a wiring guard against an unregistered replayer set.
var ErrReplayerMissing = errors.New("fabricengine: no Bolt replayer registered")

// boltReplayerSet is the process-wide set of registered replayers, nil until the first registration.
// A stored slice is never changed.
var boltReplayerSet atomic.Pointer[[]BoltReplayer]

// updateReplayers atomically replaces the registered set with what update returns for it.
// update may run more than once and never changes the slice it is given.
func updateReplayers(update func(registered []BoltReplayer) []BoltReplayer) {
	for {
		current := boltReplayerSet.Load()
		var registered []BoltReplayer
		if current != nil {
			registered = *current
		}
		next := update(registered)
		if boltReplayerSet.CompareAndSwap(current, &next) {
			return
		}
	}
}

// RegisterBoltReplayer adds r to the registered replayers, replacing the one of the same name.
// The returned function puts back only what that name held before.
// It leaves every other name's registration as it then stands, so parallel tests may share one registration.
func RegisterBoltReplayer(r BoltReplayer) (restore func()) {
	name := r.Name()
	var previous BoltReplayer
	updateReplayers(func(registered []BoltReplayer) []BoltReplayer {
		previous = nil
		next := slices.Clone(registered)
		if index := slices.IndexFunc(next, func(held BoltReplayer) bool { return held.Name() == name }); index >= 0 {
			previous = next[index]
			next[index] = r
			return next
		}
		return append(next, r)
	})
	return func() {
		updateReplayers(func(registered []BoltReplayer) []BoltReplayer {
			next := slices.Clone(registered)
			index := slices.IndexFunc(next, func(held BoltReplayer) bool { return held.Name() == name })
			switch {
			case previous != nil && index >= 0:
				next[index] = previous
			case previous != nil:
				next = append(next, previous)
			case index >= 0:
				next = slices.Delete(next, index, index+1)
			}
			return next
		})
	}
}

// registeredReplayers returns the registered replayers, in a slice the caller must not change.
func registeredReplayers() []BoltReplayer {
	current := boltReplayerSet.Load()
	if current == nil {
		return nil
	}
	return *current
}

// claimantOf returns the first registered replayer that claims the Bolt-root-relative slash path,
// and reports whether one does.
func claimantOf(path string) (BoltReplayer, bool) {
	for _, replayer := range registeredReplayers() {
		if replayer.Claims(path) {
			return replayer, true
		}
	}
	return nil, false
}

// runLedger returns the registered run ledger and the name of its replayer, or ErrReplayerMissing when none is one.
func runLedger() (RunLedger, string, error) {
	for _, replayer := range registeredReplayers() {
		if ledger, isLedger := replayer.(RunLedger); isLedger {
			return ledger, replayer.Name(), nil
		}
	}
	return nil, "", fmt.Errorf("%w: the lym root pre-run registers the replayers through RegisterBoltReplayer, and a test binary registers what it needs, boardkit.InstallReplay registering the board's", ErrReplayerMissing)
}
