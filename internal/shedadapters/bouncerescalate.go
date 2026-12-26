// bouncerescalate.go hands a judged round over when the Bouncer may not settle it alone.
// The run's parent gets it with a brief and a notice, or the operator gets it at a later row.

package shedadapters

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// escalate hands round to the run's parent with no cause detail and returns the outcome of that hand-off.
// A budget escalation with no detail is raised only over an input that could not be read, so its record says so.
func (b *Bouncer) escalate(round int, cause EscalationCause, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return b.escalateWith(round, cause, "", cause == EscalationBudget, ptr)
}

// escalateWith hands round to the run's parent with detail and returns the outcome of that hand-off.
// The record's state is read only when the record is written.
// unreadable marks an escalation raised over an input that could not be read.
func (b *Bouncer) escalateWith(round int, cause EscalationCause, detail string, unreadable bool, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return b.escalateRecording(round, cause, detail, func() escalationState { return b.escalationState(round, unreadable) }, ptr)
}

// escalateRecording hands round to the run's parent and returns Awaiting with the ledger pointer and the parent notice.
// A round that already carries an escalation record rewrites nothing;
// it returns the same Awaiting, built from the record's cause and notice.
// A new record carries the marks state returns, called only for a new record, and the hard-cap mark.
// Its brief carries the detail in its cause_detail marker.
// A new record with cause circling, budget or hard-cap first calls the OnHalt seam.
// A failing OnHalt warns and adds its way forward to the detail, and the escalation goes on.
// A failed render warns and degrades to the plain Reason with no notice, while the record frontmatter is still written.
// It prepares round+1's focus file, so a continue resumes into a prepared round.
// With OperatorSettles set, the round passes as an accept once its record stands, and nothing awaits the parent.
func (b *Bouncer) escalateRecording(round int, cause EscalationCause, detail string, state func() escalationState, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	recordedCause, notice, exists, err := readEscalation(b.cfg.RunDir, round)
	if err != nil {
		return shedengine.Stuck, shedengine.OutputPointer{Reason: fmt.Sprintf("shedadapters: bouncer escalation record for round %d is unreadable: %v; way forward: fix or delete the file the error names, then run `lym loom start`, which re-escalates the round", round, err)}, nil
	}

	briefPath := ""
	if exists {
		cause = recordedCause
		briefPath = escalationPath(b.cfg.RunDir, round)
	} else {
		if b.cfg.OnHalt != nil && (cause == EscalationCircling || cause == EscalationBudget || cause == EscalationHardCap) {
			if err := b.cfg.OnHalt(); err != nil {
				logger.Warn("shedadapters: bouncer halt seam failed; escalating anyway", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
				haltNote := fmt.Sprintf("the sandbox reap at the halt failed: %v; way forward: run `lym harden sandbox clear` in the task worktree", err)
				detail = strings.TrimSpace(detail + " " + haltNote)
			}
		}
		recorded := state()
		recorded.atHardCap = b.atHardCap(round)
		brief, renderedNotice, rerr := b.renderEscalation(round, cause, detail)
		if rerr != nil {
			logger.Warn("shedadapters: bouncer escalation render failed; escalating with the plain Reason", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", rerr)
		}
		if err := writeEscalation(b.cfg.RunDir, round, cause, brief, renderedNotice, recorded); err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): %w; way forward: make the named path writable, then run `lym loom start`, which re-escalates the round", b.cfg.Name, bouncerEngineLabel, err)
		}
		notice = renderedNotice
		if rerr == nil {
			briefPath = escalationPath(b.cfg.RunDir, round)
		}
	}

	if b.cfg.OperatorSettles {
		return b.acceptForOperator(round, cause, ptr)
	}
	b.ensureFocus(round + 1)
	return shedengine.Awaiting, shedengine.OutputPointer{Path: ptr.Path, Reason: b.escalationReason(round, cause, briefPath), ParentNotice: notice}, nil
}

