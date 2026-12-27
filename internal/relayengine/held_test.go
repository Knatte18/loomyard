// held_test.go pins the relay's hold of a run whose halt is stamped `settle: operator`, over a real creel store,
// and the user note it files for a halt on an operator's step.

package relayengine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/relayengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// heldHold is one hold the relay asked for.
type heldHold struct {
	slug, note string
}

// boardNotes answers the relay's `lym board get`, `lym board upsert` and `lym board set-status` of user notes.
// It keeps each note filed with the status it was last set to.
type boardNotes struct {
	t     *testing.T
	notes map[string]map[string]any
	// upserts counts the notes filed.
	upserts int
}

// run answers one of those commands, given as args, and decodes what it prints into envelope.
func (b *boardNotes) run(_ context.Context, envelope any, args ...string) error {
	b.t.Helper()
	printed := map[string]any{"ok": true}
	switch {
	case len(args) == 3 && args[0] == "board" && args[1] == "get":
		printed["task"] = b.notes[args[2]]
	case len(args) == 3 && args[0] == "board" && args[1] == "upsert":
		var fields map[string]any
		if err := json.Unmarshal([]byte(args[2]), &fields); err != nil {
			b.t.Fatalf("the upsert payload %q does not parse: %v", args[2], err)
		}
		slug, _ := fields["slug"].(string)
		b.notes[slug] = fields
		b.upserts++
	case len(args) == 3 && args[0] == "board" && args[1] == "set-status":
		var fields map[string]string
		if err := json.Unmarshal([]byte(args[2]), &fields); err != nil {
			b.t.Fatalf("the set-status payload %q does not parse: %v", args[2], err)
		}
		note, filed := b.notes[fields["slug"]]
		if !filed {
			b.t.Fatalf("the relay set the status of %q, which it never filed", fields["slug"])
		}
		note["status"] = fields["status"]
	default:
		b.t.Fatalf("the relay ran lym %v; want only the board's get, upsert and set-status", args)
	}
	raw, err := json.Marshal(printed)
	if err != nil {
		b.t.Fatalf("json.Marshal(%v) = %v; want nil", printed, err)
	}
	return json.Unmarshal(raw, envelope)
}

