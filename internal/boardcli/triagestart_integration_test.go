// triagestart_integration_test.go pins `lym board triage start` over a hubforge hub.
// The hub's board, settings and owners are real; the agent's window is a fake shuttle.

package boardcli_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/boardcli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/triageagent"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// triageShuttleFake starts every agent as one strand and answers whether a strand lives from live.
type triageShuttleFake struct {
	started []shuttleengine.Spec
	live    bool
}

func (f *triageShuttleFake) EngineName(shuttleengine.ModelChoice) (string, error) {
	return "claude", nil
}

func (f *triageShuttleFake) StartNamed(spec shuttleengine.Spec) (string, string, error) {
	f.started = append(f.started, spec)
	return "strand-1", "ly:triage", nil
}

func (f *triageShuttleFake) StopStrand(string) error { return nil }

func (f *triageShuttleFake) StrandLive(string, string) (bool, error) { return f.live, nil }

// TestTriageStart drives the verb in the prime of one hub, in the order below, since the triage record it writes stands.
// It refuses a run agent's session and a payload listing a slug twice.
// It refuses a prime whose own level gives the autonomy module no note-to-task step.
// At full it leaves out a note whose own level does so, a note titled as a decision and a slug the board lacks.
// It refuses no-note when nothing is left.
// It starts the agent over the rest, writes the triage record and names the notes it left out.
// It then refuses while the record stands: agent-live while the strand lives.
// It refuses agent-ended once the record marks the strand ended.
// It refuses on a machine that does not own the prime.
func TestTriageStart(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.Location
	stencilkit.SeedInto(t, fabriclayout.StencilsDir(prime.HubPath))
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	board := boardengine.New(cfg)
	halts := map[string]any{"beam": map[string]any{dobbyengine.AutonomyKey: string(stopclass.LevelHalts)}}
	for _, entry := range []map[string]any{
		{"slug": "alpha", "title": "Alpha", "kind": "note", "labels": []string{"bug"}},
		{"slug": "held-note", "title": "Held", "kind": "note", "labels": []string{"bug"}, "run_settings": halts},
		{"slug": "decision-note", "title": "Decision for alpha: keep it narrow", "kind": "note", "labels": []string{"bug"}},
	} {
		if _, err := board.UpsertTask(entry); err != nil {
			t.Fatalf("UpsertTask(%v) = %v; want nil", entry["slug"], err)
		}
	}
	recordPath, err := hubgeom.TriageRecordPath(prime, "")
	if err != nil {
		t.Fatalf("TriageRecordPath() = %v; want nil", err)
	}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	shuttle := &triageShuttleFake{}
	start := func(t *testing.T, strand, payload string) (int, triageagent.StartOutput) {
		t.Helper()
		var out bytes.Buffer
		code := boardcli.TriageStart(&out, prime, strand, payload, shuttle, "ly:orch", now)
		var envelope triageagent.StartOutput
		if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
			t.Fatalf("the verb's output %q does not decode: %v", out.String(), err)
		}
		return code, envelope
	}
	refused := func(t *testing.T, code int, envelope triageagent.StartOutput, refusal, contains string) {
		t.Helper()
		if code != 1 || envelope.OK || envelope.Refusal != refusal || !strings.Contains(envelope.Error, contains) {
			t.Errorf("TriageStart() = %d, %+v; want a refusal %q holding %q", code, envelope, refusal, contains)
		}
	}
	const alphaAndHeld = `{"notes":[{"slug":"alpha","new":true},{"slug":"held-note","due":true}]}`

	t.Run("ARunAgentSessionIsRefused", func(t *testing.T) {
		code, envelope := start(t, "ly:fix-it:writer", alphaAndHeld)
		refused(t, code, envelope, "", "run agent's session")
	})

	t.Run("APayloadListingANoteTwiceIsRefused", func(t *testing.T) {
		code, envelope := start(t, "", `{"notes":[{"slug":"alpha"},{"slug":"alpha"}]}`)
		refused(t, code, envelope, "", `lists the note "alpha" twice`)
	})

	t.Run("APrimeWhoseOwnLevelRunsNoModuleIsRefused", func(t *testing.T) {
		code, envelope := start(t, "", alphaAndHeld)
		refused(t, code, envelope, triageagent.RefusalWorktreeLevel, "gives the autonomy module no note-to-task step")
	})

	full := []yamlengine.KV{{Key: dobbyengine.AutonomyKey, Value: string(stopclass.LevelFull)}}
	if _, err := configengine.Set(fabricengine.ConfigDirs(prime), dobbyengine.ConfigSpec(), configengine.LayerDefault, full); err != nil {
		t.Fatalf("set the prime's %s: %v", dobbyengine.AutonomyKey, err)
	}

	t.Run("ALineWhoseEveryNoteIsLeftOutIsRefused", func(t *testing.T) {
		code, envelope := start(t, "", `{"notes":[{"slug":"held-note"},{"slug":"decision-note"},{"slug":"missing"}]}`)
		refused(t, code, envelope, triageagent.RefusalNoNote, "every listed note is left out")
		want := []triageagent.LeftOut{
			{Slug: "held-note", Why: "the note-to-task row gives the autonomy module no step at its level"},
			{Slug: "decision-note", Why: "it records a decision for a task"},
			{Slug: "missing", Why: "it is no open note on the board"},
		}
		if diff := cmp.Diff(want, envelope.LeftOut); diff != "" {
			t.Errorf("left_out mismatch (-want +got):\n%s", diff)
		}
		if len(shuttle.started) != 0 {
			t.Errorf("starts = %d; want none", len(shuttle.started))
		}
	})

	t.Run("AStartWritesTheRecordAndNamesTheNotesLeftOut", func(t *testing.T) {
		code, envelope := start(t, "", alphaAndHeld)
		want := triageagent.StartOutput{
			OK: true, Strand: "ly:triage", Listing: []string{"alpha"},
			LeftOut: []triageagent.LeftOut{{Slug: "held-note", Why: "the note-to-task row gives the autonomy module no step at its level"}},
		}
		envelope.Report = ""
		if diff := cmp.Diff(want, envelope); code != 0 || diff != "" {
			t.Fatalf("TriageStart() = %d; want 0 and the output (-want +got):\n%s", code, diff)
		}
		record, found, err := triageagent.ReadRecord(recordPath)
		if err != nil || !found {
			t.Fatalf("ReadRecord() = found %t, %v; want the record", found, err)
		}
		if record.Strand != "ly:triage" || !slices.Equal(record.Listing, []string{"alpha"}) || !slices.Equal(record.New, []string{"alpha"}) ||
			len(record.Due) != 0 || record.Level != stopclass.LevelFull || record.Starter != "operator" ||
			!record.Deadline.Equal(now.Add(20*time.Minute)) || len(shuttle.started) != 1 {
			t.Errorf("record = %+v after %d starts; want ly:triage over alpha, new, at full, started by the operator, due in 20m, one start",
				record, len(shuttle.started))
		}
	})

	t.Run("AStartWhileTheRecordStandsIsRefused", func(t *testing.T) {
		shuttle.live = true
		code, envelope := start(t, "", alphaAndHeld)
		refused(t, code, envelope, triageagent.RefusalAgentLive, "wait for its report")
		if err := triageagent.Update(recordPath, "strand-1", func(record *triageagent.Record) { record.Ended = true }); err != nil {
			t.Fatalf("Update() = %v; want nil", err)
		}
		code, envelope = start(t, "", alphaAndHeld)
		refused(t, code, envelope, triageagent.RefusalAgentEnded, "its strand has ended")
		if len(shuttle.started) != 1 {
			t.Errorf("starts = %d; want still 1", len(shuttle.started))
		}
	})

	t.Run("AMachineThatDoesNotOwnThePrimeIsRefused", func(t *testing.T) {
		if err := triageagent.Remove(recordPath); err != nil {
			t.Fatalf("Remove() = %v; want nil", err)
		}
		if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: "elsewhere-machine", Prime: true}); err != nil {
			t.Fatalf("SetOwners() = %v; want nil", err)
		}
		code, envelope := start(t, "", alphaAndHeld)
		refused(t, code, envelope, "", "owned by elsewhere-machine")
	})
}
