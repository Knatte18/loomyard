package loomcli

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// circlingFake is a test double whose status and record outcome the test sets; it counts the records made.
type circlingFake struct {
	status    shedengine.Status
	found     bool
	statusErr error
	round     int
	cause     shedadapters.EscalationCause
	recordErr error
	// subdirErr, when set, makes the Bouncer lookup fail.
	subdirErr error
	// latest and latestErr are the latest round; hardCap and raise are the cap and raising route, a zero cap meaning none.
	latest    int
	latestErr error
	// pending is whether the latest round carries an escalation no decision has answered.
	pending    bool
	pendingErr error
	hardCap    int
	raise      string
	hardCapErr error
	records    []string
	// acceptErr is what the Finalize acceptance returns; accepted records the row entry of each acceptance.
	acceptErr error
	accepted  []int
	// autonomy is the run's level, empty reading off.
	autonomy dobbyengine.AutonomyLevel
	// unread makes the level not read: it answers off with read false.
	unread bool
	// overrides are the cell overrides read with the level.
	overrides map[stopclass.Cell]stopclass.Override
	// unreadPlaces are the places that may hold overrides but did not read.
	unreadPlaces []stopclass.UnreadPlace
	// facts, factsFound and factsErr are what the escalation facts read returns.
	facts      shedadapters.EscalationFacts
	factsFound bool
	factsErr   error
	// subdirFacts, when set, holds the facts of each run subdirectory whose latest round is escalated, in place of facts.
	subdirFacts map[string]shedadapters.EscalationFacts
	// fixFindings and fixFindingsErr are what the read of Finalize's open fix review findings returns.
	fixFindings    []string
	fixFindingsErr error
	// arbiterCaller makes the caller the run's arbiter; arbiterCallerErr is the failure to tell.
	// arbiterMarker makes a marker with a deadline of arbiterDeadline stand, and arbiterPastDeadline moves the clock past it.
	// arbiterErr is the failure of the marker read.
	arbiterCaller       bool
	arbiterCallerErr    error
	arbiterMarker       bool
	arbiterPastDeadline bool
	arbiterErr          error
	// endErr fails the end of the arbiter's attempt; ended lists each attempt the verb ended.
	// concluded is the verdict the ended attempt had concluded on before the end, empty for none.
	// wantEnded is the attempt the verb must have ended, 0 for none.
	endErr    error
	concluded string
	ended     []int
	wantEnded int
	// withdrawn makes the recorded decision gone once the attempt is ended; pendingReadErr fails that read.
	withdrawn      bool
	pendingReadErr error
	// wantRecords is the records a refused verb must have made, none unless a row sets it.
	wantRecords int
	// extraRound asks the verb for the segment's extra round; granted is the grant the segment already holds.
	// grants counts the grants the verb records, each of which raises the cap by one more round.
	extraRound bool
	granted    int
	grants     int
	// wantGrants is the grants a refused verb must have recorded, none unless a row sets it.
	wantGrants int
}

// The files an accept-held override is read from: the beam's own beam.yaml and the prime's Bolt beam.yaml.
const (
	beamBeamFile = "/hub/task-a/beam.yaml"
	boltBeamFile = "/hub/prime/beam.yaml"
)

// acceptHeldAtFull is the override in the beam's file that makes the settlement table hold an accept at full autonomy.
var acceptHeldAtFull = map[stopclass.Cell]stopclass.Override{
	{Action: stopclass.ActionAcceptHeld, Level: stopclass.LevelFull}: {Verdict: stopclass.VerdictHeld, Source: beamBeamFile},
}

// acceptHeldAtFullFromBolt is the same override, set in the prime's Bolt file.
var acceptHeldAtFullFromBolt = map[stopclass.Cell]stopclass.Override{
	{Action: stopclass.ActionAcceptHeld, Level: stopclass.LevelFull}: {Verdict: stopclass.VerdictHeld, Source: boltBeamFile},
}

// arbiterDeadline is the deadline of the marker circlingFake stands when arbiterMarker is set.
var arbiterDeadline = time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

func (f *circlingFake) deps() circlingDeps {
	bouncerSubdir := loomrecipe.BouncerRunSubdir
	if f.subdirErr != nil {
		bouncerSubdir = func(string) (string, bool, error) { return "", false, f.subdirErr }
	}
	return circlingDeps{
		readStatus:    func() (shedengine.Status, bool, error) { return f.status, f.found, f.statusErr },
		bouncerSubdir: bouncerSubdir,
		record: func(subdir string, d shedadapters.CirclingDecision, inScope []string) (int, shedadapters.EscalationCause, error) {
			if f.recordErr != nil {
				return 0, "", f.recordErr
			}
			record := subdir + ":" + string(d)
			if len(inScope) > 0 {
				record += ":" + strings.Join(inScope, ",")
			}
			f.records = append(f.records, record)
			return f.round, f.cause, nil
		},
		latestRound:       func(string) (int, error) { return f.latest, f.latestErr },
		escalationPending: func(string) (bool, error) { return f.pending, f.pendingErr },
		hardCap:           func(string) (int, string, error) { return f.hardCap, f.raise, f.hardCapErr },
		grantedRounds:     func(string) (int, error) { return f.granted + f.grants, nil },
		grantExtraRound: func(string) (int, error) {
			f.grants++
			return f.round, nil
		},
		extraRound: f.extraRound,
		acceptFinalize: func(entry int) error {
			if f.acceptErr != nil {
				return f.acceptErr
			}
			f.accepted = append(f.accepted, entry)
			return nil
		},
		autonomy: func() (stopclass.Reading, error) {
			return stopclass.Reading{Level: cmp.Or(f.autonomy, dobbyengine.AutonomyOff), Read: !f.unread, Overrides: f.overrides, Unread: f.unreadPlaces}, nil
		},
		primeBeamFile: boltBeamFile,
		escalationFacts: func(subdir string) (shedadapters.EscalationFacts, bool, error) {
			if f.subdirFacts != nil {
				facts, found := f.subdirFacts[subdir]
				return facts, found, nil
			}
			return f.facts, f.factsFound, f.factsErr
		},
		fixReviewFindings: func(int) ([]string, error) { return f.fixFindings, f.fixFindingsErr },
		arbiterCaller:     f.arbiterCaller,
		arbiterCallerErr:  f.arbiterCallerErr,
		arbiterHold: func() (loomengine.ArbiterMarker, bool, error) {
			return loomengine.ArbiterMarker{Attempt: 2, Deadline: arbiterDeadline}, f.arbiterMarker, f.arbiterErr
		},
		endArbiterAttempt: func(marker loomengine.ArbiterMarker) (string, error) {
			if f.endErr != nil {
				return "", f.endErr
			}
			f.ended = append(f.ended, marker.Attempt)
			return f.concluded, nil
		},
		decisionPending: func(string) (bool, error) { return !f.withdrawn, f.pendingReadErr },
		now: func() time.Time {
			if f.arbiterPastDeadline {
				return arbiterDeadline.Add(time.Minute)
			}
			return arbiterDeadline.Add(-time.Minute)
		},
	}
}

