// markdown.go renders a stretch report as markdown, one section per question.

package stretchengine

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The section headings of the markdown report.
const (
	HeadingNotes      = "## What the figures leave out"
	HeadingStandOut   = "## Hours that stand out"
	HeadingHours      = "## Hour by hour"
	HeadingStops      = "## Stops"
	HeadingTurns      = "## Orch turns"
	HeadingGate       = "## Gate"
	HeadingStarts     = "## Starts held or refused"
	HeadingFixes      = "## Fixes landed"
	HeadingDeliveries = "## Events to the orch"
	HeadingCalls      = "## Calls the orch recorded"
	HeadingRuns       = "## Runs"
)

// mostRows is the most stops, turns, held starts and calls the markdown lists.
const mostRows = 20

// minuteLayout is how the markdown prints a time, in UTC.
const minuteLayout = "2006-01-02 15:04"

// RenderMarkdown renders report, with every time in UTC.
// The stops, the turns and the held starts are cut to the longest.
// The orch's calls are cut to the first.
// Each cut table has a line that says how many are left out.
func RenderMarkdown(report Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# The stretch from %s to %s\n\n", report.From.Format(time.RFC3339), report.To.Format(time.RFC3339))
	b.WriteString("Every time is UTC. `lym report stretch --format json` with the same times holds every row.\n\n")

	b.WriteString(HeadingNotes + "\n\n")
	for _, note := range report.Notes {
		fmt.Fprintf(&b, "- %s\n", oneLine(note))
	}
	if len(report.Notes) == 0 {
		b.WriteString("Nothing.\n")
	}

	writeTable(&b, HeadingStandOut, []string{"Hour", "Figure", "Value", "Median of the hours around"}, rowsOf(report.StandOut, func(o Outlier) []string {
		return []string{clock(o.Hour), o.Figure, number(o.Value), number(o.Around)}
	}))
	writeHours(&b, report)
	writeStops(&b, report)
	writeTurns(&b, report)
	writeGate(&b, report)
	writeStarts(&b, report)
	writeFixes(&b, report)
	writeRecordTable(&b, report.Records.Events, HeadingDeliveries, []string{"Class", "Woke the orch", "Batched", "Of them reported"}, rowsOf(report.Deliveries, func(d delivery) []string {
		return []string{d.Class, strconv.Itoa(d.Wakes), strconv.Itoa(d.Batched), strconv.Itoa(d.Reported)}
	}))
	writeCalls(&b, report)
	writeTable(&b, HeadingRuns, []string{"Run", "Recipe", "State", "Start", "End"}, rowsOf(report.Runs, func(r Run) []string {
		return []string{r.Slug, r.Recipe, r.State, clock(r.Start), clock(r.End)}
	}))
	return b.String()
}

// writeHours writes the hours, each with the gate of all machines summed.
func writeHours(b *strings.Builder, report Report) {
	writeTable(b, HeadingHours, []string{"Hour", "Runs in flight", "Of them halted", "Stops", "Orch turns", "Orch time", "Gate runs", "Queued", "Slots held"}, rowsOf(report.Hours, func(h Hour) []string {
		runs, queued, held := 0, int64(0), 0.0
		for _, gate := range h.Gate {
			runs += gate.Runs
			queued += gate.QueueSeconds
			held += gate.SlotsHeld
		}
		start := clock(h.Start)
		if !h.Whole {
			start += " (part)"
		}
		gateRuns, gateQueued, gateHeld := noData, noData, noData
		if h.Gate != nil {
			gateRuns, gateQueued, gateHeld = strconv.Itoa(runs), duration(queued), number(held)
		}
		turns, turnTime := noData, noData
		if h.OrchTurns != nil {
			turns, turnTime = strconv.Itoa(*h.OrchTurns), duration(*h.OrchSeconds)
		}
		return []string{start, optional(h.RunsInFlight), optional(h.RunsHalted), strconv.Itoa(h.Stops), turns, turnTime,
			gateRuns, gateQueued, gateHeld}
	}))
	fmt.Fprintf(b, "\nPlaces, as configured now: %d runs for the prime's dobby and %d for the hub.\n", report.Places.Dobby, report.Places.Hub)
	fmt.Fprintf(b, "Gate slots of %s, as configured now: %s.\n", report.Places.Host, known(report.Places.GateSlots))
	b.WriteString("Runs in flight counts every run a heartbeat lists as not parked, also some that take no place, so it can be higher than the places in use.\n")
}

// writeGate writes what each machine's gate did over the stretch, and in each hour.
func writeGate(b *strings.Builder, report Report) {
	writeRecordTable(b, report.Records.Gate, HeadingGate, []string{"Machine", "Farm", "Runs", "Queued", "Mean slots held", "Fewest CPUs allowed", "CPUs online"}, rowsOf(report.Gate, func(g GateHost) []string {
		return []string{g.Host, yesNo(g.Farm), strconv.Itoa(g.Runs), duration(g.QueueSeconds), number(g.SlotsHeld), known(g.CPUsAllowed), known(g.CPUsOnline)}
	}))
	var rows [][]string
	for _, hour := range report.Hours {
		for _, g := range hour.Gate {
			rows = append(rows, []string{clock(hour.Start), g.Host, strconv.Itoa(g.Runs), duration(g.QueueSeconds), number(g.SlotsHeld), known(g.CPUsAllowed), known(g.CPUsOnline)})
		}
	}
	writeRecordTable(b, report.Records.Gate, "### The gate by hour and machine", []string{"Hour", "Machine", "Runs", "Queued", "Slots held", "CPUs allowed", "CPUs online"}, rows)
}

