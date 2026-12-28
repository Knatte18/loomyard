// handover_test.go pins the module's board path with auto on: the lines its dobby hands it and its intake timer.
// The board's get and remove run in process over a real board;
// the triage and intake starts answer as their verbs print.

package autonomyengine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// pathVerbs answers the module's lym children: the board's get, remove and release-offers over board,
// and the triage and intake starts as their verbs print.
type pathVerbs struct {
	t      *testing.T
	board  *boardengine.Board
	config boardengine.Config
	// triageReplies are the outputs the next triage starts print, in order.
	triageReplies []map[string]any
	// openIssues maps each open issue the intake listing shows to whether it reads untrusted.
	openIssues map[int]bool
	// startFails makes a listing that holds trusted issues print a refusal, as when the agent fails to start.
	startFails bool
	// flood makes the listing print a flood of waiting issues, starting no agent.
	flood bool
	// calls holds every child's args, and payloads each start's payload by verb.
	calls    [][]string
	payloads map[string][]string
}

// run writes into envelope what the lym child args name prints, and records the call and a start's payload.
func (v *pathVerbs) run(_ context.Context, envelope any, args ...string) error {
	v.t.Helper()
	v.calls = append(v.calls, args)
	var printed map[string]any
	switch {
	case slices.Equal(args, []string{"board", "release-offers"}):
		autoOn := func(string) stopclass.Reading { return stopclass.Reading{Level: stopclass.LevelOn, Read: true} }
		plan, err := boardengine.PlanReleases(v.board, v.config, "", autoOn)
		if err != nil {
			v.t.Fatalf("PlanReleases() = %v; want nil", err)
		}
		printed = map[string]any{"ok": true, "offers": plan.Offers, "drafts": plan.Drafts, "parked": plan.Parked}
	case len(args) == 3 && args[1] == "get":
		task, found, err := v.board.GetTask(args[2])
		if err != nil {
			v.t.Fatalf("GetTask(%s) = %v; want nil", args[2], err)
		}
		printed = map[string]any{"ok": true, "task": nil}
		if found {
			printed["task"] = task
		}
	case len(args) == 3 && args[1] == "remove":
		var payload struct {
			Slug string `json:"slug"`
			Why  string `json:"why"`
		}
		if err := json.Unmarshal([]byte(args[2]), &payload); err != nil {
			v.t.Fatalf("the remove payload %s does not read: %v", args[2], err)
		}
		printed = map[string]any{"ok": true}
		if err := v.board.RemoveTask(payload.Slug); err != nil {
			printed = map[string]any{"ok": false, "error": err.Error()}
		}
	case len(args) == 4 && args[1] == "triage" && args[2] == "start":
		v.payloads["triage"] = append(v.payloads["triage"], args[3])
		printed, v.triageReplies = v.triageReplies[0], v.triageReplies[1:]
	case len(args) == 4 && args[1] == "intake" && args[2] == "start":
		v.payloads["intake"] = append(v.payloads["intake"], args[3])
		printed = v.intakeListing(args[3])
	default:
		v.t.Fatalf("the module ran lym %v; want only the board path's verbs", args)
	}
	raw, err := json.Marshal(printed)
	if err != nil {
		v.t.Fatalf("json.Marshal(%v) = %v; want nil", printed, err)
	}
	return json.Unmarshal(raw, envelope)
}

