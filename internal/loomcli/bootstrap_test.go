// bootstrap_test.go tests the bootstrap's status strand and handshake decisions and its success envelope.

package loomcli

import (
	"errors"
	"reflect"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/statuspane"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/locationkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStartEnvelopeFields_PinsSuccessEnvelope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// This is the exact key set `lym loom start` prints on success, with no key describing an attach.
	want := map[string]any{
		"driver":      "go",
		"slug":        "slug",
		"run_id":      "slug",
		"status_file": "/s/status.json",
	}
	if diff := cmp.Diff(want, startEnvelopeFields("slug", "slug", "/s/status.json")); diff != "" {
		t.Errorf("startEnvelopeFields mismatch (-want +got):\n%s", diff)
	}
}

// countingWait returns a wait seam that counts its own invocations.
// It stands in for a real sleep.
func countingWait(count *int) func() {
	return func() {
		*count++
	}
}

func TestAwaitRunLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// lockHeldOnCall is the poll on which the lock reads held; zero never.
		lockHeldOnCall int
		lockErr        error
		// aliveTrueCalls is how many alive polls answer true before the child reads gone; negative is always alive.
		aliveTrueCalls int
		halted         bool
		deadline       int
		want           awaitRunLockResult
		// wantRefuse is whether the handshake's disposition of the result refuses the bootstrap.
		wantRefuse bool
		wantErr    bool
		wantWaits  int
	}{
		{name: "ready on a later iteration", lockHeldOnCall: 3, aliveTrueCalls: -1, deadline: 10, want: awaitRunLockReady, wantWaits: 2},
		// Only the deadline refuses: a child that died ran and finished,
		// and a halted machine's live child holds the lock free; neither is a wedged spawn.
		{name: "child died", aliveTrueCalls: 1, deadline: 10, want: awaitRunLockChildDied, wantWaits: 1},
		{name: "deadline", aliveTrueCalls: -1, deadline: 5, want: awaitRunLockDeadline, wantRefuse: true, wantWaits: 5},
		{name: "lock seam errors", lockErr: errors.New("boom"), aliveTrueCalls: -1, deadline: 10, wantErr: true},
		// The order is load-bearing: a child that took the lock and is about to exit must still be reported ready,
		// so `lockHeld` must win even when the alive check would report false.
		{name: "ready before the alive check, child about to exit", lockHeldOnCall: 1, deadline: 10, want: awaitRunLockReady},
		// The regression guard for a finished driver that is still alive with the lock free:
		// the run lock is released when the run returns, and the driver then runs the friction reflection agent,
		// which can take up to `loom.friction.timeout_min`, far longer than the handshake budget.
		// It must report halted, observable on the first poll: post-run bookkeeping is not a wedged spawn,
		// and the deadline would refuse a healthy run as a driver that did not take the run lock.
		{name: "halted while the child is still alive", aliveTrueCalls: -1, halted: true, deadline: 10, want: awaitRunLockHalted},
		// A child that is already gone reports child-died even when the machine is also halted:
		// the more specific signal wins.
		{name: "halted is checked after the alive check", halted: true, deadline: 10, want: awaitRunLockChildDied},
		// An alive child that never takes the lock while the machine stays running is still a wedged spawn.
		// It must still reach the deadline: halted must not make that refusal unreachable.
		{name: "still running with a live child still reaches the deadline", aliveTrueCalls: -1, deadline: 4, want: awaitRunLockDeadline, wantRefuse: true, wantWaits: 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lockCalls := 0
			lockHeld := func() (bool, error) {
				lockCalls++
				return tt.lockHeldOnCall > 0 && lockCalls >= tt.lockHeldOnCall, tt.lockErr
			}
			aliveCalls := 0
			alive := func() bool {
				aliveCalls++
				return tt.aliveTrueCalls < 0 || aliveCalls <= tt.aliveTrueCalls
			}
			halted := func() bool { return tt.halted }
			waits := 0

			got, err := awaitRunLock(lockHeld, alive, halted, countingWait(&waits), tt.deadline)

			if tt.wantErr {
				if !errors.Is(err, tt.lockErr) {
					t.Errorf("awaitRunLock() error = %v; want %v", err, tt.lockErr)
				}
			} else if err != nil {
				t.Fatalf("awaitRunLock() unexpected error: %v", err)
			} else if got != tt.want {
				t.Errorf("awaitRunLock() = %v; want %v", got, tt.want)
			} else if refused := dispositionForHandshake(got) == handshakeRefuse; refused != tt.wantRefuse {
				t.Errorf("dispositionForHandshake(%v) refuses = %v; want %v", got, refused, tt.wantRefuse)
			}
			if waits != tt.wantWaits {
				t.Errorf("awaitRunLock() waited %d times; want %d", waits, tt.wantWaits)
			}
		})
	}

	// The refusal's kind is what a caller reads to tell a late driver from a failed spawn.
	if _, fields := driverStartingRefusal("/log"); fields["kind"] != "driver_starting" {
		t.Errorf("driverStartingRefusal(%q) kind = %v; want %q", "/log", fields["kind"], "driver_starting")
	}
}

func TestStatusStrandCmd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		sh   shell.Shell
		exe  string
		want string
	}{
		{"Posix", shell.Posix(), "/usr/local/bin/lym", `'/usr/local/bin/lym' 'loom' 'checklist'`},
		{"Pwsh", shell.Pwsh(), `C:\lym.exe`, `& 'C:\lym.exe' 'loom' 'checklist'`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := statusStrandCmd(tt.sh, tt.exe); got != tt.want {
				t.Errorf("statusStrandCmd(%q) = %q; want %q", tt.exe, got, tt.want)
			}
		})
	}
}

