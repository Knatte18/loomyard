// identity_test.go covers reed's strand identity records: the add that writes one, the binding and its clears,
// and the removal that deletes one, each touching only a record its own engine owns.

package reedengine

import (
	"encoding/json"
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
}