// writeCalls writes the calls the orch recorded.
func writeCalls(b *strings.Builder, report Report) {
	listed, left := cut(report.Calls)
	writeRecordTable(b, report.Records.Events, HeadingCalls, []string{"At", "Kind", "Task"}, rowsOf(listed, func(c Call) []string {
		return []string{clock(c.Time), c.Kind, c.Slug}
	}))
	b.WriteString(left)
}

// writeStops writes the stops by class and the longest of them.
func writeStops(b *strings.Builder, report Report) {
	writeTable(b, HeadingStops, []string{"Class", "Stops", "With no time", "Held in the stretch", "Longest", "Settlers"}, rowsOf(report.Classes, func(c StopClass) []string {
		var settlers []string
		for settler, count := range c.Settlers {
			settlers = append(settlers, fmt.Sprintf("%s %d", settler, count))
		}
		slices.Sort(settlers)
		return []string{c.Class, strconv.Itoa(c.Stops), strconv.Itoa(c.Untimed), duration(c.HeldSeconds), duration(c.LongestSeconds), strings.Join(settlers, ", ")}
	}))
	listed, left := cut(report.Stops)
	writeTable(b, "### The stops that held longest", []string{"Run", "Class", "Row", "State", "At", "Held in the stretch", "Held in all", "Settler"}, rowsOf(listed, func(s Stop) []string {
		at := noData
		if s.At != nil {
			at = clock(*s.At)
		}
		return []string{s.Slug, s.Class, s.Producer, s.State, at, duration(s.HeldSeconds), duration(s.HoldSeconds), s.Settler}
	}))
	b.WriteString(left)
}

// writeTurns writes the orch's turns by starter and the longest of them.
func writeTurns(b *strings.Builder, report Report) {
	writeRecordTable(b, report.Records.Orchs, HeadingTurns, []string{"Started by", "Turns", "Time"}, rowsOf(report.Starters, func(s Starter) []string {
		return []string{s.Starter, strconv.Itoa(s.Turns), duration(s.Seconds)}
	}))
	listed, left := cut(report.Turns)
	writeRecordTable(b, report.Records.Orchs, "### The longest turns", []string{"Worktree", "Session", "Start", "Time", "Tool calls", "Started by"}, rowsOf(listed, func(t Turn) []string {
		return []string{t.Worktree, t.Session, t.Start.UTC().Format(time.RFC3339), duration(t.Seconds), strconv.Itoa(t.ToolCalls), t.Starter}
	}))
	b.WriteString(left)
}

// writeStarts writes the starts a dobby held or refused, and its failed catch-ups.
func writeStarts(b *strings.Builder, report Report) {
	writeRecordTable(b, report.Records.Dobby, HeadingStarts, []string{"Kind", "Times", "Held in the stretch"}, rowsOf(report.HoldKinds, func(t HoldTally) []string {
		return []string{string(t.Kind), strconv.Itoa(t.Times), duration(t.Seconds)}
	}))
	listed, left := cut(report.Holds)
	writeRecordTable(b, report.Records.Dobby, "### The longest of them", []string{"Dobby of", "Kind", "Task", "From", "To", "Held in the stretch", "Detail"}, rowsOf(listed, func(h StartHold) []string {
		until := noData
		switch {
		case h.Until != nil:
			until = clock(*h.Until)
		case h.episode():
			until = "no end logged"
		}
		return []string{h.Worktree, string(h.Kind), h.Slug, clock(h.At), until, duration(h.HeldSeconds), h.Detail}
	}))
	b.WriteString(left)
}

// writeFixes writes the fixes of the stretch and the build at its end.
// Fixes that are not known, for want of the runs that landed them, are called unknown and never none.
func writeFixes(b *strings.Builder, report Report) {
	rows := rowsOf(report.Fixes, func(f Fix) []string {
		held, restart := unknown, noData
		if f.InBuild != nil {
			held = yesNo(*f.InBuild)
		}
		if f.NextRestart != nil {
			restart = clock(*f.NextRestart)
		}
		return []string{f.Slug, f.Commit[:min(len(f.Commit), shortCommit)], clock(f.Landed), held, restart}
	})
	if !report.Records.Landings && len(rows) == 0 {
		fmt.Fprintf(b, "\n%s\n\n%s\n", HeadingFixes, unknown)
	} else {
		writeTable(b, HeadingFixes, []string{"Task", "Commit", "Landed", "In the stretch's last build", "Next dobby restart"}, rows)
		if !report.Records.Landings {
			b.WriteString("\nHow many more fixes landed is unknown.\n")
		}
	}
	fmt.Fprintf(b, "\nThe build at the end of the stretch: %s.\n", report.Build)
}
