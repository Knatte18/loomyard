// strandops_integration_test.go proves the strand ops against a real tmux on one cold session.
// Ending a strand's process holds its record under its GUID, and Resume leaves it down.
// RelaunchStrand brings it back with new commands, and releasing the hold lets Resume relaunch it.
// ReplaceStrand leaves the replacement in the replaced strand's slot and the other strands' panes untouched.
// Resume drops a non-live strand whose done-when paths all exist, and relaunches one whose list is partly missing.
// It refuses a strand whose required pane scope does not start, and still relaunches the strands after it.
// An add with an empty Cmd still leaves a live pane running the pane's own shell.
// What each op refuses or plans from the strand table is pinned at tier0 in strandplan_test.go and lifecycle_test.go.

package reedengine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// strandStatusOf returns the Status entry of guid, failing the test when it has none.
func strandStatusOf(t *testing.T, e *Engine, guid string) StrandStatus {
	t.Helper()
	status, err := e.Status()
	if err != nil {
		t.Fatalf("Status() = %v, want nil", err)
	}
	for _, s := range status.Strands {
		if s.GUID == guid {
			return s
		}
	}
	t.Fatalf("Status() strands = %+v, want an entry for %q", status.Strands, guid)
	return StrandStatus{}
}

// TestStrandOps_RealTmux runs its steps in order on one cold session.
// Each step adds its own strands and leaves every one live except where it says otherwise,
// so the Resume counts of the later steps see no other non-live strand.
// The step that adds a strand with no command comes last: its shell-only pane reads as down once the launch grace ends.
func TestStrandOps_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newColdScratchEngine(t)
	display := render.Display{Anchor: render.AnchorOwnWindow}

	t.Run("EndedStrandStaysHeldAndDownThroughResumeThenRelaunchesUnderTheSameGUID", func(t *testing.T) {
		strand, err := e.AddStrand(AddSpec{NameOverride: "held", Cmd: "sleep 600", Provider: "claude", Display: display})
		if err != nil {
			t.Fatalf("AddStrand = %v, want nil", err)
		}

		if err := e.EndStrandProcess(strand.GUID); err != nil {
			t.Fatalf("EndStrandProcess = %v, want nil", err)
		}
		ended, ok := stateStrand(t, e, strand.GUID)
		if !ok || !ended.Held || ended.PaneID != "" || ended.Cmd != "sleep 600" {
			t.Errorf("record after EndStrandProcess = (%+v, %v), want it kept, held, unbound and with its command", ended, ok)
		}
		if status := strandStatusOf(t, e, strand.GUID); status.Live || !status.Held {
			t.Errorf("Status after EndStrandProcess = %+v, want not live and held", status)
		}

		result, err := e.Resume()
		if err != nil {
			t.Fatalf("Resume = %v, want nil", err)
		}
		if result.Resumed != 0 || len(result.Held) != 1 {
			t.Errorf("Resume result = %+v, want nothing resumed and the held strand reported", result)
		}
		if after, ok := stateStrand(t, e, strand.GUID); !ok || !after.Held || after.PaneID != "" {
			t.Errorf("record after Resume = (%+v, %v), want it still held and down", after, ok)
		}

		spec := RelaunchSpec{Cmd: "sleep 601", ResumeCmd: "sleep 602", SessionID: "session-2"}
		if err := e.RelaunchStrand(strand.GUID, spec); err != nil {
			t.Fatalf("RelaunchStrand = %v, want nil", err)
		}
		relaunched, ok := stateStrand(t, e, strand.GUID)
		if !ok || relaunched.Held || relaunched.PaneID == "" {
			t.Fatalf("record after RelaunchStrand = (%+v, %v), want it present, released and bound to a pane", relaunched, ok)
		}
		if relaunched.Cmd != spec.Cmd || relaunched.ResumeCmd != spec.ResumeCmd || relaunched.SessionID != spec.SessionID {
			t.Errorf("record commands after RelaunchStrand = (%q, %q, %q), want %+v",
				relaunched.Cmd, relaunched.ResumeCmd, relaunched.SessionID, spec)
		}
		if status := strandStatusOf(t, e, strand.GUID); !status.Live || status.Held {
			t.Errorf("Status after RelaunchStrand = %+v, want live and not held", status)
		}
	})

	t.Run("ReleasedStrandIsRelaunchedByResume", func(t *testing.T) {
		strand, err := e.AddStrand(AddSpec{NameOverride: "released", Cmd: "sleep 600", Display: display})
		if err != nil {
			t.Fatalf("AddStrand = %v, want nil", err)
		}
		if err := e.EndStrandProcess(strand.GUID); err != nil {
			t.Fatalf("EndStrandProcess = %v, want nil", err)
		}
		if err := e.ReleaseStrandHold(strand.GUID); err != nil {
			t.Fatalf("ReleaseStrandHold = %v, want nil", err)
		}

		result, err := e.Resume()
		if err != nil {
			t.Fatalf("Resume = %v, want nil", err)
		}
		if result.Resumed != 1 {
			t.Errorf("Resume result = %+v, want Resumed 1", result)
		}
		if after, ok := stateStrand(t, e, strand.GUID); !ok || after.PaneID == "" || after.Held {
			t.Errorf("record after Resume = (%+v, %v), want it released and bound to a relaunched pane", after, ok)
		}
	})

	t.Run("ReplaceKeepsTheSlotAndLeavesTheOtherPanesUntouched", func(t *testing.T) {
		var added []Strand
		for _, name := range []string{"top", "middle", "bottom"} {
			s, err := e.AddStrand(AddSpec{NameOverride: name, Cmd: "sleep 600", Provider: "claude", Display: display})
			if err != nil {
				t.Fatalf("AddStrand(%q) = %v, want nil", name, err)
			}
			added = append(added, s)
		}
		before, err := LoadState(e.stateDir())
		if err != nil || before == nil {
			t.Fatalf("LoadState = (%+v, %v), want a readable state", before, err)
		}
		slot := strandIndex(before.Strands, added[0].GUID)
		middle, _ := strandByGUID(before.Strands, added[1].GUID)
		bottom, _ := strandByGUID(before.Strands, added[2].GUID)

		replacement, err := e.ReplaceStrand(added[0].GUID, AddSpec{
			NameOverride: "top",
			Cmd:          "sleep 600",
			Provider:     "codex",
			Display:      display,
		})
		if err != nil {
			t.Fatalf("ReplaceStrand = %v, want nil", err)
		}
		if replacement.Provider != "codex" || replacement.GUID == added[0].GUID {
			t.Fatalf("replacement = %+v, want a codex strand under a new guid, not %q", replacement, added[0].GUID)
		}

		after, err := LoadState(e.stateDir())
		if err != nil || after == nil {
			t.Fatalf("LoadState after replace = (%+v, %v), want a readable state", after, err)
		}
		if len(after.Strands) != len(before.Strands) || strandIndex(after.Strands, replacement.GUID) != slot {
			t.Errorf("strands after replace = %+v, want the replacement in slot %d of %d", after.Strands, slot, len(before.Strands))
		}
		for _, kept := range []Strand{middle, bottom} {
			if now, ok := strandByGUID(after.Strands, kept.GUID); !ok || now.PaneID != kept.PaneID {
				t.Errorf("strand %q after replace = (%+v, %v), want its pane unmoved at %q", kept.GUID, now, ok, kept.PaneID)
			}
		}

		live, err := e.tmux.listWindowPanes(e.SessionName())
		if err != nil {
			t.Fatalf("listWindowPanes: %v", err)
		}
		var sawReplacement bool
		for _, p := range live {
			if p.PaneID == replacement.PaneID {
				sawReplacement = true
			}
			if p.PaneID == added[0].PaneID {
				t.Errorf("replaced strand's pane %s is still live", p.PaneID)
			}
		}
		if !sawReplacement {
			t.Errorf("replacement pane %s missing from live panes %+v", replacement.PaneID, live)
		}
	})

	t.Run("ResumeDropsAFinishedStrandAndRelaunchesAnUnfinishedOne", func(t *testing.T) {
		finishedPath := filepath.Join(t.TempDir(), "finished")
		if err := os.WriteFile(finishedPath, nil, 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		finished, err := e.AddStrand(AddSpec{NameOverride: "finished", Display: display, DoneWhen: []string{finishedPath}})
		if err != nil {
			t.Fatalf("AddStrand(finished) = %v, want nil", err)
		}
		// The strand that requires its pane's scope sits before the unfinished one, which must still launch after its refusal.
		// Its scope starts while it is added, and fails once it is resumed.
		// It stays refused and non-live afterwards, so no later step may count on a resume that launches nothing.
		realCapMemory := e.capMemory
		t.Cleanup(func() { e.capMemory = realCapMemory })
		e.capMemory = func(int, string, int64) (string, error) { return "", nil }
		required, err := e.AddStrand(AddSpec{NameOverride: "required", ScopeRequired: true, Display: display})
		if err != nil {
			t.Fatalf("AddStrand(required) = %v, want nil", err)
		}
		unfinished, err := e.AddStrand(AddSpec{NameOverride: "unfinished", Provider: "claude", CreelHooks: true, Display: display, DoneWhen: []string{filepath.Join(t.TempDir(), "never-written")}})
		if err != nil {
			t.Fatalf("AddStrand(unfinished) = %v, want nil", err)
		}
		e.capMemory = func(int, string, int64) (string, error) { return "", errors.New("the user manager is down") }
		for _, strand := range []Strand{finished, required, unfinished} {
			if err := e.tmux.run("kill-pane", "-t", strand.PaneID); err != nil {
				t.Fatalf("kill-pane %s: %v", strand.PaneID, err)
			}
		}

		e.SetRevival(func(guid, _ string) (string, bool, error) { return ": revived", guid == required.GUID, nil })
		t.Cleanup(func() { e.SetRevival(nil) })
		result, err := e.Resume()
		if !errors.Is(err, ErrPaneScopeRequired) {
			t.Fatalf("Resume = %v, want an error wrapping ErrPaneScopeRequired for the strand whose scope did not start", err)
		}
		if refused, ok := stateStrand(t, e, required.GUID); !ok || refused.PaneID != "" || !refused.ScopeRequired {
			t.Errorf("refused strand after Resume = (%+v, %v), want it kept, marked and bound to no pane", refused, ok)
		}
		if script := readLaunchScript(t, e, unfinished.GUID); !strings.Contains(script, ": revived") {
			t.Errorf("launch script after Resume = %q, want the line the revival rewrite answers", script)
		}
		if result.Dropped != 1 || result.Resumed != 1 {
			t.Errorf("Resume result = %+v, want Dropped 1 and Resumed 1", result)
		}
		if _, ok := stateStrand(t, e, finished.GUID); ok {
			t.Errorf("finished strand %q is still in state after Resume", finished.GUID)
		}
		relaunched, ok := stateStrand(t, e, unfinished.GUID)
		if !ok || relaunched.PaneID == "" {
			t.Errorf("unfinished strand after Resume = (%+v, %v), want it present with a live pane", relaunched, ok)
		}
		if relaunched.Provider != "claude" || !relaunched.CreelHooks {
			t.Errorf("relaunched strand = (Provider %q, CreelHooks %v), want claude and true kept", relaunched.Provider, relaunched.CreelHooks)
		}
	})

	t.Run("EmptyCmdLeavesALivePane", func(t *testing.T) {
		strand, err := e.AddStrand(AddSpec{Cmd: "", NameOverride: "empty-cmd-strand", Display: display})
		if err != nil {
			t.Fatalf("AddStrand(Cmd: \"\") = %v, want a nil error", err)
		}

		if status := strandStatusOf(t, e, strand.GUID); !status.Live {
			t.Errorf("added strand's Status() entry = %+v, want Live = true", status)
		}
	})
}

// stateStrand reads guid's record from the persisted state.
func stateStrand(t *testing.T, e *Engine, guid string) (Strand, bool) {
	t.Helper()
	st, err := LoadState(e.stateDir())
	if err != nil || st == nil {
		t.Fatalf("LoadState = (%+v, %v), want a readable state", st, err)
	}
	return strandByGUID(st.Strands, guid)
}
