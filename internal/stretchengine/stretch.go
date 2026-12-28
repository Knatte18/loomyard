// stretch.go declares what a stretch report is computed from and what it holds, and computes it.

package stretchengine

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// DobbyLog is the log of the dobby of one worktree, oldest entry first.
type DobbyLog struct {
	Worktree string
	Entries  []dobbyengine.LogEntry
}

// OrchSession is one orch session of a worktree.
type OrchSession struct {
	Worktree string
	Read     shuttleengine.TranscriptRead
}

// Places is how many runs may be in flight at once, and how many gate slots the machine Host has.
// GateSlots is zero when unknown.
type Places struct {
	Dobby     int    `json:"dobby"`
	Hub       int    `json:"hub"`
	Host      string `json:"host"`
	GateSlots int    `json:"gate_slots"`
}

// Records says which records reach into the stretch: their first line comes before it ends.
// A figure of a record that does not is unknown, never zero.
type Records struct {
	Events bool `json:"events"`
	Gate   bool `json:"gate"`
	Orchs  bool `json:"orch_transcripts"`
	Dobby  bool `json:"dobby_logs"`
}

// Build is the installed lym build.
// Holds says, per landing commit, whether the build holds it;
// it is nil when the build's commit is unknown to the hub's repository.
type Build struct {
	Label string
	Holds map[string]bool
}

// Input is everything a report is computed from.
// Host is the machine that ran a gate record that names none.
// Notes says what the caller could not read.
type Input struct {
	Span     reportengine.Interval
	Timing   reportengine.TimingReport
	Landings []reportengine.Landing
	Build    Build
	Digest   reportengine.Digest
	Gate     []gateslot.RunRecord
	Host     string
	Places   Places
	Dobbies  []DobbyLog
	Orchs    []OrchSession
	Notes    []string
}

// Run is one run that overlaps the stretch.
type Run struct {
	Slug   string    `json:"slug"`
	Recipe string    `json:"recipe"`
	State  string    `json:"state"`
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
}

// Fix is one fix that landed in the stretch.
// InBuild is nil when the installed build cannot be compared with the hub's repository.
// NextRestart is when a dobby next began on another binary or process, nil when none did.
type Fix struct {
	Slug        string     `json:"slug,omitempty"`
	Commit      string     `json:"commit"`
	Landed      time.Time  `json:"landed"`
	InBuild     *bool      `json:"in_build"`
	NextRestart *time.Time `json:"next_restart"`
}

// Report is what the hub did in one stretch.
type Report struct {
	From       time.Time                     `json:"from"`
	To         time.Time                     `json:"to"`
	Notes      []string                      `json:"notes"`
	Records    Records                       `json:"records"`
	Calls      []Call                        `json:"orch_calls"`
	StandOut   []Outlier                     `json:"stand_out"`
	Hours      []Hour                        `json:"hours"`
	Runs       []Run                         `json:"runs"`
	Classes    []StopClass                   `json:"stop_classes"`
	Stops      []Stop                        `json:"stops"`
	Starters   []Starter                     `json:"orch_starters"`
	Turns      []Turn                        `json:"orch_turns"`
	Gate       []GateHost                    `json:"gate"`
	Places     Places                        `json:"places"`
	HoldKinds  []HoldTally                   `json:"start_hold_kinds"`
	Holds      []StartHold                   `json:"start_holds"`
	Build      string                        `json:"build"`
	Fixes      []Fix                         `json:"fixes"`
	Deliveries []reportengine.DigestDelivery `json:"deliveries"`
}

// Compute returns the report of the stretch in.Span.
func Compute(in Input) Report {
	span := reportengine.Interval{From: in.Span.From.UTC(), To: in.Span.To.UTC()}
	report := Report{
		From:       span.From,
		To:         span.To,
		Runs:       runsIn(in.Timing.Runs, span),
		Stops:      stopsIn(in.Timing.Runs, span),
		Turns:      turnsIn(in.Orchs, span),
		Gate:       gateHosts(in.Gate, in.Host, span),
		Places:     in.Places,
		Holds:      startHolds(in.Dobbies, span),
		Build:      in.Build.Label,
		Fixes:      fixesIn(in, span),
		Deliveries: slices.Concat([]reportengine.DigestDelivery{}, in.Digest.Deliveries),
	}
	report.Classes = stopClasses(report.Stops)
	report.HoldKinds = holdTallies(report.Holds)
	report.Starters = starters(report.Turns)
	report.Records = recordsOf(in, span)
	report.Calls = orchCalls(in.Digest)
	report.Hours = hoursOf(in, report, span)
	report.StandOut = standOut(report.Hours)
	report.Notes = notesOf(in, span)
	if slices.ContainsFunc(report.Gate, func(gate GateHost) bool { return gate.Farm }) {
		report.Notes = append(report.Notes, "Gate: no run record holds how many slots a farm machine has, so that count is unknown.")
	}
	return report
}

