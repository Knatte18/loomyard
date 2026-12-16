// nudge.go implements the dobby's own nudge of a stalled running run, sent before a piecer takes the stall.
// The dobby asks the agent holding the row for its state through creel and waits nudgeReplyWait for the run to move.
// It reads the reply itself, so no agent is spent reading the message journal.
// A run that leaves its row visit after the nudge, before the stall goes on, records a lym-settle event.
// A stall that stands goes on with the nudge's outcome in its line.

package dobbyengine

import (
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

const (
	// nudgePrefix opens the nudge the dobby sends an agent, and the line the orch gets for a run that moved after it.
	nudgePrefix = "[dobby nudge]"
	// nudgeReplyWait is how long, net of machine sleeps and pauses, the run has to move before its stall goes on.
	nudgeReplyWait = 10 * time.Minute
	// nudgeReplyMax is the most runes of a reply the stall's line quotes.
	nudgeReplyMax = 300
)

// NudgeReading is what came of a nudge so far.
// The zero value is a nudge with no reply yet.
type NudgeReading struct {
	// Replied reports whether the nudged agent replied, and Reply is the reply's text.
	Replied bool
	Reply   string
	// Unanswered reports whether creel ended the nudge with no reply: recorded unanswered, or returned undelivered.
	Unanswered bool
}

// NudgeState is the dobby's one nudge at a running child's row visit, kept in the run's knock-off memory.
// A row visit gets at most one nudge.
// A later stall at the same visit goes on with this nudge's outcome once the nudge's wait has ended.
type NudgeState struct {
	// Place is the row visit the nudge was sent at, as a stall's place names it.
	Place string `json:"place"`
	// Stall is the key of the stall the nudge was sent for.
	Stall string `json:"stall"`
	// Agent is the strand the nudge went to, and ID its creel message id.
	Agent string `json:"agent"`
	ID    int64  `json:"id"`
	// At is when the nudge was sent.
	At time.Time `json:"at"`
	// Replied, Reply and Unanswered are what came of the nudge, as NudgeReading words them.
	Replied    bool   `json:"replied,omitempty"`
	Reply      string `json:"reply,omitempty"`
	Unanswered bool   `json:"unanswered,omitempty"`
	// HandedAt is when the stall went on with the nudge's outcome, zero before it did.
	HandedAt time.Time `json:"handed_at,omitzero"`
}

// nudgeTakesStall reports whether the dobby nudges before stall goes on: a stall of a running child's agents or row.
func nudgeTakesStall(stall StallState) bool {
	return stall.Kind == stallKindIdle || stall.Kind == stallKindOverrun
}

// nudgeTakesIdle reports whether the idle stall a quiet finding opens for the running run goes to the dobby's nudge.
// child is the run's child, and agent the strand the run notices read with the newest activity, empty for none.
// It holds where the run's level reads and gives lym both the chase and the nudge.
// Both nudge seams must be wired, an agent read, and no declared wait may hold the idle stall off.
// A batten run halted at its own row opens no idle stall, so its child's quiet notice is never held for a nudge.
// Such a stall's chase spends a piecer only once the nudge has gone unheeded.
// read is false when the level or the declared wait does not read, and takes is then false.
func (d *daemon) nudgeTakesIdle(run RunView, child ChildReading, agent string) (takes, read bool) {
	seams := d.deps.KnockOff
	if run.State != runStateRunning || agent == "" || seams.Level == nil || seams.Nudge == nil || seams.NudgeReply == nil {
		return false, true
	}
	level, err := seams.Level(run.Slug)
	if err != nil {
		return false, false
	}
	if !lymActs(stopclass.ActionChase, level) || !lymActs(stopclass.ActionNudgeAwait, level) {
		return false, true
	}
	waiting, read := d.declaredWait(run.Slug, run, child)
	return read && !waiting, read
}

// nudgeFirst runs the dobby's nudge for stall, whose chase is due, before the stall goes on.
// It answers waiting while the nudge is sent or its wait runs, and the stall then goes nowhere this tick.
// Otherwise it answers the nudge's outcome, which the stall's line carries, or "" when no nudge went.
// No nudge goes where the settlement table's nudge row does not answer lym at level.
// None goes either where no seam is wired, or where the run notices of this tick read no agent of the run.
// A nudge that does not send is logged, and the stall goes on with no outcome.
// A nudge already sent is waited out and reported whatever the level now is.
// The wait counts time net of sleeps and paused, and ends early when creel ends the nudge with no reply.
// A reply alone does not end it, since the run has to move.
// place is the row visit the child is at now, which a new nudge records as its own.
func (d *daemon) nudgeFirst(ctx context.Context, now time.Time, slug, place string, level AutonomyLevel, stall StallState, nudge *NudgeState, sleeps, paused []pauserecord.Interval) (waiting bool, outcome string) {
	seams := d.deps.KnockOff
	if !nudgeTakesStall(stall) {
		return false, ""
	}
	if nudge.ID == 0 {
		agent := d.rowAgents[slug]
		if agent == "" || seams.Nudge == nil || seams.NudgeReply == nil || !lymActs(stopclass.ActionNudgeAwait, level) {
			return false, ""
		}
		id, err := seams.Nudge(ctx, slug, agent, nudgeText(slug, stall))
		if err != nil {
			d.knockOffFailures.Fail(slug+"|nudge", "dobbyengine: the nudge did not reach the agent; the stall goes on without it", "slug", slug, "agent", agent, "error", err)
			return false, ""
		}
		d.knockOffFailures.Recover(slug+"|nudge", "dobbyengine: nudges reach the agents again", "slug", slug)
		*nudge = NudgeState{Place: place, Stall: stall.Key, Agent: agent, ID: id, At: now}
		d.logLine(now, fmt.Sprintf("nudged %s for %s %s as creel message #%d", agent, slug, stall.Key, id))
		return true, ""
	}
	if nudge.HandedAt.IsZero() {
		if !nudge.Replied && !nudge.Unanswered {
			reading, err := seams.NudgeReply(ctx, nudge.ID)
			if err != nil {
				d.knockOffFailures.Fail(slug+"|nudge-reply", "dobbyengine: the reply to the nudge does not read", "slug", slug, "id", nudge.ID, "error", err)
			} else {
				d.knockOffFailures.Recover(slug+"|nudge-reply", "dobbyengine: the reply to the nudge reads again", "slug", slug)
				nudge.Replied, nudge.Reply, nudge.Unanswered = reading.Replied, reading.Reply, reading.Unanswered
			}
		}
		if !nudge.Unanswered && pauserecord.AwakeSince(nudge.At, now, sleeps, paused) < nudgeReplyWait {
			return true, ""
		}
		nudge.HandedAt = now
	}
	return false, nudgeOutcome(*nudge)
}

// nudgeText renders the nudge sent to the agent holding the row of the run slug, stalled as stall.
func nudgeText(slug string, stall StallState) string {
	return fmt.Sprintf("%s %s: your run was read stalled at %s at %s. "+
		"Reply with your state in one line, saying what holds you if anything does, then carry on with the row.",
		nudgePrefix, slug, stall.Row, stall.Since.UTC().Format(time.RFC3339))
}

// nudgeOutcome renders what came of nudge as the tail of its stall's line.
func nudgeOutcome(nudge NudgeState) string {
	outcome := fmt.Sprintf("; the dobby nudged %s as creel message #%d at %s", nudge.Agent, nudge.ID, nudge.At.UTC().Format(time.RFC3339))
	switch {
	case nudge.Replied:
		outcome += ", which replied: " + oneLineCut(nudge.Reply, nudgeReplyMax)
	case nudge.Unanswered:
		outcome += ", which gave no reply: creel recorded the nudge unanswered or returned it"
	default:
		outcome += fmt.Sprintf(", which gave no reply within %d minutes", int(nudgeReplyWait.Minutes()))
	}
	return outcome
}

// sameNudge reports whether two nudges hold the same facts, comparing times as instants.
func sameNudge(x, y NudgeState) bool {
	return x.Place == y.Place && x.Stall == y.Stall && x.Agent == y.Agent && x.ID == y.ID && x.At.Equal(y.At) &&
		x.Replied == y.Replied && x.Reply == y.Reply && x.Unanswered == y.Unanswered &&
		x.HandedAt.Equal(y.HandedAt)
}

// carryNudge returns the recorded nudge as it goes on at the child's current reading.
// The nudge is kept while the child runs at the row visit it was sent at, and dropped once it does not.
// A child running at another row visit before the stall went on records a lym-settle event.
// A child that stopped running records none.
func (d *daemon) carryNudge(ctx context.Context, slug string, child ChildReading, nudge NudgeState) NudgeState {
	if nudge.ID == 0 || child.State != childStateRunning {
		return NudgeState{}
	}
	if stallPlace(child) == nudge.Place {
		return nudge
	}
	if nudge.HandedAt.IsZero() {
		d.recordNudgeSettle(ctx, slug, nudge)
	}
	return NudgeState{}
}

// recordNudgeSettle records the stall nudge was sent for as a lym-settle event.
// The event goes to the batched report when the dobby's beam.orch_wake_batched lists lym-settle at the run's level.
// Otherwise, or when the batched append fails, a line names the settle to the orch at once,
// and the event records a wake when that line was sent.
func (d *daemon) recordNudgeSettle(ctx context.Context, slug string, nudge NudgeState) {
	what := fmt.Sprintf("the stall %s ended after the dobby's nudge #%d to %s", nudge.Stall, nudge.ID, nudge.Agent)
	if nudge.Replied {
		what += ", which replied: " + oneLineCut(nudge.Reply, nudgeReplyMax)
	}
	if d.deps.RecordEvents != nil && d.deliversBatched(slug, hubevents.ClassLymSettle) {
		if d.recordRunEvent(hubevents.KindSettle, slug, what, hubevents.ClassLymSettle, hubevents.DeliveryBatched) == nil {
			return
		}
	}
	delivery := hubevents.DeliveryWake
	if d.deps.KnockOff.Orch == nil || d.sendOrch(ctx, slug, fmt.Sprintf("%s %s: %s", nudgePrefix, slug, what)) != nil {
		delivery = hubevents.DeliveryBatched
	}
	_ = d.recordRunEvent(hubevents.KindSettle, slug, what, hubevents.ClassLymSettle, delivery)
}