func awaitingAt(row string) shedengine.Status {
	return shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: row}
}

func TestCirclingVerb_Records(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	escalated := func(round int, cause shedadapters.EscalationCause) circlingFake {
		return circlingFake{status: awaitingAt(loomshed.NamePlanBouncer), found: true, round: round, cause: cause}
	}
	belowCap := escalated(3, shedadapters.EscalationCircling)
	belowCap.latest, belowCap.hardCap = 3, 4
	acceptAtCap := escalated(4, shedadapters.EscalationHardCap)
	acceptAtCap.latest, acceptAtCap.hardCap = 4, 4
	// withFacts sets the run's autonomy level and the escalation facts a round at the Bouncer holds.
	withFacts := func(f circlingFake, level dobbyengine.AutonomyLevel, facts shedadapters.EscalationFacts) circlingFake {
		f.autonomy, f.facts, f.factsFound = level, facts, true
		return f
	}
	openBlocking := shedadapters.EscalationFacts{Round: 3, Cause: shedadapters.EscalationBudget, OpenBlocking: []string{"f1"}}
	acceptOnOverBlocking := withFacts(escalated(3, shedadapters.EscalationBudget), dobbyengine.AutonomyHalts, openBlocking)
	acceptOffOverBlocking := withFacts(escalated(3, shedadapters.EscalationBudget), dobbyengine.AutonomyOff, openBlocking)
	fullContinue := withFacts(escalated(3, shedadapters.EscalationBudget), dobbyengine.AutonomyFull, openBlocking)
	fullClean := withFacts(escalated(2, shedadapters.EscalationDecision), dobbyengine.AutonomyFull, shedadapters.EscalationFacts{Round: 2, Cause: shedadapters.EscalationDecision})
	arbiterHolding := escalated(2, shedadapters.EscalationDecision)
	arbiterHolding.arbiterCaller, arbiterHolding.arbiterMarker = true, true
	arbiterExpired := escalated(2, shedadapters.EscalationDecision)
	arbiterExpired.arbiterMarker, arbiterExpired.arbiterPastDeadline = true, true
	// parentOverHold is the parent's call while the arbiter's attempt 2 holds the stop, which it ends.
	parentOverHold := escalated(2, shedadapters.EscalationDecision)
	parentOverHold.arbiterMarker, parentOverHold.wantEnded = true, 2
	// parentAfterConclusion is that call where attempt 2 had concluded on its own first and left the decision standing.
	parentAfterConclusion := parentOverHold
	parentAfterConclusion.concluded = loomengine.ArbiterVerdictHandOn
	// parentAfterResume is that call where attempt 2 had concluded first on a resume that applied the decision.
	parentAfterResume := parentOverHold
	parentAfterResume.concluded, parentAfterResume.withdrawn = loomengine.ArbiterVerdictResume, true
	// extraRoundAtCap is a round at full autonomy the Bouncer left to the operator at the hard cap.
	// The verb is asked for the segment's extra round.
	extraRoundAtCap := withFacts(escalated(4, shedadapters.EscalationBudget), dobbyengine.AutonomyFull,
		shedadapters.EscalationFacts{Round: 4, Cause: shedadapters.EscalationBudget, AtHardCap: true, AwaitsOperator: true, OpenBlocking: []string{"F1"}})
	extraRoundAtCap.latest, extraRoundAtCap.hardCap, extraRoundAtCap.pending, extraRoundAtCap.extraRound = 4, 4, true, true
	tests := []struct {
		name      string
		decision  shedadapters.CirclingDecision
		inScope   []string
		fake      circlingFake
		wantRound float64
		wantCause string
		// wantRecord is the record the verb makes after the plan subdir's prefix.
		wantRecord string
	}{
		{"accept", shedadapters.CirclingAccept, nil, escalated(3, shedadapters.EscalationBudget), 3, "budget", "accept"},
		{"continue", shedadapters.CirclingContinue, nil, escalated(3, shedadapters.EscalationBudget), 3, "budget", "continue"},
		{"continue below the hard cap on a circling escalation", shedadapters.CirclingContinue, nil, belowCap, 3, "circling", "continue"},
		{"accept at the hard cap", shedadapters.CirclingAccept, nil, acceptAtCap, 4, "hard-cap", "accept"},
		{"continue ruling findings in scope", shedadapters.CirclingContinue, []string{"f1", "f3"}, escalated(2, shedadapters.EscalationDecision), 2, "decision", "continue:f1,f3"},
		{"full-autonomy accept of a round with nothing held", shedadapters.CirclingAccept, nil, fullClean, 2, "decision", "accept"},
		{"accept at level halts over open BLOCKING findings", shedadapters.CirclingAccept, nil, acceptOnOverBlocking, 3, "budget", "accept"},
		{"accept at level off over open BLOCKING findings", shedadapters.CirclingAccept, nil, acceptOffOverBlocking, 3, "budget", "accept"},
		{"full-autonomy continue over open BLOCKING findings", shedadapters.CirclingContinue, nil, fullContinue, 3, "budget", "continue"},
		{"the arbiter ruling in scope while it holds the stop", shedadapters.CirclingContinue, []string{"F4"}, arbiterHolding, 2, "decision", "continue:F4"},
		{"another caller once the arbiter's marker is past its deadline", shedadapters.CirclingAccept, nil, arbiterExpired, 2, "decision", "accept"},
		{"the parent's accept while the arbiter holds the stop", shedadapters.CirclingAccept, nil, parentOverHold, 2, "decision", "accept"},
		{"the parent's continue while the arbiter holds the stop", shedadapters.CirclingContinue, nil, parentOverHold, 2, "decision", "continue"},
		{"the parent's accept after the arbiter's attempt concluded first and left it standing", shedadapters.CirclingAccept, nil, parentAfterConclusion, 2, "decision", "accept"},
		{"the parent's accept whose decision the arbiter's earlier resume applied", shedadapters.CirclingAccept, nil, parentAfterResume, 2, "decision", "accept"},
		{"the extra round past the hard cap, ruling a finding in scope", shedadapters.CirclingContinue, []string{"F1"}, extraRoundAtCap, 4, "budget", "continue:F1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := tt.fake
			var out bytes.Buffer
			if code := circlingVerb(&out, "task-a", f.deps(), tt.decision, tt.inScope); code != 0 {
				t.Fatalf("exit = %d, out %s; want 0", code, out.String())
			}
			wantGrants := 0
			if tt.fake.extraRound {
				wantGrants = 1
			}
			if f.grants != wantGrants {
				t.Errorf("grants = %d; want %d", f.grants, wantGrants)
			}
			data := envelope.RequireOK(t, out.String()).Raw
			if data["slug"] != "task-a" || data["decision"] != string(tt.decision) || data["round"] != tt.wantRound || data["cause"] != tt.wantCause || data["resume"] != "lym loom resume" {
				t.Fatalf("envelope = %v; want slug, decision, round %v, cause %s and the resume hint", data, tt.wantRound, tt.wantCause)
			}
			if _, named := data["in_scope"]; named != (tt.inScope != nil) {
				t.Errorf("envelope in_scope present = %v; want %v", named, tt.inScope != nil)
			}
			if want := "plan:" + tt.wantRecord; len(f.records) != 1 || f.records[0] != want {
				t.Fatalf("records = %v; want [%s]", f.records, want)
			}
			var wantEnded []int
			if f.wantEnded != 0 {
				wantEnded = []int{f.wantEnded}
			}
			if !slices.Equal(f.ended, wantEnded) {
				t.Errorf("ended arbiter attempts = %v; want %v", f.ended, wantEnded)
			}
			// An attempt that concluded first is named as such, never as one the verb ended.
			wantKeys := map[string]int{"arbiter_attempt_ended": f.wantEnded, "arbiter_concluded_first": 0}
			if f.concluded != "" {
				wantKeys = map[string]int{"arbiter_attempt_ended": 0, "arbiter_concluded_first": f.wantEnded}
			}
			for key, want := range wantKeys {
				if got, named := data[key]; named != (want != 0) || (named && got != float64(want)) {
					t.Errorf("envelope %s = %v (present %v); want %d, absent for 0", key, got, named, want)
				}
			}
		})
	}
}