func TestRelay_HoldsAHaltOnlyTheOperatorSettles(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	root := t.TempDir()
	store := openRelayStore(t, root)
	stencilsDir := filepath.Join(root, "stencils")
	stencilkit.SeedInto(t, stencilsDir)
	status := relayengine.RunStatus{
		State: shedengine.StateBlocked, Halt: "Holistic-Fix@1",
		Error: "the session's command is refused; way forward: join it with `lym peer join`\nfrom your own terminal",
	}
	var holds []heldHold
	// holdErr is what the next Hold answers, once, and stateErr what the next RunState answers.
	var holdErr, stateErr error
	orchRecorded := false
	// goalProject is the project whose approved goal the run works towards, "" for none.
	goalProject := ""
	takeOver := relayengine.TakeOverPathsAt(filepath.Join(root, "worktree"))
	board := &boardNotes{t: t, notes: map[string]map[string]any{}}
	module := relayengine.New(relayengine.Deps{
		Verb:     board.run,
		Creel:    storeCreel{store: store, sender: creelengine.ProgramSender(relaySender), refuseReplies: new(bool)},
		Sender:   relaySender,
		TakeOver: takeOver,
		Orch:     func() (string, bool) { return orchStrand, orchRecorded },
		Level:    func(string) stopclass.Reading { return stopclass.Reading{Level: stopclass.LevelOff, Read: true} },
		Runs:     func() ([]string, bool) { return []string{runSlug}, true },
		RunState: func(string) (relayengine.RunStatus, bool, error) {
			if err := stateErr; err != nil {
				stateErr = nil
				return relayengine.RunStatus{}, false, err
			}
			return status, true, nil
		},
		GoalProject: func(string) (string, error) { return goalProject, nil },
		StencilsDir: stencilsDir,
		Paths:       relayengine.PathsAt(filepath.Join(root, "worktree")),
		Hold: func(slug, note string) error {
			if err := holdErr; err != nil {
				holdErr = nil
				return err
			}
			holds = append(holds, heldHold{slug, note})
			return nil
		},
	})
	hand := func(line string) {
		t.Helper()
		item := relayengine.Item{Kind: relayengine.KindRunNotice, Slug: runSlug, Line: line, Sender: "ly:DOBBY"}
		if err := module.Hand(context.Background(), item); err != nil {
			t.Fatalf("Hand(%q) = %v; want nil", line, err)
		}
	}
	haltLine := func(class, settle, halt string) string {
		return fmt.Sprintf("p halted; class: %s; settle: %s; halts_at_row: 1; halt: %s; autonomy: off", class, settle, halt)
	}

	tick := func() {
		t.Helper()
		if err := module.Tick(context.Background(), time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)); err != nil {
			t.Fatalf("Tick() = %v; want nil", err)
		}
	}
	// An older build's owed hold over an escalated round is never placed: the takeover sends it to the orch unrelayed.
	if err := os.MkdirAll(takeOver.Dir, 0o755); err != nil {
		t.Fatalf("os.MkdirAll(%q) = %v; want nil", takeOver.Dir, err)
	}
	legacy := `{"held":{"p Code-Review@4":{"slug":"p","note":"round held","escalated":true,"hold_owed":true}}}`
	if err := os.WriteFile(takeOver.RelayPath, []byte(legacy), 0o644); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v; want nil", takeOver.RelayPath, err)
	}
	// With no orch strand recorded the takeover still runs,
	// and the line stays owed until one is.
	tick()
	if len(holds) != 0 {
		t.Fatalf("holds after an older build's escalated entry = %+v; want none", holds)
	}
	assertRemoved(t, takeOver.RelayPath, "an owed escalated line does not hold the takeover back")
	orchRecorded = true
	tick()
	tick()
	legacyMail, err := store.Read(creelengine.StrandSender(orchStrand), "")
	if err != nil {
		t.Fatalf("Read(orch) = %v; want nil", err)
	}
	if err := legacyMail.Ack(); err != nil {
		t.Fatalf("Ack(orch) = %v; want nil", err)
	}
	if len(legacyMail.Messages) != 1 || !strings.HasPrefix(legacyMail.Messages[0].Body, "p: an escalated round") ||
		!strings.HasSuffix(legacyMail.Messages[0].Body, "round held") {
		t.Fatalf("the orch's mail after the takeover = %+v; want one unrelayed line of the escalated round", legacyMail.Messages)
	}

	// A halt on an operator's step, and the same halt's second notice, hold the run once,
	// and the hold names the step.
	hand(haltLine("operator-step", "operator", "Holistic-Fix@1"))
	hand(haltLine("operator-step", "operator", "Holistic-Fix@1"))
	if len(holds) != 1 || holds[0].slug != runSlug ||
		!strings.Contains(holds[0].note, "join it with `lym peer join` from your own terminal") ||
		!strings.Contains(holds[0].note, "lym tender resume p") {
		t.Fatalf("holds = %+v; want one of %s whose note names the operator's step and the command that lifts it", holds, runSlug)
	}
	// The halt files one user note naming the step and the commands that close the note, lift the hold and resume the run.
	// A tick after it files no second one.
	tick()
	const noteSlug = "step-p-holistic-fix-1"
	if got := dobbyengine.OperatorStepNote(runSlug, "Holistic-Fix@1"); got != noteSlug {
		t.Errorf("OperatorStepNote(p, Holistic-Fix@1) = %q; want %q", got, noteSlug)
	}
	note, filed := board.notes[noteSlug]
	if board.upserts != 1 || !filed {
		t.Fatalf("the relay filed %d notes, %v; want one user note %s", board.upserts, board.notes, noteSlug)
	}
	if labels, _ := json.Marshal(note["labels"]); note["kind"] != "note" || string(labels) != `["user"]` {
		t.Errorf("the note's kind and labels = %v, %s; want a note labelled user", note["kind"], labels)
	}
	body, _ := note["body"].(string)
	for _, want := range []string{
		"join it with `lym peer join` from your own terminal",
		"`lym board set-status '{\"slug\":\"step-p-holistic-fix-1\",\"status\":\"done\"}'`",
		"`lym tender resume p`",
		"`lym loom resume`",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the user note's body lacks %q:\n%s", want, body)
		}
	}

	// A halt of another class is held too, under a note naming the halt.
	// The run's status has no step for it.
	hand(haltLine("unnamed", "operator", "Code-Review@5"))
	if len(holds) != 2 || !strings.Contains(holds[1].note, "Code-Review@5") || strings.Contains(holds[1].note, "peer") {
		t.Fatalf("holds after the second halt = %+v; want a second one naming Code-Review@5 and no step", holds)
	}

	// Every notice of a held halt reaches the orch for information only.
	orchMail, err := store.Read(creelengine.StrandSender(orchStrand), "")
	if err != nil {
		t.Fatalf("Read(orch) = %v; want nil", err)
	}
	if len(orchMail.Messages) == 0 {
		t.Fatalf("the orch holds no mail; want the notices of the held halts")
	}
	for _, message := range orchMail.Messages {
		path := message.Body[strings.LastIndex(message.Body, ": ")+2:]
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("os.ReadFile(%q) = %v; want nil", path, err)
		}
		if header, _, _ := strings.Cut(string(raw), "\n"); header != "kind: run-notice; verdict: info" {
			t.Errorf("forward file's first line = %q; want the information verdict", header)
		}
	}

	// A halt the orch settles is not held.
	hand(haltLine("unnamed", "orch", "Code-Review@6"))
	if len(holds) != 2 {
		t.Errorf("holds after a halt stamped settle: orch = %+v; want no new one", holds)
	}

	// A hold that fails is retried by the next tick, and holds the run once.
	holdErr = errors.New("the pause record is locked")
	hand(haltLine("unnamed", "operator", "Code-Review@7"))
	if len(holds) != 2 {
		t.Fatalf("holds after a failed hold = %+v; want no new one", holds)
	}
	tick()
	tick()
	if len(holds) != 3 {
		t.Errorf("holds after the retry = %+v; want one more", holds)
	}

	// A hold another machine's ownership refuses is not retried.
	holdErr = fmt.Errorf("%w: pause refused", relayengine.ErrRunOwnedElsewhere)
	hand(haltLine("unnamed", "operator", "Code-Review@8"))
	tick()
	if len(holds) != 3 {
		t.Errorf("holds after an ownership refusal = %+v; want no retry", holds)
	}
	if board.upserts != 1 {
		t.Errorf("the relay filed %d user notes in all; want only the operator step's one", board.upserts)
	}

	// A halt whose run status does not read at its first notice files its user note once the status reads.
	status.Halt = "Code-Review@9"
	stateErr = errors.New("the status is being written")
	hand(haltLine("operator-step", "operator", "Code-Review@9"))
	if board.upserts != 1 {
		t.Fatalf("the relay filed %d user notes while the status did not read; want 1", board.upserts)
	}
	tick()
	tick()
	if board.upserts != 2 {
		t.Errorf("the relay filed %d user notes after the status read; want 2", board.upserts)
	}

	// An operator's step the run's status does not name still files a note, with what the hand-back said.
	status.Halt, status.Error = "Code-Review@10", "the checkout is locked"
	hand(haltLine("operator-step", "operator", "Code-Review@10"))
	unnamed, _ := board.notes["step-p-code-review-10"]["body"].(string)
	if board.upserts != 3 || !strings.Contains(unnamed, "said: p halted\n") {
		t.Errorf("the relay filed %d user notes, the halt with no step under the body %q; want 3 and the hand-back's words", board.upserts, unnamed)
	}
	if project, filed := board.notes[noteSlug]["project"]; filed {
		t.Errorf("the user note of a run under no goal stands in the project %v; want none", project)
	}

	// Under an approved goal every halt the operator settles files a note, inside the goal's project.
	goalProject, status.Halt = "game", "Code-Review@11"
	hand(haltLine("unnamed", "operator", "Code-Review@11"))
	inGoal := board.notes["step-p-code-review-11"]
	goalBody, _ := inGoal["body"].(string)
	if board.upserts != 4 || inGoal["project"] != "game" || inGoal["goal_need"] != "needed" || strings.Contains(goalBody, "lym tender resume") {
		t.Errorf("the note of a halt under a goal = %v after %d notes; want the fourth, needed in game and leaving the resume to the orch", inGoal, board.upserts)
	}

	// A halt taken up before the goal was approved gets its note, once, at the next notice after the approval.
	goalProject, status.Halt = "", "Code-Review@12"
	hand(haltLine("unnamed", "operator", "Code-Review@12"))
	goalProject = "game"
	hand(haltLine("unnamed", "operator", "Code-Review@12"))
	hand(haltLine("unnamed", "operator", "Code-Review@12"))
	if late := board.notes["step-p-code-review-12"]; board.upserts != 5 || late["project"] != "game" {
		t.Errorf("the note of a halt from before the approval = %v after %d notes; want the fifth, in game", late, board.upserts)
	}
}