// intakeListing prints what `lym board intake start` prints over the open issues for payload, starting no agent.
func (v *pathVerbs) intakeListing(payload string) map[string]any {
	var leave struct {
		LeaveOut     []int `json:"leave_out"`
		NamedWaiting []int `json:"named_waiting"`
	}
	if err := json.Unmarshal([]byte(payload), &leave); err != nil {
		v.t.Fatalf("the intake payload %s does not read: %v", payload, err)
	}
	issues, waiting, leftOut := []int{}, []int{}, []map[string]any{}
	for _, number := range []int{4, 7} {
		untrusted, open := v.openIssues[number]
		switch {
		case !open:
		case slices.Contains(leave.LeaveOut, number) || (untrusted && slices.Contains(leave.NamedWaiting, number)):
			leftOut = append(leftOut, map[string]any{"number": number, "untrusted": untrusted})
		case untrusted:
			waiting = append(waiting, number)
		default:
			issues = append(issues, number)
		}
	}
	if v.flood {
		return map[string]any{
			"ok": true, "issues": []int{}, "flood": true, "waiting": []int{30, 31, 32, 33, 34},
			"waiting_summary": "21 issues, the first #30, #31, #32, #33, #34", "left_out": leftOut,
		}
	}
	summary := ""
	if len(waiting) > 0 {
		summary = fmt.Sprintf("#%d", waiting[0])
	}
	if len(issues) > 0 && v.startFails {
		return map[string]any{"ok": false, "error": "no window", "waiting": waiting, "waiting_summary": summary, "left_out": leftOut}
	}
	if len(issues) > 0 {
		v.t.Fatalf("the intake listing for %s holds trusted issues %v; this fake starts no agent", payload, issues)
	}
	return map[string]any{"ok": true, "issues": issues, "waiting": waiting, "waiting_summary": summary, "left_out": leftOut}
}

// forwardOf reads the forward file a module mail names, and returns its header line and the whole file.
func forwardOf(t *testing.T, line string) (header, forward string) {
	t.Helper()
	_, path, found := strings.Cut(line, ": ")
	if !found {
		t.Fatalf("the mail %q names no forward file", line)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%s) = %v; want nil", path, err)
	}
	header, _, _ = strings.Cut(string(raw), "\n")
	return header, string(raw)
}

