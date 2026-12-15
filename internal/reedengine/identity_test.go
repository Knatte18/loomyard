// identity_test.go covers reed's strand identity records: the add that writes one, the binding and its clears,
// and the removal that deletes one, each touching only a record its own engine owns.

package reedengine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// readIdentity reads the identity record of guid on e's server, and reports whether it exists.
func readIdentity(t *testing.T, e *Engine, guid string) (StrandIdentity, bool) {
	t.Helper()
	dir, err := e.identityDir()
	if err != nil {
		t.Fatalf("identityDir() error = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, guid))
	if os.IsNotExist(err) {
		return StrandIdentity{}, false
	}
	if err != nil {
		t.Fatalf("read the identity record of %s: %v", guid, err)
	}
	var record StrandIdentity
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("parse the identity record of %s: %v", guid, err)
	}
	return record, true
}

// writeIdentity writes record as the identity record of its GUID on e's server.
func writeIdentity(t *testing.T, e *Engine, record StrandIdentity) {
	t.Helper()
	dir, err := e.identityDir()
	if err != nil {
		t.Fatalf("identityDir() error = %v", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create %s: %v", dir, err)
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("marshal the identity record: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, record.GUID), data, 0o644); err != nil {
		t.Fatalf("write the identity record of %s: %v", record.GUID, err)
	}
}

// recordPanePID and namedPanePID are the pids of the panes a strand's identity record binds and its reed.json names.
// Removing a strand waits for its pane's process and then kills it, so both lie above the largest pid Linux assigns.
const (
	recordPanePID = 1<<22 + 555
	namedPanePID  = 1<<22 + 999
)

// TestStrandIdentityRecords pins the life of a strand's identity record on its engine's server.
// The add writes it with the strand's name, worktree anchor, starter and server, and no binding.
// A launch binds it, a hold clears the binding, and the removal deletes it.
// A record of another worktree under the same GUID is never bound, cleared or deleted.
// Not parallel: the starter is read from the adding process's environment.
func TestStrandIdentityRecords(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv(agentname.StrandNameEnv, "tc:orch")
	e := newCleanupEngine(t, &ReedState{})
	e.newGUID = func() (string, error) { return "g-own", nil }
	hidden := render.Display{Anchor: render.AnchorHidden}

	// A hidden strand launches no pane, so the add runs under the op lock without booting a tmux session.
	var added Strand
	err := e.withOpLock(func() error {
		st, err := e.loadOrInitStateLocked()
		if err != nil {
			return err
		}
		if added, err = e.addStrandLocked(st, AddSpec{Role: "writer", Display: hidden}); err != nil {
			return err
		}
		return SaveState(e.stateDir(), st)
	})
	if err != nil {
		t.Fatalf("add of a hidden strand error = %v", err)
	}
	socket := ServerSocketPath(e.Socket())
	want := StrandIdentity{GUID: "g-own", Name: added.Name, Worktree: e.geom.AnchorPath, Starter: "tc:orch", Socket: socket}
	if got, found := readIdentity(t, e, "g-own"); !found || !reflect.DeepEqual(got, want) {
		t.Fatalf("identity record after the add = %+v, %v; want %+v", got, found, want)
	}

	foreign := StrandIdentity{GUID: "g-foreign", Name: "tc:other", Worktree: "/elsewhere", Socket: socket, Binding: &PaneBinding{PaneID: "%9", PanePID: 99}}
	writeIdentity(t, e, foreign)
	e.bindStrandIdentityLocked("g-own", "%3", 4321)
	e.bindStrandIdentityLocked("g-foreign", "%3", 4321)
	want.Binding = &PaneBinding{PaneID: "%3", PanePID: 4321}
	if got, _ := readIdentity(t, e, "g-own"); !reflect.DeepEqual(got, want) {
		t.Errorf("identity record after a launch = %+v; want %+v", got, want)
	}
	if got, _ := readIdentity(t, e, "g-foreign"); !reflect.DeepEqual(got, foreign) {
		t.Errorf("another worktree's record after a launch naming its GUID = %+v; want it unchanged %+v", got, foreign)
	}

	if err := e.EndStrandProcess("g-own"); err != nil {
		t.Fatalf("EndStrandProcess() error = %v", err)
	}
	want.Binding = nil
	if got, _ := readIdentity(t, e, "g-own"); !reflect.DeepEqual(got, want) {
		t.Errorf("identity record after a hold = %+v; want %+v", got, want)
	}

	e.clearIdentityBindingsLocked([]string{"g-foreign"})
	e.deleteStrandIdentitiesLocked([]string{"g-foreign"})
	if got, found := readIdentity(t, e, "g-foreign"); !found || !reflect.DeepEqual(got, foreign) {
		t.Errorf("another worktree's record after a clear and a removal naming its GUID = %+v, %v; want it unchanged %+v", got, found, foreign)
	}

	// A removal that no save has persisted yet leaves the record, so a failed save leaves no saved strand without one.
	err = e.withOpLock(func() error {
		st, err := e.loadOrInitStateLocked()
		if err != nil {
			return err
		}
		_, _, err = e.removeStrandLocked(st, "g-own", false)
		return err
	})
	if err != nil {
		t.Fatalf("removal of a strand left unsaved error = %v", err)
	}
	if _, found := readIdentity(t, e, "g-own"); !found {
		t.Error("identity record after a removal no save persisted = none; want it kept")
	}

	if _, err := e.RemoveStrand("g-own", false); err != nil {
		t.Fatalf("RemoveStrand() error = %v", err)
	}
	if got, found := readIdentity(t, e, "g-own"); found {
		t.Errorf("identity record after the removal = %+v; want none", got)
	}

	// recordPaneEngine returns an engine over a fake tmux whose server lists pane %2 and pane %9 in own windows.
	// Pane %2 is the one the strand's identity record binds, and pane %9 is the one its reed.json names.
	// The fake drops a pane from every listing once a kill-pane call targeted it.
	recordPaneEngine := func(t *testing.T, recordMode bool) (*Engine, *fakeTmux) {
		t.Helper()
		pe := newTestEngine(t)
		fake := installFakeTmux(t, pe)
		fake.answer("display-message", "$0|4321|1787000000", nil)
		serverPanes := []LivePane{{ID: "%2", PID: recordPanePID}, {ID: "%9", PID: namedPanePID}}
		windowOf := map[string]string{"%2": "@3", "%9": "@4"}
		survivors := func() []LivePane {
			killed := map[string]bool{}
			for _, argv := range fake.ArgvFor("kill-pane") {
				killed[argv[len(argv)-1]] = true
			}
			var alive []LivePane
			for _, pane := range serverPanes {
				if !killed[pane.ID] {
					alive = append(alive, pane)
				}
			}
			return alive
		}
		fake.answerFunc("list-panes", func([]string) (string, error) {
			return encodeLivePanes(survivors()), nil
		})
		fake.answerFunc(sessionListVerb, func(args []string) (string, error) {
			out := ""
			for _, pane := range survivors() {
				switch args[len(args)-1] {
				case sessionPaneWindowFormat:
					out += pane.ID + " " + windowOf[pane.ID] + "\n"
				default:
					out += fmt.Sprintf("%s 1 - %s 0 %d\n", windowOf[pane.ID], pane.ID, pane.PID)
				}
			}
			return out, nil
		})
		strand := Strand{GUID: "g-rec", Name: "tc:rec", PaneID: "%9", Display: render.Display{Anchor: render.AnchorOwnWindow}}
		if err := SaveState(pe.stateDir(), &ReedState{Strands: []Strand{strand}}); err != nil {
			t.Fatalf("SaveState: %v", err)
		}
		writeIdentity(t, pe, StrandIdentity{GUID: "g-rec", Name: "tc:rec", Worktree: pe.geom.AnchorPath,
			Socket: ServerSocketPath(pe.Socket()), Binding: &PaneBinding{PaneID: "%2", PanePID: recordPanePID}})
		if recordMode {
			pe.TakePanesFromRecords()
		}
		return pe, fake
	}
	killedPanes := func(fake *fakeTmux) []string {
		var panes []string
		for _, argv := range fake.ArgvFor("kill-pane") {
			panes = append(panes, argv[len(argv)-1])
		}
		return panes
	}

	t.Run("RecordPaneModeKillsOnlyTheRecordsPane", func(t *testing.T) {
		tests := []struct {
			name       string
			recordMode bool
			end        bool
			wantKilled []string
		}{
			{"RemoveInRecordMode", true, false, []string{"%2"}},
			{"RemoveByDefault", false, false, []string{"%9"}},
			{"EndInRecordMode", true, true, []string{"%2"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				pe, fake := recordPaneEngine(t, tt.recordMode)
				var err error
				if tt.end {
					err = pe.EndStrandProcess("g-rec")
				} else {
					_, err = pe.RemoveStrand("g-rec", false)
				}
				if err != nil {
					t.Fatalf("op error = %v", err)
				}
				if got := killedPanes(fake); !reflect.DeepEqual(got, tt.wantKilled) {
					t.Errorf("kill-pane targets = %v; want %v", got, tt.wantKilled)
				}
			})
		}
	})

	t.Run("RecordPaneOfAHeldStrandIsEmpty", func(t *testing.T) {
		pe, _ := recordPaneEngine(t, true)
		pe.clearIdentityBindingsLocked([]string{"g-rec"})
		live := []LivePane{{ID: "%2", PID: recordPanePID}, {ID: "%9", PID: namedPanePID}}
		if got := pe.recordPaneLocked(Strand{GUID: "g-rec", PaneID: "%9"}, live); got != "" {
			t.Errorf("recordPaneLocked(held strand, reed.json names %%9) = %q; want none", got)
		}
	})

	t.Run("ServerPanesBindingsListLivePanesAlone", func(t *testing.T) {
		pe, fake := recordPaneEngine(t, false)
		fake.answer(serverListVerb,
			"s\t$0 4321 1787000000 @0 1 0 0 %5 0 100\ns\t$0 4321 1787000000 @0 1 0 0 %6 1 101\n", nil)
		panes, err := pe.ListServerPanes()
		if err != nil {
			t.Fatalf("ListServerPanes() error = %v", err)
		}
		if got, want := panes.Bindings(), []PaneBinding{{PaneID: "%5", PanePID: 100}}; !reflect.DeepEqual(got, want) {
			t.Errorf("Bindings() = %v; want %v", got, want)
		}
	})

	t.Run("ScanAndRestoreRecordBindings", func(t *testing.T) {
		e.newGUID = func() (string, error) { return "g-scan", nil }
		err := e.withOpLock(func() error {
			st, err := e.loadOrInitStateLocked()
			if err != nil {
				return err
			}
			if _, err = e.addStrandLocked(st, AddSpec{Role: "scanner", Display: hidden}); err != nil {
				return err
			}
			return SaveState(e.stateDir(), st)
		})
		if err != nil {
			t.Fatalf("add of a hidden strand error = %v", err)
		}
		e.bindStrandIdentityLocked("g-scan", "%4", 777)

		hasScanned := func(records []StrandIdentity) bool {
			for _, record := range records {
				if record.GUID == "g-scan" {
					return true
				}
			}
			return false
		}
		for _, tt := range []struct {
			socket string
			want   bool
		}{{socket, true}, {socket + "-other", false}} {
			records, err := ScanStrandIdentities(tt.socket)
			if err != nil {
				t.Fatalf("ScanStrandIdentities(%q) error = %v", tt.socket, err)
			}
			if got := hasScanned(records); got != tt.want {
				t.Errorf("ScanStrandIdentities(%q) holds the bound record = %v; want %v", tt.socket, got, tt.want)
			}
		}

		record, _ := readIdentity(t, e, "g-scan")
		records := []StrandIdentity{record}
		boundLive := []LivePane{{ID: "%4", PID: 777}}
		pidDiffers := []LivePane{{ID: "%4", PID: 778}}
		if got := liveRecordBindings(records, boundLive); !reflect.DeepEqual(got, map[string]bool{"%4": true}) {
			t.Errorf("liveRecordBindings(live holds the bound pid) = %v; want %%4", got)
		}
		if got := liveRecordBindings(records, pidDiffers); len(got) != 0 {
			t.Errorf("liveRecordBindings(live pid differs) = %v; want none", got)
		}

		for _, tt := range []struct {
			name         string
			anchor       string
			live         []LivePane
			wantPaneID   string
			wantRestored []string
		}{
			{"BoundPaneLive", e.geom.AnchorPath, boundLive, "%4", []string{"g-scan"}},
			{"PidDiffers", e.geom.AnchorPath, pidDiffers, "", nil},
			{"AnotherWorktree", "/elsewhere", boundLive, "", nil},
		} {
			strands := []Strand{{GUID: "g-scan"}}
			restored := restoreRecordBindings(strands, records, tt.anchor, tt.live)
			if strands[0].PaneID != tt.wantPaneID || !reflect.DeepEqual(restored, tt.wantRestored) {
				t.Errorf("%s: restoreRecordBindings() set PaneID %q, restored %v; want %q, %v",
					tt.name, strands[0].PaneID, restored, tt.wantPaneID, tt.wantRestored)
			}
		}
	})
}