// TestRecordCircling asserts that a continue records the findings it names as ruled in scope, and no others.
// A budget escalation at the hard cap admits the ruling only in a segment that holds its extra round.
func TestRecordCircling(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		cause   shedadapters.EscalationCause
		inScope []string
		// grant records the segment's extra round past the hard cap before the continue.
		grant   bool
		wantErr error
	}{
		{name: "RulingFindingsInScope", cause: shedadapters.EscalationDecision, inScope: []string{"D1"}},
		{name: "WithoutARuling", cause: shedadapters.EscalationDecision},
		{name: "RulingFindingsInScopeAtABudgetEscalationWhoseSegmentHoldsAGrant", cause: shedadapters.EscalationBudget, grant: true, inScope: []string{"D1"}},
		{name: "RulingFindingsInScopeAtABudgetEscalationWithNoGrantIsRefused", cause: shedadapters.EscalationBudget, inScope: []string{"D1"}, wantErr: shedadapters.ErrInScopeCause},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reviewsDir := t.TempDir()
			runDir := filepath.Join(reviewsDir, "code")
			if err := os.MkdirAll(runDir, 0o755); err != nil {
				t.Fatalf("MkdirAll(%s) = %v; want nil", runDir, err)
			}
			files := map[string]string{
				"round-1-review.md":     "---\nverdict: APPROVED\nfindings:\n  - id: D1\n    severity: LOW\n    class: decision\n    location: plan.md:4\n    summary: open question\n    fix: settle it\n---\n",
				"round-1-escalation.md": fmt.Sprintf("---\nround: 1\ncause: %s\n---\n", tt.cause),
			}
			for name, content := range files {
				if err := os.WriteFile(filepath.Join(runDir, name), []byte(content), 0o644); err != nil {
					t.Fatalf("WriteFile(%s) = %v; want nil", name, err)
				}
			}
			if tt.grant {
				if _, err := shedadapters.RecordHardCapGrant(runDir, time.Now()); err != nil {
					t.Fatalf("RecordHardCapGrant() = %v; want nil", err)
				}
			}

			round, cause, err := recordCircling(reviewsDir)("code", shedadapters.CirclingContinue, tt.inScope)

			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("record(code, continue, %v) error = %v; want %v", tt.inScope, err, tt.wantErr)
				}
				if got, err := shedadapters.InScopeFindings(runDir, 1); err != nil || got != nil {
					t.Errorf("InScopeFindings() = %v, %v; want no ruling recorded", got, err)
				}
				return
			}
			if err != nil || round != 1 || cause != tt.cause {
				t.Fatalf("record(code, continue, %v) = %d, %q, %v; want 1, %q, nil", tt.inScope, round, cause, err, tt.cause)
			}
			if got, err := shedadapters.InScopeFindings(runDir, 1); err != nil || !slices.Equal(got, tt.inScope) {
				t.Errorf("InScopeFindings() = %v, %v; want %v", got, err, tt.inScope)
			}
		})
	}
}

// blockedAtFinalize is a run halted at Finalize as its second row entry: one earlier row ran before it.
func blockedAtFinalize() shedengine.Status {
	return shedengine.Status{
		State:           shedengine.StateBlocked,
		CurrentProducer: loomshed.NameFinalize,
		History:         []shedengine.HistoryEntry{{Producer: loomshed.NamePRReview, Outcome: shedengine.Done}, {Producer: loomshed.NameFinalize, Outcome: shedengine.Stuck}},
	}
}

