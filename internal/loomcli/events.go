// events.go records the verbs that settle a run's stop in the hub's event record.
// It also holds the --why flag those verbs share.

package loomcli

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/spf13/cobra"
)

const (
	// whyFlag names the flag that carries the reason of a settling call.
	whyFlag = "why"
	// whyFlagHelp is the help text of whyFlag.
	whyFlagHelp = "the reason for this call, recorded in the hub's event record"
)

// eventWriter appends one draft to the hub's event record.
// A nil eventWriter records nothing.
type eventWriter func(draft hubevents.Draft)

// hubEventWriter returns the eventWriter of the hub at hubPath.
// A failed append is logged by the record and never fails the verb that made it.
func hubEventWriter(hubPath string) eventWriter {
	boardDir := fabriclayout.BoardDir(hubPath)
	return func(draft hubevents.Draft) { boardengine.RecordEvents(boardDir, draft) }
}

// settle records that the calling session settled the stop of the run slug, with what it did and why.
// An arbiter's call is recorded as the arbiter's own lym-settle.
func (write eventWriter) settle(slug, what, why string) {
	if write == nil {
		return
	}
	write(loomengine.SettleEventDraft(slug, what, why))
}

// recordSettle records a settling call on this worktree's run, and records nothing before the hub is resolved.
func (c *loomCLI) recordSettle(what, why string) {
	if c.location == nil || c.location.HubPath == "" {
		return
	}
	hubEventWriter(c.location.HubPath).settle(seedSlug(c.location.WorktreeName), what, why)
}

// addGotoWhy gives a goto verb the --why flag and has each move the verb writes record an event.
// Moves a driver makes in process pass through the same hook but never through the verb, so they record nothing.
func (c *loomCLI) addGotoWhy(cmd *cobra.Command) {
	var why string
	cmd.Flags().StringVar(&why, whyFlag, "", whyFlagHelp)
	run := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		prior := c.spec.GotoAdmitted
		c.spec.GotoAdmitted = func(target string) error {
			c.recordSettle("goto "+target, why)
			if prior == nil {
				return nil
			}
			return prior(target)
		}
		return run(cmd, args)
	}
}

// recordAddEvent records a `decision add` call whose entries are now committed.
// The call's rationales are the event's why.
// The Dependency-Await row's in-process call records nothing.
func recordAddEvent(deps decisionDeps, slug string, input decisionInput, entries []loomcore.DecisionEntry) {
	if input.aheadAlign != nil {
		return
	}
	titles := make([]string, 0, len(entries))
	rationales := make([]string, 0, len(entries))
	for _, entry := range entries {
		titles = append(titles, strings.TrimSpace(entry.Title))
		rationales = append(rationales, strings.TrimSpace(entry.Rationale))
	}
	deps.recordEvent.settle(slug, "decision add: "+strings.Join(titles, "; "), strings.Join(rationales, "; "))
}

// noticeOutcome adds to result the notices a decision call held back and the failed copy of its record onto the board.
// Each is added only when there is one.
func noticeOutcome(result map[string]any, heldBack []decisionNoticeHeldBack, recordStoreError string) map[string]any {
	if len(heldBack) > 0 {
		result["notice_held_back"] = heldBack
	}
	if recordStoreError != "" {
		result["record_store_error"] = recordStoreError
	}
	return result
}

// recordReplaceEvent records a `decision replace` call whose record is now committed.
func recordReplaceEvent(deps decisionDeps, slug string, input replaceInput) {
	deps.recordEvent.settle(slug, "decision replace: "+strings.TrimSpace(input.title), input.why)
}