// contains reports whether at lies in span, its close left out.
func contains(span reportengine.Interval, at time.Time) bool {
	return !at.Before(span.From) && at.Before(span.To)
}

// overlap returns how long a and b share.
func overlap(a, b reportengine.Interval) time.Duration {
	from, to := a.From, a.To
	if from.Before(b.From) {
		from = b.From
	}
	if to.After(b.To) {
		to = b.To
	}
	return max(to.Sub(from), 0)
}

// wholeSeconds returns d cut to whole seconds.
func wholeSeconds(d time.Duration) int64 { return int64(d / time.Second) }

// oneDecimal returns value rounded to one decimal.
func oneDecimal(value float64) float64 { return math.Round(value*10) / 10 }

// runsIn returns the runs that overlap span, oldest first.
func runsIn(runs []reportengine.TimingRun, span reportengine.Interval) []Run {
	listed := []Run{}
	for _, run := range runs {
		if run.Start.Before(span.To) && !run.End.Before(span.From) {
			listed = append(listed, Run{Slug: run.Slug, Recipe: run.Recipe, State: run.State, Start: run.Start, End: run.End})
		}
	}
	slices.SortStableFunc(listed, func(a, b Run) int { return a.Start.Compare(b.Start) })
	return listed
}

// fixesIn returns the fixes that landed in span, oldest first.
func fixesIn(in Input, span reportengine.Interval) []Fix {
	var restarts []time.Time
	for _, dobby := range in.Dobbies {
		for _, entry := range dobby.Entries {
			if entry.Kind == dobbyengine.LogRestarted {
				restarts = append(restarts, entry.At)
			}
		}
	}
	slices.SortFunc(restarts, time.Time.Compare)

	fixes := []Fix{}
	for _, landing := range in.Landings {
		if landing.Kind != reportengine.LandingKindFix || !contains(span, landing.Committed) {
			continue
		}
		fix := Fix{Slug: landing.Slug, Commit: landing.Commit, Landed: landing.Committed}
		if in.Build.Holds != nil {
			held := in.Build.Holds[landing.Commit]
			fix.InBuild = &held
		}
		if next := slices.IndexFunc(restarts, landing.Committed.Before); next >= 0 {
			fix.NextRestart = &restarts[next]
		}
		fixes = append(fixes, fix)
	}
	slices.SortStableFunc(fixes, func(a, b Fix) int { return a.Landed.Compare(b.Landed) })
	return fixes
}

// notesOf returns what the reader must know before trusting the figures:
// what the caller could not read, and each record that is empty or starts after span opens.
func notesOf(in Input, span reportengine.Interval) []string {
	notes := slices.Concat([]string{}, in.Notes)
	if in.Timing.SleepNote != "" {
		notes = append(notes, "Runs: "+in.Timing.SleepNote+" The time a stop held a run includes the sleep.")
	}
	starts := func(record string, first time.Time) {
		switch {
		case first.IsZero():
			notes = append(notes, fmt.Sprintf("%s: there is no record, so its figures say nothing.", record))
		case first.After(span.From):
			notes = append(notes, fmt.Sprintf("%s: the record starts at %s, so the hours before it say nothing.", record, first.UTC().Format(time.RFC3339)))
		}
	}
	starts("Events", in.Digest.RecordStart)

	starts("Gate runs", gateRecordStart(in.Gate))
	starts("Orch turns", orchRecordStart(in.Orchs))
	if len(in.Dobbies) == 0 {
		starts("Dobby log", time.Time{})
	}
	for _, dobby := range in.Dobbies {
		var first time.Time
		if len(dobby.Entries) > 0 {
			first = dobby.Entries[0].At
		}
		starts("Dobby log of "+dobby.Worktree, first)
	}
	if in.Build.Holds == nil {
		notes = append(notes, "Fixes: the installed lym is not built from a commit this repository holds, so whether it holds a fix is unknown.")
	}
	if findings := in.Timing.Findings; len(findings) > 0 {
		first := findings[0]
		notes = append(notes, fmt.Sprintf("Runs: %d faults in the runs' records may hide a time or a stop; the first is %s %s: %s", len(findings), first.Tag, first.File, first.Error))
	}
	return notes
}

// recordsOf returns which records of in reach into span.
func recordsOf(in Input, span reportengine.Interval) Records {
	reaches := func(first time.Time) bool { return !first.IsZero() && first.Before(span.To) }
	var firstLine time.Time
	for _, dobby := range in.Dobbies {
		if len(dobby.Entries) > 0 {
			firstLine = earliest(firstLine, dobby.Entries[0].At)
		}
	}
	return Records{
		Events: reaches(in.Digest.RecordStart),
		Gate:   reaches(gateRecordStart(in.Gate)),
		Orchs:  reaches(orchRecordStart(in.Orchs)),
		Dobby:  reaches(firstLine),
	}
}

// earliest returns the earlier of two times, where a zero time is none.
func earliest(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}
