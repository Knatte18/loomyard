// plannedrun.go takes one planned tier or guard run to its end:
// what the green record already holds of it is carried, and the rest runs on the farm or in local slots.

package gatecli

import (
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/output"
)

// runListed runs one listed tier with its slots held, and returns how it ended.
// A tier with no invocation takes no slot.
// A tier the green record holds green for the current tree takes no slot either.
// It is reported as carried, naming the earlier run it reuses.
// A tier the record holds green in part runs only the rest, and a pass is recorded.
// A tier with only a build to run takes its slots for the build,
// and a tier that opts into a build that failed is reported blocked.
func (e *execution) runListed(run tierRun) runEnd {
	if e.buildPlan(run).Blocked {
		return e.reportShortBlocked(run)
	}
	if len(run.invocations) == 0 && !run.buildOnly {
		// A tier with no code to test already has its own line.
		if !run.noCode {
			printLine(e.request.stderr, fmt.Sprintf("gate test: the scope is empty, so %s runs no command", tierName(run.number)))
		}
		return e.runWithSlots(run, true, nil, func(env []string, _ slotWait) tierResult {
			return runTier(e.ctx, e.out, run, env, e.request)
		})
	}
	return e.runGreenAware(run)
}

// runGuard runs one guard group with its tier's slots held, unless the green record holds the group green.
// It returns how the run ended.
func (e *execution) runGuard(planned tierRun) runEnd {
	moduleDir := resolveRunDir(e.request.root, planned.invocations[0].dir)
	run, err := guardStepRun(e.cfg, moduleDir, planned.number, e.guards[planned.number], e.request)
	if err != nil {
		return runEnd{code: output.Err(e.out, err.Error()), halt: true}
	}
	return e.runGreenAware(run)
}

// runGreenAware subtracts what the green record holds green from run.
// It reports run as carried when nothing is left.
// Otherwise it runs the rest and records a pass.
// The rest runs on the farm when the run may go there, and inside the tier's local slots when not.
// The records of its attempts keep how its machine was decided.
// A module carried over an inert-only diff gets its whole entry for the current tree before the run goes on.
// The first slotted tier that opts into a build step runs it inside its slots, before its own command.
// A pass in which a test skipped for a program or host capability its host lacks is not recorded.
// Nor is one whose budget re-run confirmed nothing, so a later call measures its packages again.
func (e *execution) runGreenAware(run tierRun) runEnd {
	defer func() { e.placement, e.builtHere = nil, false }()
	var plan greenPlan
	if e.green != nil && !run.buildOnly {
		plan = e.green.subtract(e.ctx, run, e.env)
		e.green.recordInertCarried(run, plan, time.Now())
		if len(plan.invocations) == 0 {
			return e.reportCarried(run, plan.reusedFrom)
		}
		run.invocations = plan.invocations
		run.reusedFrom = plan.reusedFrom
	}
	end, done, held := e.placeRun(run)
	if !done {
		end = e.runWithSlots(run, false, held, func(env []string, wait slotWait) tierResult {
			if e.buildPlan(run).Runs {
				if result, ok := e.runBuild(run, env); !ok {
					return result
				}
			}
			before, listed, warning := e.untrackedFiles(run)
			result := retryTier(e.ctx, e.request.stderr, runLabel(run), e.request.rerunDelay, func() tierResult {
				return withUncheckedWarning(e.attempter().attempt(e.ctx, e.out, run, env, e.request, before, listed), warning)
			}, func(first tierResult) {
				first.record.WaitStart, first.record.SlotsHeld = wait.start, wait.held
				first.record.ReusedFrom = run.reusedFrom
				e.writeRecord(first.record, first.log, tierName(run.number))
			})
			return e.checkBudget(run, result, e.rerunInSlots(env))
		})
	}
	if gatecore.RecordsPass(gatecore.PassFacts{
		ExitCode: end.code, Halted: end.halt, ToolSkipped: end.toolSkipped, BudgetUnconfirmed: end.budgetUnconfirmed, NothingSelected: end.selection == selectionEmpty, GreenOpen: e.green != nil,
	}) {
		e.green.recordPass(e.ctx, run, slices.Concat(run.invocations, run.packageless), plan, e.env, end.log, time.Now())
	}
	return end
}

// reportCarried writes the run record and summary line of a tier the green record held green.
// reusedFrom are the log paths of the earlier passes it reuses; the record carries them.
// A line saying the tier is carried, naming them and --no-carry, precedes the summary line.
// The tier took no slot and ran no command, and reportCarried returns its pass.
func (e *execution) reportCarried(run tierRun, reusedFrom []string) runEnd {
	now := time.Now()
	record := gateslot.RunRecord{Tier: run.number, ScopeForm: run.scopeForm, Slots: run.tier.Slots, GuardStep: run.guardStep, Start: now, End: now, Outcome: "passed", Carried: true, ReusedFrom: reusedFrom, Uncounted: run.tier.CountsNoTests()}
	printLine(e.request.stderr, carriedLine(runLabel(run), reusedFrom))
	return e.report(run, tierResult{record: record}, slotWait{start: now, held: now})
}