// TestCirclingVerb_AcceptsFinalizeFixReviewHalt pins one behavior:
// accept at a run halted at Finalize records the acceptance for Finalize's current row entry and no Bouncer decision.
// Open fix review findings stop it only where the settlement table holds the accept.
// That is under an accept-held@full override and at an unread level.
func TestCirclingVerb_AcceptsFinalizeFixReviewHalt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		fake circlingFake
	}{
		{"autonomy off", circlingFake{status: blockedAtFinalize(), found: true}},
		{"full autonomy with no open findings", circlingFake{status: blockedAtFinalize(), found: true, autonomy: dobbyengine.AutonomyFull}},
		{"full autonomy over open findings with no override", circlingFake{status: blockedAtFinalize(), found: true, autonomy: dobbyengine.AutonomyFull, fixFindings: []string{"f1: unchecked error"}}},
		{"unread level with no open findings", circlingFake{status: blockedAtFinalize(), found: true, unread: true}},
		{"level halts over open findings", circlingFake{status: blockedAtFinalize(), found: true, autonomy: dobbyengine.AutonomyHalts, fixFindings: []string{"f1: unchecked error"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := tt.fake
			var out bytes.Buffer

			if code := circlingVerb(&out, "task-a", f.deps(), shedadapters.CirclingAccept, nil); code != 0 {
				t.Fatalf("exit = %d, out %s; want 0", code, out.String())
			}

			data := envelope.RequireOK(t, out.String()).Raw
			if data["slug"] != "task-a" || data["decision"] != "accept" || data["row"] != loomshed.NameFinalize || data["resume"] != "lym loom resume" {
				t.Errorf("envelope = %v; want slug, decision accept, row Finalize and the resume hint", data)
			}
			if len(f.accepted) != 1 || f.accepted[0] != 1 || len(f.records) != 0 {
				t.Errorf("Finalize acceptances = %v, Bouncer records = %v; want one for row entry 1 and none", f.accepted, f.records)
			}
		})
	}
}

// pastAcceptedRound is a run in state at row after its Code-Bouncer round 3 was accepted, with facts reading decision.
func pastAcceptedRound(state shedengine.State, row string, decision shedadapters.CirclingDecision) circlingFake {
	return circlingFake{
		status: shedengine.Status{State: state, CurrentProducer: row, History: []shedengine.HistoryEntry{
			{Producer: loomshed.NameCodeBouncer, Outcome: shedengine.Done}, {Producer: row, Outcome: shedengine.Done},
		}},
		found:      true,
		facts:      shedadapters.EscalationFacts{Round: 3, Cause: shedadapters.EscalationBudget, Decision: decision},
		factsFound: true,
	}
}

// TestCirclingVerb_AnswersALateAcceptOnASettledRound pins one behavior:
// an accept on a run that left the round it escalated, once that round was accepted, answers ok as settled.
// It records nothing.
func TestCirclingVerb_AnswersALateAcceptOnASettledRound(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		fake circlingFake
	}{
		{"running past the round", pastAcceptedRound(shedengine.StateRunning, loomshed.NamePRReview, shedadapters.CirclingAccept)},
		{"awaiting at a later row that is no Bouncer", pastAcceptedRound(shedengine.StateAwaiting, loomshed.NameFinalize, shedadapters.CirclingAccept)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := tt.fake
			var out bytes.Buffer

			if code := circlingVerb(&out, "task-a", f.deps(), shedadapters.CirclingAccept, nil); code != 0 {
				t.Fatalf("exit = %d, out %s; want 0", code, out.String())
			}

			data := envelope.RequireOK(t, out.String()).Raw
			if data["settled"] != true || data["row"] != loomshed.NameCodeBouncer || data["round"] != float64(3) || data["decision"] != "accept" {
				t.Errorf("envelope = %v; want settled true, row %s, round 3 and decision accept", data, loomshed.NameCodeBouncer)
			}
			if _, named := data["resume"]; named {
				t.Errorf("envelope = %v; want no resume hint, since the round needs nothing", data)
			}
			if len(f.records) != 0 || len(f.accepted) != 0 {
				t.Errorf("records = %v, Finalize acceptances = %v; want none", f.records, f.accepted)
			}
		})
	}
}

