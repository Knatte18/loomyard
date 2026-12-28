// hubevents_integration_test.go proves over one real hub pair that the built lym's writing verbs record hub events.
// It covers a board write, a config change, a stop-settling decision call and a goto of a loom and of a batten run.
// It also pins that a run's own status write records no event.

package loomcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// readHubEvents returns every event in the event record of the hub at hubPath, in time order.
func readHubEvents(t *testing.T, hubPath string) []hubevents.Event {
	t.Helper()
	span, err := hubevents.ReadSpan(fabriclayout.BoardDir(hubPath), time.Time{})
	if err != nil {
		t.Fatalf("ReadSpan(%s): %v", hubPath, err)
	}
	return span.Events
}

// requireNewHubEvents fails the test unless the record holds exactly want events beyond the before already read.
// It returns the new events.
func requireNewHubEvents(t *testing.T, hubPath string, before, want int, verb string) []hubevents.Event {
	t.Helper()
	events := readHubEvents(t, hubPath)
	if len(events)-before != want {
		t.Fatalf("after %s the event record holds %d new events; want %d; events: %+v", verb, len(events)-before, want, events[before:])
	}
	return events[before:]
}

// TestHubEvents_WritingVerbsRecordOneEventEach runs the built lym's writing verbs over one real hub pair.
// Each verb appends the events it should and a run's own status write appends none.
// It sets an environment variable, so it does not run in parallel.
func TestHubEvents_WritingVerbsRecordOneEventEach(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv(agentname.StrandNameEnv, "")

	hub := copyHubTemplate(t, pairHubRegistration)
	pair, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("resolve the pair: %v", err)
	}
	exe := lymbin.Build(t)
	worktree := pair.WorktreePath()
	hubPath := pair.HubPath

	const (
		entrySlug = "hub-events-note"
		whyBoard  = "the operator wants the note kept"
		whyConfig = "the friction agent needs longer"
		whyDecide = "the parent settled the open design call"
	)

	// A fresh hub's event record holds the events of its config seeding and nothing else.
	seeded := readHubEvents(t, hubPath)
	for _, event := range seeded {
		if event.Kind != hubevents.KindConfigChange || event.Actor != "hubreconcile" {
			t.Fatalf("a fresh hub's event record holds %+v; want only the config changes of hubreconcile", event)
		}
	}
	base := len(seeded)

	out, code := runLymVerb(t, exe, worktree, "board", "upsert",
		`{"slug":"`+entrySlug+`","title":"A note","kind":"note","labels":["enhancement"],"why":"`+whyBoard+`"}`)
	if code != 0 {
		t.Fatalf("lym board upsert = %d; want 0; output: %s", code, out)
	}
	board, err := boardengine.OpenHub(hubPath)
	if err != nil {
		t.Fatalf("OpenHub: %v", err)
	}
	task, found, err := board.GetTask(entrySlug)
	if err != nil || !found || task.Handle == "" {
		t.Fatalf("GetTask(%s) = handle %q, found %v, err %v; want a found entry with a handle", entrySlug, task.Handle, found, err)
	}
	boardEvents := requireNewHubEvents(t, hubPath, base, 1, "board upsert")
	wantBoard := hubevents.Event{
		Actor: hubevents.ActorOperator,
		Entry: hubevents.Entry{Handle: task.Handle, Slug: entrySlug},
		Kind:  hubevents.KindBoardWrite,
		Why:   whyBoard,
	}
	if got := boardEvents[0]; got.Actor != wantBoard.Actor || got.Entry != wantBoard.Entry || got.Kind != wantBoard.Kind || got.Why != wantBoard.Why {
		t.Errorf("board upsert event = actor %q entry %+v kind %q why %q; want actor %q entry %+v kind %q why %q",
			got.Actor, got.Entry, got.Kind, got.Why, wantBoard.Actor, wantBoard.Entry, wantBoard.Kind, wantBoard.Why)
	}

	out, code = runLymVerb(t, exe, worktree, "config", "loom", "--set", "friction.timeout_min=45", "--why", whyConfig)
	if code != 0 {
		t.Fatalf("lym config loom --set friction.timeout_min=45 = %d; want 0; output: %s", code, out)
	}
	configEvents := requireNewHubEvents(t, hubPath, base+1, 1, "config --set")
	if got := configEvents[0]; got.Kind != hubevents.KindConfigChange || got.Actor != hubevents.ActorOperator || got.Why != whyConfig ||
		!strings.HasPrefix(got.What, "loom.friction.timeout_min ") {
		t.Errorf("config event = actor %q kind %q why %q what %q; want actor %q kind %q why %q what opening %q",
			got.Actor, got.Kind, got.Why, got.What, hubevents.ActorOperator, hubevents.KindConfigChange, whyConfig, "loom.friction.timeout_min ")
	}

	// A tapestry run past its Discussion approval, with an uncommitted record the verb appends to and commits.
	// The run's slug has no board entry, so the verb's copy of the record onto the board writes no event.
	runSlug := seedSlug(pair.WorktreeName)
	seedGoRun(t, pair, shedrun.RecipeTapestry)
	writeStatusFixture(t, shedrun.StatusFile(pair, shedrun.SelfRunID), shedrun.StatusLock(pair, shedrun.SelfRunID), shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: loomshed.NamePlanWrite})
	recordPath := loomengine.DiscussionDecisionRecord(pair)
	if err := os.MkdirAll(filepath.Dir(recordPath), 0o755); err != nil {
		t.Fatalf("create the discussion directory: %v", err)
	}
	record := "# Record\n\n## Goal\n\nG.\n\n## Scope\n\nS.\n\n## Decisions\n\n### First\n\nDecision: a.\n\n" +
		"## Constraints\n\nC.\n\n## Auto-mode assumptions\n\nA.\n\n## Open risks\n\nR.\n\n## Acceptance criteria\n\nK.\n"
	if err := os.WriteFile(recordPath, []byte(record), 0o644); err != nil {
		t.Fatalf("write the decision record: %v", err)
	}
	if err := os.WriteFile(loomengine.DiscussionSupportLog(pair), []byte("# Support log\n"), 0o644); err != nil {
		t.Fatalf("write the support log: %v", err)
	}
	out, code = runLymVerb(t, exe, worktree, "loom", "decision", "add", runSlug,
		"--by", "parent", "--title", "Keep it small", "--decision", "Keep it small.", "--rationale", whyDecide)
	if code != 0 {
		t.Fatalf("lym loom decision add = %d; want 0; output: %s", code, out)
	}
	settleEvents := requireNewHubEvents(t, hubPath, base+2, 1, "decision add")
	if got := settleEvents[0]; got.Kind != hubevents.KindSettle || got.Actor != hubevents.ActorOperator || got.Why != whyDecide ||
		got.Entry != (hubevents.Entry{Slug: runSlug}) || !strings.HasPrefix(got.What, "decision add:") {
		t.Errorf("settle event = actor %q entry %+v kind %q why %q what %q; want actor %q entry slug %q kind %q why %q what opening %q",
			got.Actor, got.Entry, got.Kind, got.Why, got.What, hubevents.ActorOperator, runSlug, hubevents.KindSettle, whyDecide, "decision add:")
	}

	if err := board.SetRunStatus(entrySlug, "running"); err != nil {
		t.Fatalf("SetRunStatus(%s): %v", entrySlug, err)
	}
	requireNewHubEvents(t, hubPath, base+3, 0, "SetRunStatus")

	// A goto by hand records its reason, and one without a reason records an empty one.
	const battenSlug = "hub-events-batten"
	if err := shedrun.WriteSeed(hub.Location, battenSlug, shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("WriteSeed(%s): %v", battenSlug, err)
	}
	writeStatusFixture(t, shedrun.StatusFile(hub.Location, battenSlug), shedrun.StatusLock(hub.Location, battenSlug), shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: battenrecipe.NameRunShed})
	for i, move := range []struct {
		cwd, slug, target, why string
		args                   []string
	}{
		{worktree, runSlug, loomshed.NameDiscussionWrite, "the row must run again",
			[]string{"loom", "goto", "--to", loomshed.NameDiscussionWrite, "--why", "the row must run again"}},
		{hub.PrimeWorktree(), battenSlug, battenrecipe.NameRunShed, "",
			[]string{"batten", "goto", battenSlug, "--to", battenrecipe.NameRunShed}},
	} {
		if out, code := runLymVerb(t, exe, move.cwd, move.args...); code != 0 {
			t.Fatalf("lym %s = %d; want 0; output: %s", strings.Join(move.args, " "), code, out)
		}
		got := requireNewHubEvents(t, hubPath, base+3+i, 1, strings.Join(move.args, " "))[0]
		if got.Kind != hubevents.KindSettle || got.Entry.Slug != move.slug || got.What != "goto "+move.target || got.Why != move.why {
			t.Errorf("goto event = kind %q slug %q what %q why %q; want kind %q slug %q what %q why %q",
				got.Kind, got.Entry.Slug, got.What, got.Why, hubevents.KindSettle, move.slug, "goto "+move.target, move.why)
		}
	}
}
