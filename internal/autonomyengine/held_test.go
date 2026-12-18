// held_test.go pins the module's hold of a run whose halt is stamped `settle: operator`, over a real creel store.

package autonomyengine_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// heldHold is one hold the module asked for.
type heldHold struct {
	slug, note string
}

func TestModule_HoldsAHaltOnlyTheOperatorSettles(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	root := t.TempDir()
	store := openModuleStore(t, root)
	stencilsDir := filepath.Join(root, "stencils")
	stencilkit.SeedInto(t, stencilsDir)
	status := autonomyengine.RunStatus{
		State: shedengine.StateBlocked, Halt: "Holistic-Fix@1",
		Error: "the session's command is refused; way forward: approve it with `lym tenter approve`\nfrom your own terminal",
	}
	var holds []heldHold
	// holdErr is what the next Hold answers, once.
	var holdErr error
	module := autonomyengine.New(autonomyengine.Deps{
		Creel:       storeCreel{store: store, sender: creelengine.ProgramSender(moduleSender), refuseReplies: new(bool)},
		Sender:      moduleSender,
		Orch:        func() (string, bool) { return orchStrand, true },
		Level:       func(string) stopclass.Reading { return stopclass.Reading{Level: stopclass.LevelHalts, Read: true} },
		Runs:        func() ([]string, bool) { return []string{runSlug}, true },
		RunState:    func(string) (autonomyengine.RunStatus, bool, error) { return status, true, nil },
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
	})
	hand := func(line string) {
		t.Helper()
		item := autonomyengine.Item{Kind: autonomyengine.KindRunNotice, Slug: runSlug, Line: line, Sender: "ly:DOBBY"}
		if err := module.Hand(context.Background(), item); err != nil {
			t.Fatalf("Hand(%q) = %v; want nil", line, err)
		}
	}
	haltLine := func(class, settle, halt string) string {
		return fmt.Sprintf("p halted; class: %s; settle: %s; halts_at_row: 1; halt: %s; autonomy: halts", class, settle, halt)
	}

	tick := func() {
		t.Helper()
		if err := module.Tick(context.Background(), time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)); err != nil {
			t.Fatalf("Tick() = %v; want nil", err)
		}
	}
	// An older build's owed hold over an escalated round is never placed.
	relayPath := autonomyengine.PathsAt(filepath.Join(root, "worktree")).RelayPath
	if err := os.MkdirAll(filepath.Dir(relayPath), 0o755); err != nil {
		t.Fatalf("os.MkdirAll(%q) = %v; want nil", filepath.Dir(relayPath), err)
	}
	legacy := `{"held":{"p Code-Review@4":{"slug":"p","note":"round held","escalated":true,"hold_owed":true}}}`
	if err := os.WriteFile(relayPath, []byte(legacy), 0o644); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v; want nil", relayPath, err)
	}
	tick()
	if len(holds) != 0 {
		t.Fatalf("holds after an older build's escalated entry = %+v; want none", holds)
	}

	// A halt on an operator's step, and the same halt's second notice, hold the run once, and the hold names the step.
	hand(haltLine("operator-step", "operator", "Holistic-Fix@1"))
	hand(haltLine("operator-step", "operator", "Holistic-Fix@1"))
	if len(holds) != 1 || holds[0].slug != runSlug ||
		!strings.Contains(holds[0].note, "approve it with `lym tenter approve` from your own terminal") ||
		!strings.Contains(holds[0].note, "lym tender resume p") {
		t.Fatalf("holds = %+v; want one of %s whose note names the operator's step and the command that lifts it", holds, runSlug)
	}

	// A halt of another class is held too, under a note naming the halt.
	// The run's status has no step for it.
	hand(haltLine("unnamed", "operator", "Code-Review@5"))
	if len(holds) != 2 || !strings.Contains(holds[1].note, "Code-Review@5") || strings.Contains(holds[1].note, "tenter") {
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
	holdErr = fmt.Errorf("%w: pause refused", autonomyengine.ErrRunOwnedElsewhere)
	hand(haltLine("unnamed", "operator", "Code-Review@8"))
	tick()
	if len(holds) != 3 {
		t.Errorf("holds after an ownership refusal = %+v; want no retry", holds)
	}
}