func TestCirclingVerb_Refusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const loomRaise = `run "lym config loom --set review.hard_max_bounces=<n>" in the task worktree`
	const localRaise = `run "lym config loom --layer local --set review.hard_max_bounces=<n>" in the task worktree, and correct the task's run_settings with "lym board upsert" too, so a later Seed-Child writes the same value`
	atPlanBouncer := awaitingAt(loomshed.NamePlanBouncer)
	fullAt := func(facts shedadapters.EscalationFacts) circlingFake {
		return circlingFake{status: atPlanBouncer, found: true, autonomy: dobbyengine.AutonomyFull, overrides: acceptHeldAtFull, facts: facts, factsFound: true}
	}
	unreadAt := func(facts shedadapters.EscalationFacts) circlingFake {
		return circlingFake{status: atPlanBouncer, found: true, unread: true, facts: facts, factsFound: true}
	}
	const fullWay = `lym loom circling continue task-a`
	const holdWay = `lym tender pause task-a --hold`
	// extraRoundAt asks for the extra round at the hard cap 4 of a round at level the Bouncer left to the operator.
	// The segment's grant, when grantRound is set, was recorded at grantRound.
	extraRoundAt := func(level dobbyengine.AutonomyLevel, grantRound int) circlingFake {
		facts := shedadapters.EscalationFacts{Round: 4, Cause: shedadapters.EscalationBudget, AtHardCap: true, AwaitsOperator: true, OpenBlocking: []string{"F1"}, GrantRound: grantRound}
		return circlingFake{status: atPlanBouncer, found: true, autonomy: level, facts: facts, factsFound: true, latest: 4, hardCap: 4, pending: true, extraRound: true}
	}
	// extraRoundHeld is a segment that took its extra round at full, whose accept-held cell an override holds.
	extraRoundHeld := extraRoundAt(dobbyengine.AutonomyFull, 3)
	extraRoundHeld.overrides = acceptHeldAtFull
	// grantThenRefused is an open extra round granted at round 4, whose continue is then refused over an in-scope id.
	grantThenRefused := extraRoundAt(dobbyengine.AutonomyFull, 0)
	grantThenRefused.round, grantThenRefused.wantGrants = 4, 1
	grantThenRefused.recordErr = fmt.Errorf("%w: f9, while round 4's decision-class findings are f1", shedadapters.ErrInScopeFinding)
	// newerBouncerUnescalated is a run past an accepted Plan-Bouncer round and a later Code-Bouncer row.
	// The latest round of that Code-Bouncer row holds no escalation.
	newerBouncerUnescalated := circlingFake{
		status: shedengine.Status{State: shedengine.StateRunning, CurrentProducer: loomshed.NamePRReview, History: []shedengine.HistoryEntry{
			{Producer: loomshed.NamePlanBouncer, Outcome: shedengine.Done},
			{Producer: loomshed.NameCodeBouncer, Outcome: shedengine.Done},
			{Producer: loomshed.NamePRReview, Outcome: shedengine.Done},
		}},
		found:       true,
		subdirFacts: map[string]shedadapters.EscalationFacts{"plan": {Round: 2, Cause: shedadapters.EscalationBudget, Decision: shedadapters.CirclingAccept}},
	}
	tests := []struct {
		name string
		// decision defaults to accept.
		decision shedadapters.CirclingDecision
		fake     circlingFake
		want     []string
	}{
		{"no status file", "", circlingFake{}, []string{"no status file"}},
		{"status read failure", "", circlingFake{statusErr: errors.New("boom")}, []string{"re-run the verb"}},
		{"bouncer lookup failure", "", circlingFake{status: atPlanBouncer, found: true, subdirErr: errors.New("recipe broken")}, []string{"rebuild or reinstall lym"}},
		{"record I/O failure", "", circlingFake{status: atPlanBouncer, found: true, recordErr: errors.New("write circling decision: disk full")}, []string{"re-run the verb"}},
		{"running run", "", circlingFake{status: shedengine.Status{State: shedengine.StateRunning, CurrentProducer: loomshed.NamePlanBouncer}, found: true}, []string{"not awaiting"}},
		{"awaiting at Finalize", "", circlingFake{status: awaitingAt(loomshed.NameFinalize), found: true}, []string{"not a review segment's Bouncer row"}},
		{"accept on a run past a round settled by continue", "", pastAcceptedRound(shedengine.StateRunning, loomshed.NamePRReview, shedadapters.CirclingContinue), []string{"not awaiting"}},
		{"accept past a newer Bouncer row whose latest round holds no escalation", "", newerBouncerUnescalated, []string{"not awaiting"}},
		{"continue on a run past an accepted round", shedadapters.CirclingContinue, pastAcceptedRound(shedengine.StateRunning, loomshed.NamePRReview, shedadapters.CirclingAccept), []string{"not awaiting"}},
		{"continue at a Finalize halt", shedadapters.CirclingContinue, circlingFake{status: blockedAtFinalize(), found: true}, []string{"only accept settles fix reviews that ran out of rounds", "lym loom resume", "lym loom circling accept task-a"}},
		{"accept at a Finalize halt on another cause", "", circlingFake{status: blockedAtFinalize(), found: true, acceptErr: landingshed.ErrNoFixReviewHalt}, []string{"not after its fix reviews ran out of rounds"}},
		{"accept at Finalize whose description commit fails", "", circlingFake{status: blockedAtFinalize(), found: true, acceptErr: errors.New("commit: index locked")}, []string{"commit: index locked", "re-run the verb"}},
		{"latest round not escalated", "", circlingFake{status: awaitingAt(loomshed.NameCodeBouncer), found: true, recordErr: shedadapters.ErrNotEscalated}, []string{"is not escalated"}},
		{
			"the parent's call whose end of the arbiter's attempt fails", shedadapters.CirclingContinue,
			circlingFake{status: awaitingAt(loomshed.NameCodeBouncer), found: true, round: 2, arbiterMarker: true, endErr: errors.New("stop strand: boom"), wantRecords: 1},
			[]string{
				"the decision for round 2 at " + loomshed.NameCodeBouncer + " is recorded, but ending the arbiter's attempt 2 failed: stop strand: boom",
				"ends at its deadline 2026-11-30T10:00:00Z", "lym loom resume",
			},
		},
		{
			"the parent's call over an attempt that concluded first and withdrew the decision", shedadapters.CirclingContinue,
			circlingFake{status: awaitingAt(loomshed.NameCodeBouncer), found: true, round: 2, arbiterMarker: true, concluded: loomengine.ArbiterVerdictHandOn, withdrawn: true, wantRecords: 1},
			[]string{
				"the decision for round 2 at " + loomshed.NameCodeBouncer + " was recorded, but the arbiter's attempt 2 concluded before the override, and the arbiter's conclusion withdrew it",
				`record the decision again with "lym loom circling continue task-a"`,
			},
		},
		{
			"the parent's call whose ended attempt was still concluding and withdrew the decision", shedadapters.CirclingContinue,
			circlingFake{status: awaitingAt(loomshed.NameCodeBouncer), found: true, round: 2, arbiterMarker: true, withdrawn: true, wantRecords: 1},
			[]string{
				"was recorded, but the arbiter's attempt 2 was ended, and the arbiter's conclusion withdrew it",
				`record the decision again with "lym loom circling continue task-a"`,
			},
		},
		{
			"the parent's call whose failed end finds the decision no longer pending", shedadapters.CirclingContinue,
			circlingFake{status: awaitingAt(loomshed.NameCodeBouncer), found: true, round: 2, arbiterMarker: true, endErr: errors.New("stop strand: boom"), withdrawn: true, wantRecords: 1},
			[]string{
				"was recorded, but ending the arbiter's attempt 2 failed: stop strand: boom, and it is no longer pending",
				`"lym loom status task-a" shows whether the run moved on`, `record the decision again with "lym loom circling continue task-a"`,
			},
		},
		{
			"the parent's call over an attempt that concluded first whose decision does not read", shedadapters.CirclingContinue,
			circlingFake{status: awaitingAt(loomshed.NameCodeBouncer), found: true, round: 2, arbiterMarker: true, concluded: loomengine.ArbiterVerdictHandOn, pendingReadErr: errors.New("decode decision: boom"), wantRecords: 1},
			[]string{"whether the decision still stands could not be read: decode decision: boom", "re-run the verb"},
		},
		{
			"continue from the arbiter whose marker is past its deadline", shedadapters.CirclingContinue,
			circlingFake{status: awaitingAt(loomshed.NameCodeBouncer), found: true, arbiterCaller: true, arbiterMarker: true, arbiterPastDeadline: true},
			[]string{"no arbiter attempt holds the stop at " + loomshed.NameCodeBouncer},
		},
		{
			"geometry unreadable for a strand caller", "",
			circlingFake{status: atPlanBouncer, found: true, arbiterCallerErr: errors.New("read geometry: boom")},
			[]string{"read the run's reed geometry to tell whether the caller is the run's arbiter: read geometry: boom", "re-run the verb"},
		},
		{
			"continue from the arbiter once its hold ended", shedadapters.CirclingContinue,
			circlingFake{status: awaitingAt(loomshed.NameCodeBouncer), found: true, arbiterCaller: true},
			[]string{"no arbiter attempt holds the stop at " + loomshed.NameCodeBouncer, "hand the stop on in your verdict"},
		},
		{"arbiter marker unreadable", "", circlingFake{status: atPlanBouncer, found: true, arbiterErr: errors.New("decode marker: boom")}, []string{"read the run's arbiter marker: decode marker: boom", "re-run the verb"}},
		{"malformed escalation record", "", circlingFake{status: atPlanBouncer, found: true, recordErr: fmt.Errorf("%w: round-2-escalation.md: bad cause", shedadapters.ErrEscalationMalformed)}, []string{"fix or delete the named escalation file"}},
		{"second decision", "", circlingFake{status: awaitingAt(loomshed.NameDiscussionBouncer), found: true, recordErr: shedadapters.ErrCirclingDecided}, []string{`already recorded for the escalated round at Discussion-Bouncer; way forward: the decision for this round is recorded and stays; run "lym loom resume"`}},
		{"in-scope ruling on another cause", shedadapters.CirclingContinue, circlingFake{status: awaitingAt(loomshed.NameCodeBouncer), found: true, recordErr: fmt.Errorf("%w: round 2's escalation cause is budget", shedadapters.ErrInScopeCause)}, []string{"answers only a decision escalation", `run "lym loom circling continue task-a" without it`}},
		{"in-scope ruling naming no decision finding", shedadapters.CirclingContinue, circlingFake{status: awaitingAt(loomshed.NameCodeBouncer), found: true, recordErr: fmt.Errorf("%w: f9, while round 2's decision-class findings are f1", shedadapters.ErrInScopeFinding)}, []string{"f9, while round 2's decision-class findings are f1", "name only their ids"}},
		{
			"continue at the hard cap", shedadapters.CirclingContinue,
			circlingFake{status: atPlanBouncer, found: true, latest: 4, hardCap: 4, pending: true, raise: loomRaise},
			[]string{"at or past its perch's hard cap 4", "lym loom circling accept task-a", loomRaise, "lym loom circling continue task-a"},
		},
		{
			"continue at the hard cap on a round that is not escalated", shedadapters.CirclingContinue,
			circlingFake{status: atPlanBouncer, found: true, latest: 4, hardCap: 4, raise: loomRaise, recordErr: shedadapters.ErrNotEscalated},
			[]string{"is not escalated"},
		},
		{
			"continue at the hard cap on a round already decided", shedadapters.CirclingContinue,
			circlingFake{status: atPlanBouncer, found: true, latest: 4, hardCap: 4, raise: loomRaise, recordErr: shedadapters.ErrCirclingDecided},
			[]string{"already recorded for the escalated round"},
		},
		{
			"continue at the hard cap raised by the segment's grant", shedadapters.CirclingContinue,
			circlingFake{status: atPlanBouncer, found: true, latest: 5, hardCap: 4, granted: 1, pending: true, raise: loomRaise},
			[]string{"at or past its perch's hard cap 5", "lym loom circling accept task-a"},
		},
		{
			"the extra round at level halts", shedadapters.CirclingContinue, extraRoundAt(dobbyengine.AutonomyHalts, 0),
			[]string{"no extra round past the hard cap is open", "verdict for an extra review round at the hard cap at autonomy level `halts` is none", `run "lym loom circling accept task-a" to settle the round`},
		},
		{
			"a refused continue after the extra round was granted says the grant stands", shedadapters.CirclingContinue, grantThenRefused,
			[]string{"f9, while round 4's decision-class findings are f1", "granted at round 4 and stands", `re-run "lym loom circling continue task-a" without "--extra-round"`},
		},
		{
			"the extra round in a segment that already took it", shedadapters.CirclingContinue, extraRoundAt(dobbyengine.AutonomyFull, 3),
			[]string{"the segment's one extra round was granted at round 3", `run "lym loom circling accept task-a" to settle the round`},
		},
		{
			"the extra round in a segment that already took it, under an accept-held override", shedadapters.CirclingContinue, extraRoundHeld,
			[]string{"the segment's one extra round was granted at round 3", "without an open extra round, hand the stop on"},
		},
		{
			"continue whose hard cap comes from run_settings", shedadapters.CirclingContinue,
			circlingFake{status: atPlanBouncer, found: true, latest: 5, hardCap: 4, pending: true, raise: localRaise},
			[]string{"at or past its perch's hard cap 4", localRaise},
		},
		{
			"hard cap unresolved", shedadapters.CirclingContinue,
			circlingFake{status: atPlanBouncer, found: true, hardCapErr: errors.New("loom config key \"review.hard_max_bounces\": must be at least 1")},
			[]string{"fix the file or key the message names", "lym loom circling continue task-a", "in place of any"},
		},
		{
			"latest round unreadable", shedadapters.CirclingContinue,
			circlingFake{status: atPlanBouncer, found: true, latestErr: errors.New("read the run directory: boom")},
			[]string{"re-run the verb"},
		},
		{
			"full-autonomy accept of a hard-cap escalation with an open BLOCKING finding", "",
			fullAt(shedadapters.EscalationFacts{Round: 4, Cause: shedadapters.EscalationHardCap, OpenBlocking: []string{"f1", "f3"}}),
			[]string{
				"open BLOCKING findings (f1, f3)", "beam.autonomy_cells.accept-held@full", beamBeamFile, "is held", holdWay, fullWay,
				"the accept passes once the operator unsets or changes that override with `lym config beam --unset autonomy_cells.accept-held@full",
				"in the beam's worktree",
			},
		},
		{
			"accept held by an override in the prime's Bolt file", "",
			circlingFake{
				status: atPlanBouncer, found: true, autonomy: dobbyengine.AutonomyFull, overrides: acceptHeldAtFullFromBolt,
				facts: shedadapters.EscalationFacts{Round: 3, Cause: shedadapters.EscalationBudget, LiveRed: true}, factsFound: true,
			},
			[]string{
				"red live gate", "beam.autonomy_cells.accept-held@full", boltBeamFile,
				"`lym config beam --layer default --unset autonomy_cells.accept-held@full, run from the prime worktree`",
			},
		},
		{
			"accept at full while an override place did not read", "",
			circlingFake{
				status: atPlanBouncer, found: true, autonomy: dobbyengine.AutonomyFull,
				unreadPlaces: []stopclass.UnreadPlace{{Place: boltBeamFile, WayForward: "fix " + boltBeamFile + ": yaml: line 2"}},
				facts:        shedadapters.EscalationFacts{Round: 3, Cause: shedadapters.EscalationBudget, LiveRed: true}, factsFound: true,
			},
			[]string{"red live gate", boltBeamFile + " did not read", "narrowest verdict", "once the operator makes what did not read readable: fix " + boltBeamFile + ": yaml: line 2"},
		},
		{
			"full-autonomy accept with a red live gate", "",
			fullAt(shedadapters.EscalationFacts{Round: 3, Cause: shedadapters.EscalationBudget, LiveRed: true}),
			[]string{"red live gate", "beam.autonomy", "is held", fullWay},
		},
		{
			"full-autonomy accept with an unread input", "",
			fullAt(shedadapters.EscalationFacts{Round: 3, Cause: shedadapters.EscalationBudget, Unreadable: "round-3-ledger.md"}),
			[]string{"could not be read (round-3-ledger.md)", "beam.autonomy", "is held", fullWay},
		},
		{
			"full-autonomy accept of a decision escalation with open BLOCKING findings", "",
			fullAt(shedadapters.EscalationFacts{Round: 2, Cause: shedadapters.EscalationDecision, OpenBlocking: []string{"f1", "f2"}}),
			[]string{"open BLOCKING findings (f1, f2)", "beam.autonomy", fullWay},
		},
		{
			"full-autonomy accept at Finalize with open fix review findings", "",
			circlingFake{status: blockedAtFinalize(), found: true, autonomy: dobbyengine.AutonomyFull, overrides: acceptHeldAtFull, fixFindings: []string{"f1: unchecked error", "f2: missing test"}},
			[]string{"left findings open (f1: unchecked error; f2: missing test)", "beam.autonomy", "is held", holdWay, "lym loom resume"},
		},
		{
			"unread-level accept with an open BLOCKING finding", "",
			unreadAt(shedadapters.EscalationFacts{Round: 3, Cause: shedadapters.EscalationBudget, OpenBlocking: []string{"f1"}}),
			[]string{"open BLOCKING findings (f1)", "beam.autonomy does not read", "is held", holdWay, fullWay, "once the operator fixes the beam.autonomy value the cause names"},
		},
		{
			"unread-level accept with a red live gate", "",
			unreadAt(shedadapters.EscalationFacts{Round: 3, Cause: shedadapters.EscalationBudget, LiveRed: true}),
			[]string{"red live gate", "beam.autonomy does not read", "is held", holdWay, fullWay},
		},
		{
			"unread-level accept with an unread input", "",
			unreadAt(shedadapters.EscalationFacts{Round: 3, Cause: shedadapters.EscalationBudget, Unreadable: "round-3-ledger.md"}),
			[]string{"could not be read (round-3-ledger.md)", "beam.autonomy does not read", "is held", holdWay, fullWay},
		},
		{
			"unread-level accept at Finalize with open fix review findings", "",
			circlingFake{status: blockedAtFinalize(), found: true, unread: true, fixFindings: []string{"f1: unchecked error"}},
			[]string{"left findings open (f1: unchecked error)", "beam.autonomy does not read", "is held", holdWay, "lym loom resume"},
		},
		{
			"full-autonomy accept whose escalation facts do not read", "",
			circlingFake{status: atPlanBouncer, found: true, autonomy: dobbyengine.AutonomyFull, overrides: acceptHeldAtFull, factsErr: errors.New("boom")},
			[]string{"boom", "re-run the verb"},
		},
		{
			"full-autonomy accept of a malformed escalation record", "",
			circlingFake{
				status: atPlanBouncer, found: true, autonomy: dobbyengine.AutonomyFull, overrides: acceptHeldAtFull,
				factsErr:  fmt.Errorf("%w: round-2-escalation.md: bad cause", shedadapters.ErrEscalationMalformed),
				recordErr: fmt.Errorf("%w: round-2-escalation.md: bad cause", shedadapters.ErrEscalationMalformed),
			},
			[]string{"fix or delete the named escalation file"},
		},
		{
			"full-autonomy accept at a Finalize halt on another cause", "",
			circlingFake{status: blockedAtFinalize(), found: true, autonomy: dobbyengine.AutonomyFull, overrides: acceptHeldAtFull, fixFindingsErr: landingshed.ErrNoFixReviewHalt},
			[]string{"not after its fix reviews ran out of rounds"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := tt.fake
			decision := tt.decision
			if decision == "" {
				decision = shedadapters.CirclingAccept
			}
			var out bytes.Buffer
			if code := circlingVerb(&out, "task-a", f.deps(), decision, nil); code != 1 {
				t.Fatalf("exit = %d; want 1", code)
			}
			msg := envelope.RequireErr(t, out.String(), tt.want[0]).Error
			if !strings.Contains(msg, "way forward:") || !strings.HasPrefix(msg, "loom: circling "+string(decision)+": ") {
				t.Fatalf("message = %q; want a circling %s refusal containing %q and a way forward", msg, decision, tt.want[0])
			}
			for _, want := range tt.want[1:] {
				if !strings.Contains(msg, want) {
					t.Errorf("message = %q; want it to contain %q", msg, want)
				}
			}
			if len(f.records) != f.wantRecords || len(f.accepted) != 0 || f.grants != f.wantGrants {
				t.Fatalf("records = %v, Finalize acceptances = %v, grants = %d; want %d records, no acceptance and %d grants", f.records, f.accepted, f.grants, f.wantRecords, f.wantGrants)
			}
		})
	}
}