// acceptForOperator passes round, escalated with cause, on an accept the Bouncer records itself.
// The carry-over then holds what the round leaves open, for the operator to settle at a later row.
func (b *Bouncer) acceptForOperator(round int, cause EscalationCause, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := createCirclingDecision(b.cfg.RunDir, round, CirclingAccept, cause, true, nil); err != nil && !errors.Is(err, ErrCirclingDecided) {
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): record the accept that hands round %d to the operator: %w; way forward: make the named path writable, then run `lym loom start` again", b.cfg.Name, bouncerEngineLabel, round, err)
	}
	return b.acceptRound(round, ptr)
}

// escalationState reads what a new escalation record of round carries:
// unreadable, or a LiveRed seam that errs, marks it unreadable, and a seam that answers red marks the live gate red.
func (b *Bouncer) escalationState(round int, unreadable bool) escalationState {
	state := escalationState{unreadable: unreadable}
	if b.cfg.LiveRed == nil {
		return state
	}
	red, err := b.cfg.LiveRed(round)
	if err != nil {
		state.unreadable = true
		return state
	}
	state.liveRed = red
	return state
}

// renderEscalation renders round's escalation brief and parent notice stencils.
// The brief's decide step is the capped fragment at or past the hard cap and the open one below it.
// The brief's cause_detail marker carries detail and renders as nothing when detail is empty.
// The notice interpolates the slug and the brief path, then ends with the cause's way forward on the same line.
func (b *Bouncer) renderEscalation(round int, cause EscalationCause, detail string) (brief, notice string, err error) {
	briefTemplate, err := stencilstore.ReadForEngine(b.cfg.StencilsDir, parentTextEngine, "bouncer-template-escalation")
	if err != nil {
		return "", "", fmt.Errorf("read escalation brief stencil: %w", err)
	}
	fragmentName := "bouncer-fragment-decide-open"
	if b.atHardCap(round) {
		fragmentName = "bouncer-fragment-decide-capped"
	}
	fragmentTemplate, err := stencilstore.ReadForEngine(b.cfg.StencilsDir, parentTextEngine, fragmentName)
	if err != nil {
		return "", "", fmt.Errorf("read escalation decide fragment: %w", err)
	}
	decideBytes, err := stencil.Fill(fragmentTemplate, map[string]string{"slug": b.cfg.Slug})
	if err != nil {
		return "", "", fmt.Errorf("fill escalation decide fragment: %w", err)
	}
	noticeTemplate, err := stencilstore.ReadForEngine(b.cfg.StencilsDir, parentTextEngine, "bouncer-template-parent-notice")
	if err != nil {
		return "", "", fmt.Errorf("read parent notice stencil: %w", err)
	}
	briefBytes, err := stencil.FillOptional(briefTemplate, map[string]string{
		"segment":              b.cfg.Name,
		"slug":                 b.cfg.Slug,
		"round":                strconv.Itoa(round),
		"cause":                string(cause),
		"cause_detail":         detail,
		"review_path":          filepath.Join(b.cfg.RunDir, b.cfg.ReportName(round)),
		"ledger_path":          ledgerPath(b.cfg.RunDir, round),
		"verdict_path":         verdictPath(b.cfg.RunDir, round),
		"decision_record_path": b.cfg.DecisionRecordPath,
		"worktree":             b.cfg.WorktreeRoot,
		"decide_options":       strings.TrimSpace(string(decideBytes)),
		"judge_stencil_path":   stencilstore.Path(b.cfg.StencilsDir, "bouncer-template-judge"),
	}, []string{"cause_detail"})
	if err != nil {
		return "", "", fmt.Errorf("fill escalation brief stencil: %w", err)
	}
	noticeBytes, err := stencil.Fill(noticeTemplate, map[string]string{
		"slug":       b.cfg.Slug,
		"brief_path": escalationPath(b.cfg.RunDir, round),
	})
	if err != nil {
		return "", "", fmt.Errorf("fill parent notice stencil: %w", err)
	}
	return string(briefBytes), strings.TrimSpace(string(noticeBytes)) + " " + b.noticeWayForward(round, cause), nil
}

