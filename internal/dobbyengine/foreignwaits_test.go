// foreignwaits_test.go pins the waits on other hubs' board entries over a pass harness:
// the line each owes the orch once its entry lands or is gone, told once, and the memory's upkeep.

package dobbyengine

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestForeignWaits pins that an open wait owes no line, and that a landed or gone one owes one line, told once.
// A read that fails and still lists the waits posts their lines.
// The memory keeps only the waits still listed, and a wait that opens again is told of its next removal.
func TestForeignWaits(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h := newPassHarness(t)
	var waits []ForeignWait
	var readErr error
	h.d.deps.ForeignWaits = func() ([]ForeignWait, error) { return waits, readErr }
	open := ForeignWait{Ref: "ten:approval", Handle: "T3", State: boardengine.ForeignOpen, Waiters: []string{"trial"}}
	landed := open
	landed.State = boardengine.ForeignDone
	gone := ForeignWait{Ref: "ten:dropped", Handle: "T5", State: boardengine.ForeignGone, Waiters: []string{"trial", "probe"}}
	unread := ForeignWait{Ref: "qua:fix", Waiters: []string{"probe"}}
	const landedLine = "[dobby notice] ten:T3 (ten:approval) landed on its hub's board, which ends the waits of trial on it"
	const goneLine = "[dobby notice] ten:T5 (ten:dropped) is gone from its hub's board without having been seen done, so it may have been removed unbuilt; the waits of trial, probe on it stand until lym board set-deps drops them"

	waits = []ForeignWait{open, unread}
	h.tick(false)
	waits = []ForeignWait{landed, gone, unread}
	readErr = errors.New("the board files could not be written")
	h.tick(false)
	if want := []string{landedLine, goneLine}; !slices.Equal(h.runNotices(), want) {
		t.Errorf("lines of a read that failed and still listed the waits = %q; want %q", h.runNotices(), want)
	}
	readErr = nil
	h.tick(false)
	if want := []string{landedLine, goneLine}; !slices.Equal(h.runNotices(), want) {
		t.Errorf("lines over three ticks = %q; want %q", h.runNotices(), want)
	}

	waits = []ForeignWait{gone}
	h.tick(false)
	record, _, err := ReadState(h.d.geom.StatePath)
	if err != nil {
		t.Fatalf("ReadState() = %v; want nil", err)
	}
	if want := map[string]string{"ten:dropped": boardengine.ForeignGone}; !maps.Equal(record.ForeignWaits, want) {
		t.Errorf("memory once only ten:dropped is listed = %v; want %v", record.ForeignWaits, want)
	}

	reopened := gone
	reopened.State = boardengine.ForeignOpen
	waits = []ForeignWait{reopened}
	h.tick(false)
	waits = []ForeignWait{gone}
	h.tick(false)
	if want := []string{landedLine, goneLine, goneLine}; !slices.Equal(h.runNotices(), want) {
		t.Errorf("lines once the gone entry came back and went again = %q; want %q", h.runNotices(), want)
	}
}