// TestPerchHardCap pins the hard cap and the raising route for each Bouncer row:
// each is taken from the layer its value comes from.
func TestPerchHardCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		row       string
		seed      func(t *testing.T, loc *lymcwd.Location)
		wantHard  int
		wantRaise []string
		// rejectRaised lists what the raising route must not contain.
		rejectRaised []string
		// wantErr, when set, lists what the refusal of the cap's read names.
		wantErr []string
	}{
		{
			name: "a plan cap in arras.yaml",
			row:  loomshed.NamePlanBouncer,
			seed: func(t *testing.T, loc *lymcwd.Location) {
				seedLoomConfigWithKeys(t, fabriclayout.BoardDir(loc.HubPath), map[string]string{"plan.hard_max_bounces": "6"})
			},
			wantHard:  6,
			wantRaise: []string{"lym config arras --layer default --set plan.hard_max_bounces=<n>"},
		},
		{
			name: "a plan cap that falls back to the run-wide one routes through loom",
			row:  loomshed.NamePlanBouncer,
			seed: func(t *testing.T, loc *lymcwd.Location) {
				localPath := configengine.LocalFile(loc.AnchorPath(), "loom")
				if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
					t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(localPath), err)
				}
				if err := os.WriteFile(localPath, []byte("review: {hard_max_bounces: 5}\n"), 0o644); err != nil {
					t.Fatalf("WriteFile(%q) = %v; want nil", localPath, err)
				}
			},
			wantHard:     5,
			wantRaise:    []string{"lym config loom --layer local --set review.hard_max_bounces=<n>"},
			rejectRaised: []string{"lym config arras"},
		},
		{
			name:         "the shipped discussion cap of 0 falls back to the run-wide one, so the raise names loom",
			row:          loomshed.NameDiscussionBouncer,
			seed:         func(t *testing.T, loc *lymcwd.Location) {},
			wantHard:     4,
			wantRaise:    []string{"lym config loom", "review.hard_max_bounces"},
			rejectRaised: []string{"lym config motif"},
		},
		{
			name: "a local run-wide cap",
			row:  loomshed.NameDiscussionBouncer,
			seed: func(t *testing.T, loc *lymcwd.Location) {
				localPath := configengine.LocalFile(loc.AnchorPath(), "loom")
				if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
					t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(localPath), err)
				}
				if err := os.WriteFile(localPath, []byte("review: {hard_max_bounces: 5}\n"), 0o644); err != nil {
					t.Fatalf("WriteFile(%q) = %v; want nil", localPath, err)
				}
			},
			wantHard:  5,
			wantRaise: []string{"lym config loom --layer local --set review.hard_max_bounces=<n>", "lym board upsert"},
		},
		{
			name: "a harden cap in hardener.yaml, raised through the hardener module",
			row:  loomshed.NameHardenBouncer,
			seed: func(t *testing.T, loc *lymcwd.Location) {
				seedHardenerConfig(t, loc.HubPath, "hard_max_bounces: 6\n")
			},
			wantHard:  6,
			wantRaise: []string{"lym config hardener", "hard_max_bounces=<n>"},
		},
		{
			name: "a code cap, the darn recipe's perch's too",
			row:  loomshed.NameCodeBouncer,
			seed: func(t *testing.T, loc *lymcwd.Location) {
				seedLoomConfigWithKeys(t, fabriclayout.BoardDir(loc.HubPath), map[string]string{"code.hard_max_bounces": "7"})
			},
			wantHard:  7,
			wantRaise: []string{"lym config loom --layer default --set code.hard_max_bounces=<n>"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			loc := hubLocation(t, "pair", ".")
			tt.seed(t, loc)

			hard, raise, err := perchHardCap(loc, shedrun.RecipeTapestry, tt.row)
			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("perchHardCap(%q) = (%d, _, nil); want a refusal", tt.row, hard)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("perchHardCap(%q) error = %q; want it to contain %q", tt.row, err, want)
					}
				}
				return
			}
			if err != nil || hard != tt.wantHard {
				t.Fatalf("perchHardCap(%q) = (%d, _, %v); want (%d, _, nil)", tt.row, hard, err, tt.wantHard)
			}
			for _, want := range tt.wantRaise {
				if !strings.Contains(raise, want) {
					t.Errorf("perchHardCap(%q) raise = %q; want it to contain %q", tt.row, raise, want)
				}
			}
			for _, reject := range tt.rejectRaised {
				if strings.Contains(raise, reject) {
					t.Errorf("perchHardCap(%q) raise = %q; want it not to contain %q", tt.row, raise, reject)
				}
			}
		})
	}
}

func TestCirclingStatusReader(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	t.Run("no status file", func(t *testing.T) {
		dir := t.TempDir()
		_, found, err := circlingStatusReader(filepath.Join(dir, "status.json"), filepath.Join(dir, "scratch", "status.json.lock"))()
		if err != nil || found {
			t.Fatalf("found = %v, err = %v; want not found and no error", found, err)
		}
	})
	t.Run("status file without a scratch directory", func(t *testing.T) {
		dir := t.TempDir()
		statusPath := filepath.Join(dir, "status.json")
		if err := os.WriteFile(statusPath, []byte(`{"current_producer": "Plan-Bouncer", "state": "awaiting"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		st, found, err := circlingStatusReader(statusPath, filepath.Join(dir, "scratch", "status.json.lock"))()
		if err != nil || !found || st.State != shedengine.StateAwaiting {
			t.Fatalf("status = %+v, found = %v, err = %v; want the awaiting status read", st, found, err)
		}
	})
}