func TestResolveStatusStrandAction(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	cur := statuspane.BuildIdentity{Path: "/bin/lym", Size: 10, ModTime: 100}
	matching := &statuspane.Sidecar{GUID: "g0", Build: cur}
	tests := []struct {
		name     string
		strands  []reedengine.StrandStatus
		sidecar  *statuspane.Sidecar
		want     statusStrandAction
		wantGUID string
	}{
		{
			name:    "NoStrandsAtAll",
			strands: nil,
			want:    statusStrandAdd,
		},
		{
			name:    "OnlyOtherStrands",
			strands: []reedengine.StrandStatus{{GUID: "g1", Name: "discussion::g1", PaneID: "%2", Live: true}},
			want:    statusStrandAdd,
		},
		{
			name:     "LiveStatusStrand",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: statusStrandDisplayName, PaneID: "%0", Live: true}},
			sidecar:  matching,
			want:     statusStrandKeep,
			wantGUID: "g0",
		},
		// The DeadEntry rows cover a strand whose pane is gone while reed still tracks it,
		// as after a server restart, a reboot, a crash, a kill-server or a zombie-boot force-reap.
		// A bootstrap that decides by the entry's presence alone reports the pane as already there,
		// and it never brings the status pane back.
		{
			name:     "DeadEntryWithClearedPaneBinding",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: statusStrandDisplayName, PaneID: "", Live: false}},
			sidecar:  matching,
			want:     statusStrandReplace,
			wantGUID: "g0",
		},
		{
			name:     "DeadEntryWithADeadPane",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: statusStrandDisplayName, PaneID: "%0", Live: false}},
			sidecar:  matching,
			want:     statusStrandReplace,
			wantGUID: "g0",
		},
		{
			name: "LiveStatusStrandAmongOthers",
			strands: []reedengine.StrandStatus{
				{GUID: "g1", Name: "plan::g1", PaneID: "%3", Live: true},
				{GUID: "g0", Name: statusStrandDisplayName, PaneID: "%0", Live: true},
			},
			sidecar:  matching,
			want:     statusStrandKeep,
			wantGUID: "g0",
		},
		{
			name:     "LiveStrandDifferentBuildReplaces",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: statusStrandDisplayName, PaneID: "%0", Live: true}},
			sidecar:  &statuspane.Sidecar{GUID: "g0", Build: statuspane.BuildIdentity{Path: "/bin/lym", Size: 11, ModTime: 100}},
			want:     statusStrandReplace,
			wantGUID: "g0",
		},
		{
			name:     "LiveStrandNoSidecarReplaces",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: statusStrandDisplayName, PaneID: "%0", Live: true}},
			want:     statusStrandReplace,
			wantGUID: "g0",
		},
		{
			name:     "LiveStrandSidecarNamesOtherGUIDReplaces",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: statusStrandDisplayName, PaneID: "%0", Live: true}},
			sidecar:  &statuspane.Sidecar{GUID: "other", Build: cur},
			want:     statusStrandReplace,
			wantGUID: "g0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotGUID := resolveStatusStrandAction(tt.strands, tt.sidecar, cur)
			if got != tt.want {
				t.Errorf("resolveStatusStrandAction(%+v) action = %v; want %v", tt.strands, got, tt.want)
			}
			if gotGUID != tt.wantGUID {
				t.Errorf("resolveStatusStrandAction(%+v) guid = %q; want %q", tt.strands, gotGUID, tt.wantGUID)
			}
		})
	}
}

func TestStatusStrandSpec(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// shortname is the hub's recorded shortname; empty records none.
		shortname string
		// entries are the board entries the hub's board holds; none means the hub has no board.
		entries []string
		want    string
	}{
		{"TheRunsHandleOpensTheTitle", "", []string{`{"id":1,"slug":"run","kind":"task","labels":["bug"],"handle":"T4"}`}, "T4 [P0] tapestry"},
		{"TheShortnameAndProjectHandleStandInBrackets", "ly", []string{
			`{"id":1,"slug":"proj","kind":"project","labels":["bug"],"handle":"P3"}`,
			`{"id":2,"slug":"run","kind":"task","labels":["bug"],"project":"proj","handle":"T4"}`,
		}, "T4 [ly:P3] tapestry"},
		{"AnEntryOfAnotherSlugKeepsTheRecipe", "", []string{`{"id":1,"slug":"other","kind":"task","labels":["bug"],"handle":"T4"}`}, "tapestry"},
		{"NoBoardKeepsTheRecipe", "", nil, "tapestry"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			location := locationkit.Location(t.TempDir(), "run", "")
			if len(tt.entries) > 0 {
				boardkit.WriteBoard(t, fabriclayout.BoardDir(location.HubPath), tt.entries...)
			}
			if tt.shortname != "" {
				if err := fabricengine.WriteShortname(fabriclayout.BoardDir(location.HubPath), tt.shortname); err != nil {
					t.Fatalf("record the shortname: %v", err)
				}
			}
			c := &loomCLI{location: location, recipe: "tapestry"}

			got := c.statusStrandSpec("/fixed/lym")

			want := reedengine.AddSpec{
				NameOverride: statusStrandDisplayName,
				Cmd:          statusStrandCmd(shell.ForGOOS(), "/fixed/lym"),
				Display:      render.Display{Anchor: render.AnchorOverview, Order: statusStrandOrder, Title: tt.want},
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("statusStrandSpec() = %+v; want %+v", got, want)
			}
			if got.Display.Order <= orchcli.RunsStrandOrder {
				t.Errorf("Display.Order = %d; want it after the runs strand's %d", got.Display.Order, orchcli.RunsStrandOrder)
			}
		})
	}
}
