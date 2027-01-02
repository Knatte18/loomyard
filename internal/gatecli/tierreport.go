// tierreport.go reports one ended tier run: its run record and log, its summary line and how it ends for the call.

package gatecli

import (
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/output"
)

// report writes the tier's run record and log, and prints its summary line to stderr.
// It also prints the tier's `-trimpath` line when it has one.
// For a tier Go's extras act on, it prints a started line for the tier run, or for each copy.
// A run whose tests skipped for a missing program or host capability names them in a line after its summary line.
// A pass whose budget re-run confirmed nothing gets a line there too.
// It returns the tier's exit code.
// A refusal is answered instead, so its stdout stays one JSON envelope, and it halts the call.
// One for want of a tent judged no code, which the returned end says.
// A run that a terminating signal cancelled halts the call as well.
// A record that cannot be written is logged and decides nothing.
func (e *execution) report(run tierRun, result tierResult, wait slotWait) runEnd {
	if result.refusal != "" {
		return runEnd{code: output.Err(e.out, result.refusal), halt: true, unjudged: refusedTent(result.tentRefused)}
	}
	if result.buildFailed {
		built, _ := e.buildOutcome(run)
		if e.shortBuilds == nil {
			e.shortBuilds = map[gateslot.BuildID][]gateslot.Unjudged{}
		}
		e.shortBuilds[e.cfg.BuildOf(run.tier).ID()] = e.tempShortage(tierResult{record: gateslot.RunRecord{ExitCode: built.exit}})
		return e.reportShortBlocked(run)
	}
	record := result.record
	record.WaitStart, record.SlotsHeld = wait.start, wait.held
	// The summary line shows the wait the call spent on the tier's slots, a rerun's line included, and its placement.
	shown := record
	shown.Placement = e.placement
	if record.Rerun {
		// The first run's record holds its slot wait.
		// The rerun's record holds a wait only when the rerun took slots of its own.
		record.WaitStart, record.SlotsHeld = record.Start, time.Time{}
		if result.rerunWait != (slotWait{}) {
			record.WaitStart, record.SlotsHeld = result.rerunWait.start, result.rerunWait.held
			// The line shows both waits of the call: the first attempt's and this one.
			shown.SlotsHeld = shown.SlotsHeld.Add(result.rerunWait.held.Sub(result.rerunWait.start))
		}
	}
	// A carried record already names its passes; a run of the rest takes them from the run.
	if !record.Carried {
		record.ReusedFrom = run.reusedFrom
	}
	logPath := e.writeRecord(record, result.log, tierName(run.number))
	if result.trimpathNote != "" {
		printLine(e.request.stderr, result.trimpathNote)
	}
	printLine(e.request.stderr, gateslot.TierSummaryLine(shown, logPath))
	printLines(e.request.stderr, result.toolSkipLines(runLabel(run)))
	unconfirmed := budgetUnconfirmed(record)
	if unconfirmed && record.ExitCode == 0 {
		printLine(e.request.stderr, unconfirmedBudgetLine(runLabel(run)))
	}
	if run.getsGoNotices(e.request) {
		e.printStartedLines(run, result)
	}
	if record.ExitCode != 0 {
		e.addFailedRuns(run, result, logPath)
	}
	if e.request.observer.Ended != nil {
		e.request.observer.Ended(record)
	}
	endLog := logPath
	if endLog == recordNotWritten {
		endLog = ""
	}
	budget, behind := findingPackages(record)
	// A missing program stays ahead of a shortage of space, since no freed space ends it.
	// A shortage stays ahead of the rest: a full filesystem can itself crash a runner.
	reasons := e.unjudgedReasons(run, result)
	lacking := 0
	for lacking < len(reasons) && reasons[lacking].Cause == gateslot.CauseMissingToolchain {
		lacking++
	}
	return runEnd{
		code: record.ExitCode, halt: e.ctx.Err() != nil, ran: true, shortage: result.shortage, log: endLog,
		unjudged:     slices.Insert(reasons, lacking, e.tempShortage(result)...),
		restoreError: nugetRestoreError(result), stayedHere: e.stayedHereCause(record),
		budget: budget, testsChanged: e.testsChangedOf(run, budget), baselinesBehind: behind, budgetOnly: result.budgetOnly, toolSkipped: len(result.toolSkips) > 0, farmSkips: result.farmSkipTally(),
		budgetUnconfirmed: unconfirmed, selection: selectionOf(result, e.request, counterKindOf(run.tier)),
	}
}

// recordNotWritten stands where a log path is printed for a run record that could not be written.
const recordNotWritten = "(not written)"

// writeRecord adds the call's worktree, slug, tier list, gate key and call id to record.
// It adds the run's placement and the letter of its account too.
// It marks the record hand-picked when the call picks its tests by hand or runs copies.
// It marks the record abandoned when the call's context is cancelled.
// It writes the record with log under a stamp later than the previous record's.
// It returns the log's path, or recordNotWritten when the write failed.
// run names the record in a failure.
func (e *execution) writeRecord(record gateslot.RunRecord, log []byte, run string) string {
	record.Worktree = e.request.root
	record.Slug = e.slug
	record.TierList = e.tierList
	record.GateKey = e.request.gate
	record.HandPicked = picksTests(e.cfg.Tiers[tierName(record.Tier)], e.request)
	record.CallID = e.callID
	record.Placement = e.placement
	record.AccountLetter = e.recordedAccountLetter(record)
	record.Abandoned = e.ctx.Err() != nil

	path, err := gateslot.WriteRunRecord(e.runLogDir, record, log, runRecordStamps.next(time.Now()))
	if err != nil {
		logger.Warn("gate test: could not write the run record", "run", run, "cause", err)
		return recordNotWritten
	}
	return strings.TrimSuffix(path, ".json") + ".log"
}