func TestModule_CarriesTheBoardPathWithAutoOn(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	root := t.TempDir()
	boardDir := filepath.Join(root, "board")
	agentRead := "2026-12-10T08:00:00Z"
	boardkit.WriteBoard(t, boardDir,
		`{"id":1,"slug":"done-note","title":"Done","kind":"note","labels":["bug"],"depends_on":[],"revised":"`+agentRead+`"}`,
		`{"id":2,"slug":"waiter","title":"Waiter","kind":"task","labels":["bug"],"depends_on":["done-note"],"status":"draft"}`,
		`{"id":3,"slug":"sketchy","title":"Sketchy","kind":"note","labels":["sketch"],"depends_on":[],"revised":"`+agentRead+`"}`,
		`{"id":4,"slug":"parked-note","title":"Parked","kind":"note","labels":["bug"],"depends_on":[],"revised":"`+agentRead+`","parked":"later"}`,
		`{"id":5,"slug":"edited","title":"Edited","kind":"note","labels":["bug"],"depends_on":[],"revised":"2026-12-10T09:30:00Z"}`,
		`{"id":6,"slug":"kept-by-cell","title":"Kept","kind":"note","labels":["bug"],"depends_on":[],"revised":"`+agentRead+`"}`,
		`{"id":7,"slug":"studied","title":"Studied","kind":"note","labels":["dossier"],"depends_on":[],"revised":"`+agentRead+`"}`,
	)
	config := boardengine.Config{
		Path: boardDir, Readme: "Home.md", DesignPrefix: "proposal-", SkipGit: true, StrandName: moduleSender,
		Types: []boardengine.Label{{Name: "feature"}, {Name: "bug"}},
	}
	board := boardengine.New(config)
	stencilsDir := filepath.Join(root, "stencils")
	stencilkit.SeedInto(t, stencilsDir)

	verbs := &pathVerbs{
		t: t, board: board, config: config, payloads: map[string][]string{},
		openIssues: map[int]bool{4: false, 7: true},
		triageReplies: []map[string]any{
			{"ok": true, "strand": "ly:triage", "report": "r.yaml", "listing": []string{"fresh-a"}, "left_out": []map[string]string{{"slug": "decided", "why": "it records a decision for a task"}}},
			{"ok": false, "error": "a triage agent works its line", "refusal": "agent-live"},
			{"ok": false, "error": "every listed note is left out", "refusal": "no-note", "left_out": []map[string]string{{"slug": "gone", "why": "it is no open note on the board"}}},
			{"ok": false, "error": "no triage agent starts here", "refusal": "worktree-level"},
		},
	}
	const ownOrchStrand = "ly:own:orch"
	var mailed, receivers []string
	worktreeLevel := stopclass.LevelOn
	module := autonomyengine.New(autonomyengine.Deps{
		Sender: moduleSender,
		Mail: func(receiver, line string) error {
			receivers = append(receivers, receiver)
			mailed = append(mailed, line)
			return nil
		},
		Orch:        func() (string, bool) { return orchStrand, true },
		LineOrch:    func() (string, bool) { return ownOrchStrand, true },
		Level:       func() stopclass.Reading { return stopclass.Reading{Level: worktreeLevel, Read: true} },
		Verb:        verbs.run,
		IsSketch:    boardengine.IsSketch,
		IsDossier:   boardengine.IsDossier,
		StencilsDir: stencilsDir,
		Paths:       autonomyengine.PathsAt(filepath.Join(root, "worktree")),
	})
	ctx := context.Background()
	autoOn := stopclass.Reading{Level: stopclass.LevelOn, Read: true}
	operatorCell := func(action stopclass.Action) stopclass.Reading {
		reading := autoOn
		reading.Overrides = map[stopclass.Cell]stopclass.Override{{Action: action, Level: stopclass.LevelOn}: {Verdict: stopclass.VerdictOperator}}
		return reading
	}
	triageLine := func(reading stopclass.Reading, slugs ...string) autonomyengine.Line {
		line := autonomyengine.Line{Kind: autonomyengine.LineTriage, Text: "[dobby triage] " + strings.Join(slugs, ", "), Reading: reading}
		for _, slug := range slugs {
			line.Notes = append(line.Notes, autonomyengine.LineNote{Slug: slug, New: true})
		}
		return line
	}
	hand := func(line autonomyengine.Line, want autonomyengine.Outcome) {
		t.Helper()
		got := module.Hand(ctx, line)
		if got.Kind != want.Kind || !slices.Equal(got.LeftOut, want.LeftOut) || got.Err != nil {
			t.Errorf("Hand(%s %q) = %+v; want %+v", line.Kind, line.Text, got, want)
		}
	}

	// A line of notes the module takes starts the agent;
	// the next, while the agent lives, is dropped.
	// One whose start leaves out every note is dropped too, and none of them is mailed.
	hand(triageLine(autoOn, "fresh-a", "decided"), autonomyengine.Outcome{Kind: autonomyengine.OutcomeStarted, LeftOut: []string{"decided"}})
	hand(triageLine(autoOn, "fresh-b"), autonomyengine.Outcome{Kind: autonomyengine.OutcomeDroppedAgentLive})
	hand(triageLine(autoOn, "gone"), autonomyengine.Outcome{Kind: autonomyengine.OutcomeDroppedNoNote, LeftOut: []string{"gone"}})
	wantTriage := []string{
		`{"notes":[{"slug":"fresh-a","new":true},{"slug":"decided","new":true}],"level":"on"}`,
		`{"notes":[{"slug":"fresh-b","new":true}],"level":"on"}`,
		`{"notes":[{"slug":"gone","new":true}],"level":"on"}`,
	}
	if !slices.Equal(verbs.payloads["triage"], wantTriage) {
		t.Errorf("the triage starts' payloads = %v; want %v", verbs.payloads["triage"], wantTriage)
	}
	if len(mailed) != 0 {
		t.Errorf("the module mailed %v over the started and dropped lines; want nothing", mailed)
	}
	// A line whose start is refused over the worktree's own level is put to the operator, worded for the operator.
	refused := triageLine(autoOn, "alpha")
	refused.OperatorText = "[dobby triage] propose alpha to the operator"
	hand(refused, autonomyengine.Outcome{Kind: autonomyengine.OutcomeMailed})
	// A line of notes whose note-to-task cell reads operator runs no start.
	// It reaches the orch with the operator instruction.
	hand(triageLine(operatorCell(stopclass.ActionNoteToTask), "kept"), autonomyengine.Outcome{Kind: autonomyengine.OutcomeMailed})
	// A triage agent's hand-on reaches the orch to settle.
	hand(autonomyengine.Line{Kind: autonomyengine.LineTriageConclusion, Text: "[dobby triage] hand-on"},
		autonomyengine.Outcome{Kind: autonomyengine.OutcomeMailed})

	// An intake conclusion is mailed, and its failed issue is left out of each later listing while it stands open.
	hand(autonomyengine.Line{Kind: autonomyengine.LineIntakeConclusion, Text: "[dobby intake] concluded", FailedIssues: []int{4}},
		autonomyengine.Outcome{Kind: autonomyengine.OutcomeMailed})
	start := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	interval := time.Hour
	tick := func(at time.Time, wantOwes bool) {
		t.Helper()
		got, err := module.Tick(ctx, autonomyengine.TickInput{Now: at, IntakeInterval: interval})
		if err != nil || got.OwesTriageLine != wantOwes {
			t.Errorf("Tick(%s) = %+v, %v; want OwesTriageLine %t and no error", at, got, err, wantOwes)
		}
	}
	tick(start, true)
	// A tick inside the interval lists nothing, and offers the draft whose quiet window has passed.
	tick(start.Add(30*time.Minute), false)
	tick(start.Add(interval), true)
	// Once the failed issue is closed, the listing that no longer shows it drops it, so the next one names it no more.
	delete(verbs.openIssues, 4)
	tick(start.Add(2*interval), true)
	tick(start.Add(3*interval), true)
	// Once the waiting issue is gone from the listing, the memory forgets it.
	// It is then named again by a listing whose agent fails to start, which still owes no triage line.
	delete(verbs.openIssues, 7)
	tick(start.Add(4*interval), true)
	verbs.openIssues[4], verbs.openIssues[7], verbs.startFails = false, true, true
	if got, err := module.Tick(ctx, autonomyengine.TickInput{Now: start.Add(5 * interval), IntakeInterval: interval}); err == nil || got.OwesTriageLine {
		t.Errorf("Tick(%s) over a start that fails = %+v, %v; want no owed line and the start's error", start.Add(5*interval), got, err)
	}
	// A flood is named once while it lasts;
	// a listing that finds none ends it, so the next flood is named again.
	delete(verbs.openIssues, 4)
	verbs.startFails, verbs.flood = false, true
	tick(start.Add(6*interval), true)
	tick(start.Add(7*interval), true)
	verbs.flood = false
	tick(start.Add(8*interval), true)
	verbs.flood = true
	tick(start.Add(9*interval), true)
	// A start refused after its listing ends the flood too.
	verbs.flood, verbs.startFails, verbs.openIssues[4] = false, true, false
	if _, err := module.Tick(ctx, autonomyengine.TickInput{Now: start.Add(10 * interval), IntakeInterval: interval}); err == nil {
		t.Errorf("Tick(%s) over a start that fails = nil error; want the start's error", start.Add(10*interval))
	}
	verbs.flood = true
	tick(start.Add(11*interval), true)
	wantIntake := []string{
		`{"leave_out":[4]}`, `{"leave_out":[4],"named_waiting":[7]}`, `{"leave_out":[4],"named_waiting":[7]}`, `{"named_waiting":[7]}`,
		`{"named_waiting":[7]}`, `{}`, `{"named_waiting":[7]}`, `{"named_waiting":[7]}`, `{"named_waiting":[7]}`, `{"named_waiting":[7]}`,
		`{"named_waiting":[7]}`, `{"named_waiting":[7]}`,
	}
	if !slices.Equal(verbs.payloads["intake"], wantIntake) {
		t.Errorf("the intake starts' payloads = %v; want %v", verbs.payloads["intake"], wantIntake)
	}

	// A tidy report that lists no removal is mailed with nothing removed, before any other report has a memory.
	noneReport := filepath.Join(root, "tidy-none.md")
	if err := os.WriteFile(noneReport, []byte("# Board tidy\n\n## Removals\n\n- none\n"), 0o644); err != nil {
		t.Fatalf("os.WriteFile(%s) = %v; want nil", noneReport, err)
	}
	hand(autonomyengine.Line{Kind: autonomyengine.LineTidy, Text: "board tidy after 1 landing: report " + noneReport, ReportPath: noneReport},
		autonomyengine.Outcome{Kind: autonomyengine.OutcomeMailed})
	// One that also says it leaves nothing to decide is mailed to no one, however often it is handed.
	unasked := filepath.Join(root, "tidy-unasked.md")
	if err := os.WriteFile(unasked, []byte("# Board tidy\n\n## Removals\n\n- none\n\n## Left to decide\n\n- none\n"), 0o644); err != nil {
		t.Fatalf("os.WriteFile(%s) = %v; want nil", unasked, err)
	}
	for range 2 {
		hand(autonomyengine.Line{Kind: autonomyengine.LineTidy, Text: "board tidy after 1 landing: report " + unasked, ReportPath: unasked},
			autonomyengine.Outcome{Kind: autonomyengine.OutcomeNothingAsked})
	}
	// Anything a report holds under either heading asks, in whatever form it stands there.
	for _, tt := range []struct {
		name string
		body string
		want bool
	}{
		{"nothing-asked", "# Board tidy\n\nAmended `x`.\n\n## Removals\n\n- none\n\n## Left to decide\n\n- none\n", true},
		{"matter-left", "# Board tidy\n\n## Removals\n\n- none\n\n## Left to decide\n\n- `x` changes scope\n", false},
		{"removal", "# Board tidy\n\n## Removals\n\n- `y` revised `2026-10-25T12:00:00Z` commit `abc123`\n\n## Left to decide\n\n- none\n", false},
		{"removal-under-another-marker", "# Board tidy\n\n## Removals\n\n* `y` revised `2026-10-25T12:00:00Z` commit `abc123`\n\n## Left to decide\n\n- none\n", false},
		{"matter-under-a-subheading", "# Board tidy\n\n## Removals\n\n- none\n\n## Left to decide\n\n- none\n\n### Scope\n\n- `x` changes scope\n", false},
	} {
		path := filepath.Join(root, "tidy-"+tt.name+".md")
		if err := os.WriteFile(path, []byte(tt.body), 0o644); err != nil {
			t.Fatalf("os.WriteFile(%s) = %v; want nil", path, err)
		}
		if got := autonomyengine.TidyReportAsksNothing(path); got != tt.want {
			t.Errorf("TidyReportAsksNothing(%s) = %t; want %t", tt.name, got, tt.want)
		}
	}
	// The tidy report's removals: only the unchanged plain note goes,
	// and its waiter no longer waits on it.
	report := filepath.Join(root, "tidy.md")
	body := "# Board tidy\n\nAmended `other`.\n\n## Removals\n\n" +
		"- `done-note` revised `" + agentRead + "` commit `abc123`\n" +
		"- `sketchy` revised `" + agentRead + "` commit `abc123`\n" +
		"- `parked-note` revised `" + agentRead + "` commit `abc123`\n" +
		"- `edited` revised `" + agentRead + "` commit `abc123`\n" +
		"- `kept-by-cell` revised `" + agentRead + "` commit `abc123`\n" +
		"- `studied` revised `" + agentRead + "` commit `abc123`\n" +
		"\n## Left to decide\n\n- none\n"
	if err := os.WriteFile(report, []byte(body), 0o644); err != nil {
		t.Fatalf("os.WriteFile(%s) = %v; want nil", report, err)
	}
	readings := map[string]stopclass.Reading{
		"done-note": autoOn, "sketchy": autoOn, "parked-note": autoOn, "edited": autoOn, "studied": autoOn,
		"kept-by-cell": operatorCell(stopclass.ActionTidyRemoveNote),
	}
	tidyLine := autonomyengine.Line{Kind: autonomyengine.LineTidy, Text: "board tidy after 3 landings: report " + report, ReportPath: report, NoteReadings: readings}
	hand(tidyLine, autonomyengine.Outcome{Kind: autonomyengine.OutcomeMailed})
	// The same report handed again, as after a failed write of the dobby's state, is answered mailed with no second mail.
	hand(tidyLine, autonomyengine.Outcome{Kind: autonomyengine.OutcomeMailed})
	for slug, wantKept := range map[string]bool{"done-note": false, "sketchy": true, "parked-note": true, "edited": true, "kept-by-cell": true, "studied": true} {
		if _, kept, err := board.GetTask(slug); err != nil || kept != wantKept {
			t.Errorf("GetTask(%s) = kept %t, %v; want kept %t", slug, kept, err, wantKept)
		}
	}
	if _, deps := statusOf(t, board, "waiter"); len(deps) != 0 {
		t.Errorf("waiter depends_on = %v; want the removed note dropped", deps)
	}

	wantMails := []struct {
		receiver string
		header   string
		quoted   string
	}{
		{ownOrchStrand, "kind: triage; verdict: operator", "[dobby triage] propose alpha to the operator; the triage agent did not start: no triage agent starts here"},
		{ownOrchStrand, "kind: triage; verdict: operator", "[dobby triage] kept"},
		{ownOrchStrand, "kind: triage; verdict: orch", "[dobby triage] hand-on"},
		{orchStrand, "kind: intake; verdict: orch", "[dobby intake] concluded"},
		{orchStrand, "kind: intake; verdict: orch", "#7"},
		{orchStrand, "kind: draft-offer; verdict: orch", "draft task waiter can be released"},
		{orchStrand, "kind: intake; verdict: orch", "#7"},
		{orchStrand, "kind: intake; verdict: orch", "a flood of issues waits for the operator's vetting, left open on GitHub and off the board: 21 issues, the first #30"},
		{orchStrand, "kind: intake; verdict: orch", "a flood of issues waits for the operator's vetting, left open on GitHub and off the board: 21 issues, the first #30"},
		{orchStrand, "kind: intake; verdict: orch", "a flood of issues waits for the operator's vetting, left open on GitHub and off the board: 21 issues, the first #30"},
		{orchStrand, "kind: tidy; verdict: orch", "the module removed: none; it skipped: none"},
		{orchStrand, "kind: tidy; verdict: orch", "the module removed: `done-note` (commit abc123); it skipped: " +
			"`edited` (it was revised after the board-tidy agent read it), " +
			"`kept-by-cell` (the tidy-remove-note row gives the autonomy module no removal at its level), " +
			"`parked-note` (it is parked), `sketchy` (it is a Sketch), `studied` (it is a dossier)"},
	}
	if len(mailed) != len(wantMails) {
		t.Fatalf("the module mailed %d lines: %v; want %d", len(mailed), mailed, len(wantMails))
	}
	reach, err := stencilstore.Read(stencilsDir, "autonomy-reach-board-and-slack")
	if err != nil {
		t.Fatalf("stencilstore.Read(the board-and-slack reach) = %v; want nil", err)
	}
	for i, want := range wantMails {
		header, forward := forwardOf(t, mailed[i])
		if receivers[i] != want.receiver {
			t.Errorf("mail %d went to %s; want %s", i, receivers[i], want.receiver)
		}
		if header != want.header || !strings.Contains(forward, want.quoted) || !strings.Contains(forward, "Message from "+moduleSender) {
			t.Errorf("mail %d reads:\n%s\nwant header %q, the quote %q and the module as its sender", i, forward, want.header, want.quoted)
		}
		if i == 0 && !strings.Contains(forward, strings.TrimSpace(stencil.StripLeadingComment(string(reach)))) {
			t.Errorf("the operator mail reads:\n%s\nwant it to name the board-and-slack channel auto on gives", forward)
		}
	}

	// With auto off the module runs no child, mails nothing and leaves each line not sent.
	worktreeLevel = stopclass.LevelOff
	calls, mails := len(verbs.calls), len(mailed)
	if got := module.Hand(ctx, triageLine(autoOn, "fresh-c")); got.Kind != autonomyengine.OutcomeNotSent {
		t.Errorf("Hand(triage) with auto off = %+v; want not sent", got)
	}
	tick(start.Add(12*interval), false)
	if len(verbs.calls) != calls || len(mailed) != mails {
		t.Errorf("with auto off the module ran %v and mailed %v; want nothing", verbs.calls[calls:], mailed[mails:])
	}
}