// noticeWayForward returns the clause of the parent notice that names how to settle round's escalation of cause.
// For cause decision on an open scope, it opens with recording each answer through `lym loom decision add`.
// On a segment whose scope is closed, it opens with the bug-entry titles the record still takes.
// It then names ruling findings in scope, recording other calls as rulings and filing outside work as notes.
// Every cause then names the accept and continue verbs, and at or past the hard cap the accept verb alone.
func (b *Bouncer) noticeWayForward(round int, cause EscalationCause) string {
	decide := fmt.Sprintf(`"lym loom circling accept %s" or "lym loom circling continue %s"`, b.cfg.Slug, b.cfg.Slug)
	if b.atHardCap(round) {
		decide = fmt.Sprintf(`"lym loom circling accept %s"`, b.cfg.Slug)
	}
	closedScope := fmt.Sprintf(`the task's scope is closed, so only a bug entry's "%s" or "%s" entry is still recorded, with "lym loom decision add %s --by parent"`, gateslot.NoTestSeamTitle, gateslot.NoBugFixedTitle, b.cfg.Slug)
	switch {
	case cause == EscalationDecision && b.cfg.ScopeClosed && !b.atHardCap(round):
		return fmt.Sprintf(`Way forward: %s: rule each finding the record already asks for in scope with "lym loom circling continue %s --in-scope <finding-id>", which hands it to the next round's fixer, record every other call on the run with "lym loom decision rule %s --by parent", file only work the run does not do as a board note in the task's project, and decide with %s.`, closedScope, b.cfg.Slug, b.cfg.Slug, decide)
	case cause == EscalationDecision && b.cfg.ScopeClosed:
		return fmt.Sprintf(`Way forward: %s: record every other call on the run with "lym loom decision rule %s --by parent", file only work the run does not do as a board note in the task's project, then decide with %s.`, closedScope, b.cfg.Slug, decide)
	case cause == EscalationDecision:
		return fmt.Sprintf(`Way forward: record each answer with "lym loom decision add %s --by parent", one entry per answered finding, then decide with %s.`, b.cfg.Slug, decide)
	}
	return fmt.Sprintf("Way forward: decide with %s.", decide)
}

// escalationReason is the Awaiting Reason of an escalated round.
// It names the segment, the round, the cause and, when one was rendered, the brief path.
// It also names the verbs that record the decision and the resume command.
// The circling verbs take the slug, while the resume command addresses the cwd worktree's own run.
// At or past the hard cap, whatever the cause, the decide clause names accept alone.
// For cause decision the decide clause opens with recording the answer through `lym loom decision add`.
// On a segment whose scope is closed, it opens with recording a bug entry's finding through that verb.
// It then names recording each other call as a ruling and filing only outside work as a board note.
func (b *Bouncer) escalationReason(round int, cause EscalationCause, briefPath string) string {
	verbSuffix := ""
	if b.cfg.Slug != "" {
		verbSuffix = " " + b.cfg.Slug
	}
	reason := fmt.Sprintf("bouncer %s: round %d escalated to the parent (cause: %s)", b.cfg.Name, round, cause)
	if briefPath != "" {
		reason += fmt.Sprintf("; brief at %s", briefPath)
	}
	recordAnswer := ""
	switch {
	case cause == EscalationDecision && b.cfg.ScopeClosed:
		recordAnswer = fmt.Sprintf("record a finding that asks only for a bug entry's `%s` or `%s` entry with `lym loom decision add%s --by parent`, "+
			"since the task's scope is closed, record every other call on the run with \"lym loom decision rule%s --by parent\", file only work the run does not do as a board note in the task's project, then ",
			gateslot.NoTestSeamTitle, gateslot.NoBugFixedTitle, verbSuffix, verbSuffix)
	case cause == EscalationDecision:
		recordAnswer = fmt.Sprintf("record the answer with `lym loom decision add%s`, then ", verbSuffix)
	}
	if b.atHardCap(round) {
		return reason + fmt.Sprintf("; the round is at or past the perch's hard cap, so it can only be accepted: %sdecide with `lym loom circling accept%s`, then run `lym loom resume` in the task worktree to resume", recordAnswer, verbSuffix)
	}
	return reason + fmt.Sprintf("; %sdecide with `lym loom circling accept%s` or `lym loom circling continue%s`, then run `lym loom resume` in the task worktree to resume", recordAnswer, verbSuffix, verbSuffix)
}
