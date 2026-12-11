// held_test.go pins the module's hold of a run held under an accept-held@full override, over a real creel store.

package autonomyengine_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// heldHold is one hold the module asked for.
type heldHold struct {
	slug, note string
}

func TestModule_HoldsARoundTheTableHoldsAtFull(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	root := t.TempDir()
	store := openModuleStore(t, root)
	stencilsDir := filepath.Join(root, "stencils")
	stencilkit.SeedInto(t, stencilsDir)
	level := stopclass.LevelFull
	reading := func() stopclass.Reading {
		return stopclass.Reading{
			Level: level, Read: true,
			Overrides: map[stopclass.Cell]stopclass.Override{
				{Action: stopclass.ActionAcceptHeld, Level: stopclass.LevelFull}: {Verdict: stopclass.VerdictHeld},
			},
		}
	}
	facts := shedadapters.EscalationFacts{Round: 4, Cause: shedadapters.EscalationBudget, ContinueSpent: true, OpenBlocking: []string{"F1"}}
	var holds []heldHold
	var slackLines []string
	// holdErr is what the next Hold answers, once.
	var holdErr error
	module := autonomyengine.New(autonomyengine.Deps{
		Creel:       storeCreel{store: store, sender: creelengine.ProgramSender(moduleSender), refuseReplies: new(bool)},
		Sender:      moduleSender,
		Orch:        func() (string, bool) { return orchStrand, true },
		Level:       func(string) stopclass.Reading { return reading() },
		Runs:        func() ([]string, bool) { return []string{runSlug}, true },
		StencilsDir: stencilsDir,
		Paths:       autonomyengine.PathsAt(filepath.Join(root, "worktree")),
		Hold: func(slug, note string) error {
			if err := holdErr; err != nil {
				holdErr = nil
				return err
			}
			holds = append(holds, heldHold{slug, note})
			return nil
		},
		Slack: func(_ context.Context, line string) error {
			slackLines = append(slackLines, line)
			return nil
		},
		HeldRound: func(string) (string, bool, error) {
			note, held := arbiterstop.RoundHeld(reading(), facts)
			return note, held, nil
		},
	})
	hand := func(line string) {
		t.Helper()
		item := autonomyengine.Item{
			Kind: autonomyengine.KindRunNotice, Slug: runSlug, Line: line, Sender: "ly:DOBBY",
			Direct: func() error { t.Errorf("Hand(%q) posted directly; want the module to take it", line); return nil },
		}
		if err := module.Hand(context.Background(), item); err != nil {
			t.Fatalf("Hand(%q) = %v; want nil", line, err)
		}
	}
	handOn := "Run p stopped with a question; stop report r.md. Question: no option is open. Answer briefly, then continue your task." +
		"; class: budget-escalation; settle: orch; halts_at_row: 1; halt: Code-Review@3; autonomy: full"

	// The arbiter's hand-on, and the same halt's second notice, hold the run once and post one held line.
	hand(handOn)
	hand(handOn)
	if len(holds) != 1 || holds[0].slug != runSlug || !strings.Contains(holds[0].note, "F1") {
		t.Fatalf("holds = %+v; want one of %s whose note names F1", holds, runSlug)
	}
	if want := "[operator] held p: " + holds[0].note; !slices.Equal(slackLines, []string{want}) {
		t.Errorf("Slack lines = %q; want [%q]", slackLines, want)
	}

	// A halt stamped settle: operator is held, and no further line goes to Slack.
	hand("p halted at Code-Review: hard cap; class: review-escalation; settle: operator; halts_at_row: 3; halt: Code-Review@5")
	if len(holds) != 2 || len(slackLines) != 1 || !strings.Contains(holds[1].note, "F1") {
		t.Fatalf("after the settle: operator halt: holds %+v, Slack lines %q; want a second hold naming F1 and no new line", holds, slackLines)
	}

	// Every notice of a held halt reaches the orch for information only.
	orchMail, err := store.Read(creelengine.StrandSender(orchStrand), "")
	if err != nil {
		t.Fatalf("Read(orch) = %v; want nil", err)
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

	tick := func() {
		t.Helper()
		if err := module.Tick(context.Background(), time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)); err != nil {
			t.Fatalf("Tick() = %v; want nil", err)
		}
	}
	// A hold that fails is retried by the next tick, and its held line goes out once.
	holdErr = errors.New("the pause record is locked")
	hand(strings.Replace(handOn, "Code-Review@3", "Code-Review@7", 1))
	if len(holds) != 2 {
		t.Fatalf("holds after a failed hold = %+v; want no new one", holds)
	}
	tick()
	tick()
	if len(holds) != 3 || len(slackLines) != 2 {
		t.Errorf("after the retry: holds %+v, Slack lines %q; want one more hold and one more line", holds, slackLines)
	}

	// A hold another machine's ownership refuses is not retried.
	holdErr = fmt.Errorf("%w: pause refused", autonomyengine.ErrRunOwnedElsewhere)
	hand(strings.Replace(handOn, "Code-Review@3", "Code-Review@8", 1))
	tick()
	if len(holds) != 3 {
		t.Errorf("holds after an ownership refusal = %+v; want no retry", holds)
	}

	// At halts the row gives lym no hold.
	level = stopclass.LevelHalts
	hand("p halted at Code-Review: hard cap; class: review-escalation; settle: operator; halts_at_row: 3; halt: Code-Review@9")
	if len(holds) != 3 {
		t.Errorf("holds at halts = %+v; want no new hold", holds)
	}
}
