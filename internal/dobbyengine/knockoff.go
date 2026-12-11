// knockoff.go implements what reaches the operator of a run the dobby drives under autonomy.
// It posts each halt the settlement table makes a knock-off to the hub's Slack program.
// It chases the orch about a stall it leaves unsettled past beam.halt_chase_min.
// It also chases an arbiter attempt left without a driver once the driver start grace has passed,
// and a gate hold or a verify past its budget on the tick it passes it.
// Under full autonomy it also posts such a stall as a knock-off;
// an idle or row-overrun stall is chased and never posted.
// A chased stall covers the later stalls at its stop or row while it stands;
// a chased idle or row-overrun stall covers only those two kinds.
// Under full autonomy the dobby first nudges the agent holding the row of an idle or row-overrun stall itself.
// A batten run halted at one of its own rows gets its posts and chases as a running run's child does.
// It also warns the orch once per episode in which nothing lym posts can reach the operator on Slack.
// The warning applies only when autonomy is halts or full.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// chasePrefix opens every chase line, so the orch can tell a chase from operator input.
const chasePrefix = "[dobby chase]"

// questionChaseMarker sits between a question stall's chase line's key and its question id.
const questionChaseMarker = ": the question #"

// questionChaseOpeningFormat is the opening of a question stall's chase line, filled with the slug, key and question id.
// QuestionChaseID reads the id back from it.
const questionChaseOpeningFormat = chasePrefix + " %s %s" + questionChaseMarker + "%d"

// QuestionChaseID answers the question id that a question stall's chase line names.
// It answers false for any other line, a chase line of another kind of stall included.
func QuestionChaseID(line string) (int64, bool) {
	rest, found := strings.CutPrefix(line, chasePrefix+" ")
	if !found {
		return 0, false
	}
	_, afterMarker, found := strings.Cut(rest, questionChaseMarker)
	if !found {
		return 0, false
	}
	digits, _, _ := strings.Cut(afterMarker, " ")
	id, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

// knockOffPrefix opens every knock-off post; the Slack relay mentions the operator on a post that opens with it.
const knockOffPrefix = slackengine.OperatorPostPrefix + slackengine.KnockOffPhrase

// The ways forward the chase lines name, by the kind of stall.
const (
	// stopWayForward is that of an arbiter or unsettled-halt stall at a child's stop.
	stopWayForward = "settle the stop as its hand-back notice says, by `lym loom resume`, a `goto` or a circling verb; " +
		"for an escalation the drive handed back, rule on it as its relay notice or its escalation record says, " +
		"with a circling verb, `lym loom resume` or a `goto`"
	// battenStopWayForward is that of an arbiter or unsettled-halt stall at a batten run's own stop.
	battenStopWayForward = "settle it from the prime with `lym batten run` or `lym batten goto`, as its hand-back notice says"
	idleWayForward       = "ask the idle agent for its state through creel, and hold the run with `lym tender pause --hold` when it does not move"
	gateWayForward       = "read the processes the gate holds, end the one that hangs, and hold the run with `lym tender pause --hold` when it does not move"
	overrunWayForward    = "read the run's agents, nudge the one holding the row through creel, and hold the run with `lym tender pause --hold` when it does not move"
)

// The kinds of stall the dobby chases.
const (
	// stallKindHalt is a halt handed back to the orch, `settle: orch`, that still stands.
	stallKindHalt = "halt"
	// stallKindDriver is a running child whose driver is dead past the respawn cap.
	stallKindDriver = "driver"
	// stallKindQuestion is an agent's question in creel that is neither answered nor settled.
	stallKindQuestion = "question"
	// stallKindArbiter is an arbiter attempt at a halted stop left without its arbiter, with no driver at work.
	stallKindArbiter = "arbiter"
	// stallKindUnsettled is a halt with no settle stamp, with no driver and no arbiter at work.
	stallKindUnsettled = "unsettled"
	// stallKindIdle is a running child whose agents all stand idle past the quiet window.
	// Its driver is alive and no wait is live or declared.
	stallKindIdle = "idle"
	// stallKindGate is a gate hold of a running run past its bound.
	stallKindGate = "gate"
	// stallKindVerify is a verify of a running run's tree that runs past beam.gate_hold_min.
	stallKindVerify = "verify"
	// stallKindOverrun is a running child that stands at one row past the row's bound, in no declared wait and not at work.
	stallKindOverrun = "overrun"
)

// ErrNoOrchStrand is what the Orch seam returns when no orch strand is recorded to receive a line.
var ErrNoOrchStrand = errors.New("no orch strand is recorded to receive the line")

// HaltReading is what the hand-back of a child's current halt recorded about it: the halt facts.
// It is the zero value while the child stands at no halt whose hand-back recorded them.
type HaltReading struct {
	// Class is the settlement table's class of the halt.
	Class string
	// Settle is who settles it: orch or operator.
	Settle string
	// HaltsAtRow is the halt count at the halt's row, the halt itself among them.
	HaltsAtRow int
	// Key is the halt's key, distinct for every stop.
	Key string
}

// QuestionReading is one question an agent of a run asked in creel that is still open.
type QuestionReading struct {
	// ID is the id of the question's message.
	ID int64
	// From is the strand that asked it.
	From string
	// Asked is when it was sent.
	Asked time.Time
}

// SlackReach is whether what lym posts to Slack can reach the operator.
type SlackReach struct {
	// ButtonOn reports whether the slack button of the dobby's orch is on.
	// The relay drops the mail of an orch whose button is off.
	ButtonOn bool
	// Operator reports whether the relay has a configured operator to mention.
	Operator bool
}

// KnockOffDeps holds the seams of the knock-off posts, the stall chase and the Slack reach warning.
// The hub wiring tells them.
// The child and the pause they read come through the run notices' seams.
// A nil Level runs none of them.
type KnockOffDeps struct {
	// Level reads the beam.autonomy level of the run slug.
	// A failed read is an error, never a level.
	Level func(slug string) (AutonomyLevel, error)
	// Slack leaves one line for the hub's Slack program under the dobby's program name.
	Slack func(ctx context.Context, line string) error
	// Orch carries one line about the run slug for the dobby's orch.
	// The hub wiring hands the line to the dobby's autonomy module, which sends it on to that orch.
	// It returns ErrNoOrchStrand when no orch strand is recorded.
	Orch func(ctx context.Context, slug, line string) error
	// Reach reads whether the dobby's orch has its slack button on and whether the relay has an operator to mention.
	Reach func() (SlackReach, error)
	// Questions reads the open questions the agents of the run slug asked.
	// A nil Questions reads none.
	Questions func(ctx context.Context, slug string) ([]QuestionReading, error)
	// DecisionAfter reports whether a parent decision was recorded in the decision record of the run slug after since.
	// A nil DecisionAfter reads none.
	DecisionAfter func(slug string, since time.Time) (bool, error)
	// Arbiters reads the arbiter attempts of the run slug, lowest number first:
	// the batten run's own when battenRun is set, else its child's.
	// A nil Arbiters, ArbiterLive or ChildDriverLock reads no arbiter or unsettled-halt stall.
	Arbiters func(slug string, battenRun bool) ([]ArbiterAttemptReading, error)
	// ArbiterLive reports whether a strand of the arbiter role of the run slug is live:
	// the batten run's own arbiter when battenRun is set, else its child's.
	ArbiterLive func(ctx context.Context, slug string, battenRun bool) (bool, error)
	// ChildDriverLock reports whether the driver, run or bootstrap lock of the child of the run slug is held.
	ChildDriverLock func(slug string) (bool, error)
	// BattenHalt reads the halt facts of the batten run slug's own stop at one of its rows, from its stop record.
	// A nil BattenHalt reads no batten run's own stop, so none is posted or chased.
	BattenHalt func(slug string) (HaltReading, error)
	// AwaitRows are the rows at which a running child waits on something other than its agents.
	// A child at one of them stands in a declared wait.
	AwaitRows []string
	// DeclaredWait reports whether the records of the run slug declare a wait of its child running at row.
	// A nil DeclaredWait reads none.
	DeclaredWait func(slug, row string) (bool, error)
	// VerifyMarker reads the verify the task worktree of the run slug runs; running is false while none runs its command.
	// A nil VerifyMarker reads no verify stall.
	VerifyMarker func(slug string) (verify VerifyReading, running bool, err error)
	// TimingMedians computes the median per-run time of each phase of each recipe over the landed runs since since.
	// A nil TimingMedians or RowPhase bounds every row at the row-overrun fallback.
	// The dobby's stop cancels ctx.
	TimingMedians func(ctx context.Context, since time.Time) (map[string]map[string]PhaseMedianReading, error)
	// RowPhase returns the phase holding row in a run of recipe, and whether any does.
	RowPhase func(recipe, row string) (string, bool)
	// Nudge sends text to agent, an agent of the run slug, as a question from the dobby, and returns its creel message id.
	// A nil Nudge or NudgeReply sends no nudge, and an idle or row-overrun stall goes on without one.
	Nudge func(ctx context.Context, slug, agent, text string) (int64, error)
	// NudgeReply reads what came so far of the nudge whose creel message id is id, without waiting for it.
	NudgeReply func(ctx context.Context, id int64) (NudgeReading, error)
}

// KnockOffState is the dobby's memory of what it posted and chased about one run, and of the pauses over it.
// It is kept in the run's entry of the state record.
// A restarted dobby reads it, so it sends no post and no chase twice.
type KnockOffState struct {
	// Posts are the knock-off posts whose end event has not come, which the wait reminders remind of.
	Posts []KnockOffPost `json:"posts,omitempty"`
	// Stalls are the stalls the run stands in: those of its stop and its driver, each open question,
	// and those of a running child's agents, gate holds, verify and row.
	Stalls []StallState `json:"stalls,omitempty"`
	// Row is the row the running child stood at when first seen there, zero while the child is not running.
	Row RowSight `json:"row,omitzero"`
	// HeldAt is when a pause first covered the run, zero while none is seen to cover it.
	HeldAt time.Time `json:"held_at,omitzero"`
	// LiftedAt is when the last pause over the run was lifted, zero before any was.
	// A stall first read after it and begun before it counts its chase interval from it.
	LiftedAt time.Time `json:"lifted_at,omitzero"`
	// Nudge is the dobby's nudge at the running child's current row visit, zero while none went.
	Nudge NudgeState `json:"nudge,omitzero"`
}

// KnockOffPost is one knock-off post the dobby made.
type KnockOffPost struct {
	// Key is the key of the halt or stall the post named.
	Key string `json:"key"`
	// At is when the post was made.
	At time.Time `json:"at"`
}

// StallState is one stall of a run that nobody settles.
// It is a halt handed to the orch or a dead driver past its cap.
// It is an agent's open question or an arbiter attempt left without a driver.
// It is also a halt with no settle stamp that nothing works to settle.
// A running child's stall is its agents idle, a gate hold or a verify past its budget, or a row past its bound.
type StallState struct {
	// Key names the stall.
	// A halt stall takes the halt's key.
	// A dead driver's is `driver-<row>-<unix seconds>` and a question's is `question-<id>`.
	// An arbiter stall's is `arbiter-<row>-<attempt number>`.
	// An unsettled halt's is `unsettled-<row>-<history length>-<repeats>`.
	// An idle stall's is `idle-<row>-<unix seconds of the newest activity>`.
	// A gate stall's is `gate-<holder pid>|<start unix nanoseconds>`.
	// A verify stall's is `verify-<pid>-<start unix seconds>`.
	// A row-overrun stall's is `overrun-<row>-<history length>`.
	Key string `json:"key"`
	// Kind is the stall's kind.
	// It is a halt, a driver, a question, an arbiter, an unsettled halt, an idle child, a gate, a verify or an overrun.
	Kind string `json:"kind"`
	// Row is the row the stop stood at when the stall opened.
	Row string `json:"row"`
	// Place is the stop or row visit the stall opened at, which a chase of it covers.
	// A stop's is `stop-<row>-<history length>-<repeats>`, and a running child's row's is `row-<row>-<history length>`.
	// A record that predates it holds none, and such a stall covers nothing and is covered by nothing.
	Place string `json:"place,omitempty"`
	// Since is when the stall began.
	// That is the halt's status write, the first reading of the driver dead past its cap or the question's send time.
	// An arbiter, unsettled-halt, idle or row-overrun stall begins at its first reading.
	// A gate or verify stall begins at the start of its hold or verify.
	Since time.Time `json:"since"`
	// detail is what the chase line of an idle, gate, verify or row-overrun stall names.
	// It is read anew on each tick and never kept.
	detail string
	// StatusModified is the child status's write time when a driver stall opened.
	// A later write means a revived driver wrote it.
	StatusModified time.Time `json:"status_modified,omitzero"`
	// QuestionID and Asker are the message id and the sending strand of a question stall.
	QuestionID int64  `json:"question_id,omitempty"`
	Asker      string `json:"asker,omitempty"`
	// ChasedAt is when the chase was sent, or, under full autonomy, found no orch strand to go to; zero before that.
	ChasedAt time.Time `json:"chased_at,omitzero"`
	// PostedAt is when the stall was posted as a knock-off, zero before it was.
	PostedAt time.Time `json:"posted_at,omitzero"`
	// OrchSentAt is when the post's line reached the orch, or when a post made with the slack button on needed none.
	// It is zero while the line is still owed.
	OrchSentAt time.Time `json:"orch_sent_at,omitzero"`
	// HeldAt is when a pause first covered the stall.
	// A stall that holds it is neither chased nor posted.
	HeldAt time.Time `json:"held_at,omitzero"`
	// LiftedAt is when the pause or the cover over a stall not yet chased ended, from which its chase interval counts anew.
	LiftedAt time.Time `json:"lifted_at,omitzero"`
	// CoveredAt is when a chased stall at the same place first covered this one, zero while none covers it.
	// A covered stall is neither chased nor posted.
	CoveredAt time.Time `json:"covered_at,omitzero"`
}

// lymActs reports whether the settlement table lets lym act alone on action at level, which it read.
func lymActs(action stopclass.Action, level AutonomyLevel) bool {
	return stopclass.Decide(action, stopclass.Reading{Level: level, Read: true}) == stopclass.VerdictLym
}

// knockOffs runs the knock-off posts and the stall chase of each listed run.
// It covers a run with no cancel under way that is running or halted at one of its own batten rows.
// The Slack reach warning runs after them.
// It runs on a probe tick only.
// Such a run whose level reads off keeps no memory, so nothing it did under autonomy is chased or reminded of.
// Any other listed run keeps its memory.
// A paused one has its stalls held and the pause recorded, whatever its level.
// A failure is logged once per episode and never fails the tick.
func (d *daemon) knockOffs(ctx context.Context, now time.Time) {
	seams := d.deps.KnockOff
	if seams.Level == nil || d.deps.RunNotices.ReadChild == nil || !d.probeDue {
		return
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		d.knockOffFailures.Fail("|state", "dobbyengine: the state record is unreadable; no knock-off post or chase this tick", "error", err)
		return
	}
	d.knockOffFailures.Recover("|state", "dobbyengine: the state record reads again for the knock-off posts")
	config, err := d.deps.LoadConfig()
	if err != nil {
		d.knockOffFailures.Fail("|config", "dobbyengine: the beam config does not load; no knock-off post or chase this tick", "error", err)
		return
	}
	d.knockOffFailures.Recover("|config", "dobbyengine: the beam config loads again for the knock-off posts")
	tick := stallTick{config: config, sleeps: current.Sleeps, medians: current.TimingMedians}
	tick.holds, tick.holdsRead = d.readStallHolds(config)
	var autonomous []string
	// mayBeOn is true while any listed run, driven or not, has a level lym chases at or a level that does not read.
	mayBeOn := false
	for _, run := range d.runs {
		recorded := current.Runs[run.Slug].KnockOff
		next := recorded
		// A parked run has no driver at work by design, so its dead driver is no stall.
		driven := run.State == runStateRunning && !run.CancelMarker && !parked(run)
		// A batten run halted at one of its own rows stands at a stop its own driver handed back.
		battenHalted := haltedState(run.State) && !run.CancelMarker && seams.BattenHalt != nil
		level, err := seams.Level(run.Slug)
		if err != nil {
			d.knockOffFailures.Fail(run.Slug+"|level", "dobbyengine: the run's autonomy level is unreadable; no knock-off post or chase", "slug", run.Slug, "error", err)
		} else {
			d.knockOffFailures.Recover(run.Slug+"|level", "dobbyengine: the run's autonomy level reads again", "slug", run.Slug)
		}
		mayBeOn = mayBeOn || err != nil || lymActs(stopclass.ActionChase, level)
		switch {
		case run.State == runStatePaused:
			next = holdKnockOffs(recorded, now)
		case (driven || battenHalted) && err == nil:
			next = KnockOffState{}
			if lymActs(stopclass.ActionChase, level) {
				autonomous = append(autonomous, run.Slug)
				next = d.knockOffRun(ctx, now, run, level, recorded, tick)
			}
		}
		if !sameKnockOffs(recorded, next) {
			d.saveKnockOffs(run.Slug, next)
		}
	}
	d.warnSlackReach(ctx, autonomous, mayBeOn, current.SlackReachWarned)
}

// knockOffRun returns the memory of run after this tick's knock-off post, chases and stall posts, given recorded.
// A halt whose verdict is operator is posted at once.
// A stall is chased once it has stood beam.halt_chase_min, an arbiter stall once it has stood driverStartGrace,
// and a gate or verify stall on the tick it opens.
// Under full autonomy a stall that is not slowness alone is posted as a knock-off.
// The post comes once the chase has stood beam.halt_chase_min.
// Every stall but a halt, driver or question stall counts awake time, net of the machine sleeps the state record holds.
// A stall that a chased stall at its place covers is neither chased nor posted.
// A post stays in the memory until its end event: the run leaving the halt, or the stall ending or being held.
// A stop, a pause record or a liveness that does not read keeps the recorded memory.
func (d *daemon) knockOffRun(ctx context.Context, now time.Time, run RunView, level AutonomyLevel, recorded KnockOffState, tick stallTick) KnockOffState {
	slug := run.Slug
	chaseAfter := time.Duration(tick.config.HaltChaseMin) * time.Minute
	stop, ok := d.readKnockOffStop(slug, run)
	if !ok {
		return recorded
	}
	child := stop.reading
	pause, err := d.deps.RunNotices.Pause(slug)
	if err != nil {
		d.knockOffFailures.Fail(slug+"|pause", "dobbyengine: the pause record is unreadable; no knock-off post or chase", "slug", slug, "error", err)
		return recorded
	}
	d.knockOffFailures.Recover(slug+"|pause", "dobbyengine: the pause record reads again for the knock-off posts", "slug", slug)
	haltKey := ""
	if child.State != childStateRunning {
		haltKey = child.Halt.Key
	}

	var next KnockOffState
	// unasked is true while the open questions do not read, and no question is then chased.
	unasked := false
	// unreadKinds are the stall kinds whose read failed this tick, and none of their stalls is chased.
	var unreadKinds []string
	if pause.Covered {
		next = holdKnockOffs(recorded, now)
	} else {
		next.LiftedAt = recorded.LiftedAt
		if !recorded.HeldAt.IsZero() {
			next.LiftedAt = now
		}
		own, ok := d.readRunStall(ctx, now, slug, stop, haltKey, recorded.Stalls, next.LiftedAt)
		if !ok {
			return recorded
		}
		next.Stalls = append(next.Stalls, own...)
		var questions []StallState
		questions, unasked = d.readQuestionStalls(ctx, now, slug, child, recorded.Stalls, next.LiftedAt)
		next.Stalls = append(next.Stalls, questions...)
		if child.State == childStateRunning && !stop.battenRun {
			var running []StallState
			running, next.Row, unreadKinds = d.readRunningStalls(ctx, now, run, child, pause.Intervals, recorded, tick, next.LiftedAt)
			next.Stalls = append(next.Stalls, running...)
		}
		next.Nudge = d.carryNudge(ctx, slug, child, recorded.Nudge)
	}

	next.Posts = openPosts(recorded.Posts, next.Stalls, haltKey)
	if haltKey != "" && child.Halt.Settle == string(stopclass.VerdictOperator) && !postedKey(next.Posts, haltKey) {
		if err := d.deps.KnockOff.Slack(ctx, knockOffHaltLine(slug, child)); err != nil {
			logger.Warn("dobbyengine: a knock-off was not posted to Slack; the next probe tick tries again", "slug", slug, "halt", haltKey, "error", err)
		} else {
			next.Posts = append(next.Posts, KnockOffPost{Key: haltKey, At: now})
			d.recordEvent(hubevents.KindKnockOff, slug, eventText(knockOffHaltLine(slug, child)))
		}
	}
	for i := range next.Stalls {
		stall := &next.Stalls[i]
		if (unasked && stall.Kind == stallKindQuestion) || slices.Contains(unreadKinds, stall.Kind) {
			continue
		}
		if coverStall(next.Stalls, i, now) {
			continue
		}
		d.chaseStall(ctx, now, slug, level, stop, stall, &next.Nudge, &next.Posts, chaseAfter, tick.sleeps, pause.Intervals)
	}
	return next
}

// coverStall reports whether a chased stall covers stalls[i] at now, and records on it when the cover began or ended.
// A stall not yet chased nor held is covered while another stall at its place stands chased and not held.
// A chased stall that is slowness alone covers only a stall that is slowness alone.
// Once the cover ends, the stall's chase interval counts anew from now.
func coverStall(stalls []StallState, i int, now time.Time) bool {
	stall := &stalls[i]
	if !stall.ChasedAt.IsZero() || !stall.HeldAt.IsZero() {
		return false
	}
	covered := slices.ContainsFunc(stalls, func(by StallState) bool {
		return by.Place != "" && by.Place == stall.Place && !by.ChasedAt.IsZero() && by.HeldAt.IsZero() &&
			(!slowKind(by.Kind) || slowKind(stall.Kind))
	})
	switch {
	case covered && stall.CoveredAt.IsZero():
		stall.CoveredAt = now
	case !covered && !stall.CoveredAt.IsZero():
		stall.CoveredAt, stall.LiftedAt = time.Time{}, now
	}
	return covered
}

// holdKnockOffs returns memory with the run and every stall held since now, unless held already.
// The held stalls' posts are left out, so their reminders stop.
// The row sight is kept, since the row clock leaves paused intervals out, and so is the nudge of the row visit.
func holdKnockOffs(memory KnockOffState, now time.Time) KnockOffState {
	held := KnockOffState{HeldAt: memory.HeldAt, LiftedAt: memory.LiftedAt, Row: memory.Row, Nudge: memory.Nudge}
	if held.HeldAt.IsZero() {
		held.HeldAt = now
	}
	for _, stall := range memory.Stalls {
		if stall.HeldAt.IsZero() {
			stall.HeldAt = now
		}
		held.Stalls = append(held.Stalls, stall)
	}
	for _, post := range memory.Posts {
		if !slices.ContainsFunc(memory.Stalls, func(stall StallState) bool { return stall.Key == post.Key }) {
			held.Posts = append(held.Posts, post)
		}
	}
	return held
}

// liftStall returns a recorded stall as it goes on with no pause covering it.
// One not yet chased is no longer held, and its chase interval counts from now.
// One already chased stays held, so a stall gets one chase and at most one knock-off post.
func liftStall(stall StallState, now time.Time) StallState {
	if !stall.HeldAt.IsZero() && stall.ChasedAt.IsZero() {
		stall.HeldAt, stall.LiftedAt = time.Time{}, now
	}
	return stall
}

// openPosts returns the recorded posts whose end event has not come.
// A stall's post stands while the stall is not held.
// Any other post is of a halt, and stands while the child is at the halt of haltKey.
func openPosts(recorded []KnockOffPost, stalls []StallState, haltKey string) []KnockOffPost {
	var open []KnockOffPost
	for _, post := range recorded {
		i := slices.IndexFunc(stalls, func(stall StallState) bool { return stall.Key == post.Key })
		if (i >= 0 && stalls[i].HeldAt.IsZero()) || (i < 0 && post.Key == haltKey) {
			open = append(open, post)
		}
	}
	return open
}

// readRunStall returns the stalls of its own the stop of slug stands in, in the order they are chased.
// It carries over the recorded one of each that is the same stall.
// A new stall takes the place the stop stands at.
// One that began before lifted, when the last pause over the run lifted, counts from lifted.
// haltKey is the key of the halt the stop stands at, empty for none.
// At a halted stop the stalls are an arbiter stall, an unsettled-halt stall and a halt stall:
// a halt whose verdict is orch.
// A driver stall is a running child whose driver is dead past its respawn cap.
// ok is false when a liveness, lock or arbiter read the stalls need failed.
// A halt stamped with who settles it goes on without an arbiter or unsettled-halt stall instead.
// An exception is a halt whose recorded stalls hold one:
// its own chase and knock-off post survive the failed read, and a recorded stop stall keeps its memory.
func (d *daemon) readRunStall(ctx context.Context, now time.Time, slug string, stop knockOffStop, haltKey string, recorded []StallState, lifted time.Time) ([]StallState, bool) {
	child := stop.reading
	var stalls []StallState
	carry := func(stall StallState, same func(StallState) bool) {
		if i := slices.IndexFunc(recorded, same); i >= 0 {
			stall = liftStall(recorded[i], now)
		} else {
			stall.Place = stallPlace(child)
			if lifted.After(stall.Since) {
				stall.LiftedAt = lifted
			}
		}
		stalls = append(stalls, stall)
	}
	var found []StallState
	if haltedState(child.State) {
		var ok bool
		if found, ok = d.readStopStall(ctx, now, slug, stop); !ok && (child.Halt.Settle == "" || holdsStopStall(recorded)) {
			return nil, false
		}
	}
	if haltKey != "" && child.Halt.Settle == string(stopclass.VerdictOrch) {
		since := child.Modified
		if since.IsZero() {
			since = now
		}
		found = append(found, StallState{Key: haltKey, Kind: stallKindHalt, Row: child.CurrentProducer, Since: since})
	}
	for _, stall := range found {
		carry(stall, func(held StallState) bool { return held.Kind == stall.Kind && held.Key == stall.Key })
	}
	if child.State != childStateRunning || child.RespawnCap == 0 {
		return stalls, true
	}
	alive, err := d.deps.RunNotices.DriverAlive(ctx, slug)
	if err != nil {
		d.knockOffFailures.Fail(slug+"|driver", "dobbyengine: the child's driver liveness is unreadable; no driver chase", "slug", slug, "error", err)
		return nil, false
	}
	d.knockOffFailures.Recover(slug+"|driver", "dobbyengine: the child's driver liveness reads again for the driver chase", "slug", slug)
	if !alive {
		driver := StallState{
			Key:  fmt.Sprintf("driver-%s-%d", child.CurrentProducer, now.Unix()),
			Kind: stallKindDriver, Row: child.CurrentProducer, Since: now, StatusModified: child.Modified,
		}
		carry(driver, func(held StallState) bool {
			return held.Kind == stallKindDriver && held.Row == child.CurrentProducer && held.StatusModified.Equal(child.Modified)
		})
	}
	return stalls, true
}

// stallPlace returns the place a stall takes that opens while the stop reads as child.
// A running child's place is its row and history length, and any other's its stop: row, history length and repeats.
func stallPlace(child ChildReading) string {
	if child.State == childStateRunning {
		return fmt.Sprintf("row-%s-%d", child.CurrentProducer, child.HistoryLen)
	}
	return fmt.Sprintf("stop-%s-%d-%d", child.CurrentProducer, child.HistoryLen, child.LastRepeats)
}

// holdsStopStall reports whether recorded holds an arbiter or unsettled-halt stall.
func holdsStopStall(recorded []StallState) bool {
	return slices.ContainsFunc(recorded, func(stall StallState) bool {
		return stall.Kind == stallKindArbiter || stall.Kind == stallKindUnsettled
	})
}

// readQuestionStalls returns one stall for each open question of the agents of slug.
// It carries over the recorded one of the same question.
// A question with no record takes the place child stands at.
// One asked before lifted, when the last pause over the run lifted, counts from lifted.
// unread is true when the questions do not read; the recorded question stalls are then returned as they go on.
func (d *daemon) readQuestionStalls(ctx context.Context, now time.Time, slug string, child ChildReading, recorded []StallState, lifted time.Time) (stalls []StallState, unread bool) {
	if d.deps.KnockOff.Questions == nil {
		return nil, false
	}
	questions, err := d.deps.KnockOff.Questions(ctx, slug)
	if err != nil {
		d.knockOffFailures.Fail(slug+"|questions", "dobbyengine: the agents' open questions are unreadable; no question chase", "slug", slug, "error", err)
		for _, stall := range recorded {
			if stall.Kind == stallKindQuestion {
				stalls = append(stalls, liftStall(stall, now))
			}
		}
		return stalls, true
	}
	d.knockOffFailures.Recover(slug+"|questions", "dobbyengine: the agents' open questions read again", "slug", slug)
	for _, question := range questions {
		stall := StallState{
			Key: fmt.Sprintf("question-%d", question.ID), Kind: stallKindQuestion, Row: child.CurrentProducer,
			Since: question.Asked, QuestionID: question.ID, Asker: question.From,
		}
		if i := slices.IndexFunc(recorded, func(held StallState) bool { return held.Key == stall.Key }); i >= 0 {
			stall = liftStall(recorded[i], now)
		} else {
			stall.Place = stallPlace(child)
			if lifted.After(stall.Since) {
				stall.LiftedAt = lifted
			}
		}
		stalls = append(stalls, stall)
	}
	return stalls, false
}

// chaseStall sends stall its chase line once it has stood chaseAfter.
// An arbiter stall is chased once it has stood driverStartGrace, and a gate or verify stall at once.
// A piecer takes the chase of an operational stall in place of the line, where the settlement table gives it one.
// Where the table lets it, the dobby first nudges the agent holding an idle or row-overrun stall's row, and waits.
// The stall's line then ends with what came of the nudge.
// No knock-off post goes while the piecer works on it.
// Under full autonomy a chase that finds no orch strand counts as sent, so the post still follows.
// Such a chase records no chase event, since its line reached no one.
// Under full autonomy it posts the stall as a knock-off once the chase has stood chaseAfter more.
// An idle or row-overrun stall, being slowness alone, is never posted.
// A halt, driver or question stall counts wall time, and any other awake time net of sleeps.
// It appends that post to posts.
// The line of a post made while the orch's slack button is off or unreadable goes to the orch too.
// The relay drops the post while the button is off.
// A send that fails is tried again on the next probe tick.
// A held stall is left alone.
func (d *daemon) chaseStall(ctx context.Context, now time.Time, slug string, level AutonomyLevel, stop knockOffStop, stall *StallState, nudge *NudgeState, posts *[]KnockOffPost, chaseAfter time.Duration, sleeps, paused []pauserecord.Interval) {
	seams := d.deps.KnockOff
	child := stop.reading
	if !stall.HeldAt.IsZero() {
		return
	}
	stood := func(from time.Time) time.Duration { return stallElapsed(stall.Kind, from, now, sleeps) }
	if stall.ChasedAt.IsZero() {
		from := stall.Since
		if stall.LiftedAt.After(from) {
			from = stall.LiftedAt
		}
		if stood(from) < chaseDue(stall.Kind, chaseAfter) {
			return
		}
		line := d.chaseLine(now, slug, stop, *stall)
		if piecerTakesStall(stop, *stall) {
			waiting, outcome := d.nudgeFirst(ctx, now, slug, stallPlace(child), level, *stall, nudge, sleeps, paused)
			if waiting {
				return
			}
			line += outcome
			if d.offerPiecer(ctx, now, piecerStop{slug: slug, key: stall.Key, class: hubevents.ClassChase, line: line, child: child}) {
				stall.ChasedAt = now
				return
			}
		}
		err := d.sendOrch(ctx, slug, line)
		if err == nil || (lymActs(stopclass.ActionKnockOff, level) && errors.Is(err, ErrNoOrchStrand)) {
			stall.ChasedAt = now
		}
		if err == nil {
			_ = d.recordRunEvent(hubevents.KindChase, slug, eventText(line), hubevents.ClassChase, hubevents.DeliveryWake)
		}
		return
	}
	if stall.PostedAt.IsZero() {
		if !lymActs(stopclass.ActionKnockOff, level) || slowKind(stall.Kind) || stood(stall.ChasedAt) < chaseAfter || d.piecerInFlight(slug, stall.Key) {
			return
		}
		postLine := stallPostLine(now, slug, child, *stall)
		if err := seams.Slack(ctx, postLine); err != nil {
			logger.Warn("dobbyengine: a stalled knock-off was not posted to Slack; the next probe tick tries again", "slug", slug, "stall", stall.Key, "error", err)
			return
		}
		stall.PostedAt = now
		d.recordEvent(hubevents.KindKnockOff, slug, eventText(postLine))
		*posts = append(*posts, KnockOffPost{Key: stall.Key, At: now})
		if reach, err := seams.Reach(); err == nil && reach.ButtonOn {
			stall.OrchSentAt = now
		}
	}
	if !stall.OrchSentAt.IsZero() {
		return
	}
	// The line is rendered as of the post, so a retry sends the very line Slack got.
	if d.sendOrch(ctx, slug, stallPostLine(stall.PostedAt, slug, child, *stall)) == nil {
		stall.OrchSentAt = now
	}
}

// sendOrch sends line about the run slug to the orch, and returns the send's error.
// A failure is logged once per episode.
func (d *daemon) sendOrch(ctx context.Context, slug, line string) error {
	err := d.deps.KnockOff.Orch(ctx, slug, line)
	if err != nil {
		d.knockOffFailures.Fail(slug+"|orch", "dobbyengine: a line about a stall did not reach the orch", "slug", slug, "error", err)
		return err
	}
	d.knockOffFailures.Recover(slug+"|orch", "dobbyengine: a line reaches the orch again", "slug", slug)
	return nil
}

// chaseLine renders the chase line of stall at stop:
// what stands unsettled, since when or for how long, and the way forward.
// A halt or unsettled-halt stall whose run's decision record took a parent decision after the halt says so.
// It then names `lym loom resume`.
func (d *daemon) chaseLine(now time.Time, slug string, stop knockOffStop, stall StallState) string {
	child := stop.reading
	minutes := int(now.Sub(stall.Since).Minutes())
	since := stall.Since.UTC().Format(time.RFC3339)
	stopWay := stopWayForward
	if stop.battenRun {
		stopWay = battenStopWayForward
	}
	var line string
	switch stall.Kind {
	case stallKindDriver:
		return fmt.Sprintf("%s %s %s: the driver at %s is dead past its respawn cap for %d minutes; way forward: %s",
			chasePrefix, slug, stall.Key, stall.Row, minutes, loomStartRemedy)
	case stallKindQuestion:
		return fmt.Sprintf(questionChaseOpeningFormat, slug, stall.Key, stall.QuestionID) +
			fmt.Sprintf(" from %s is unanswered for %d minutes; way forward: answer it with `lym creel post --reply %d \"<text>\"` when you hold it, else read it with `lym creel log --id %d`",
				stall.Asker, minutes, stall.QuestionID, stall.QuestionID)
	case stallKindArbiter:
		return fmt.Sprintf("%s %s %s: %s at %s with its arbiter missing since %s, no driver holding the run and no arbiter strand live; way forward: %s",
			chasePrefix, slug, stall.Key, child.State, stall.Row, since, stopWay)
	case stallKindIdle:
		return fmt.Sprintf("%s %s %s: running at %s with every agent idle since %s, its driver alive and no wait recorded; way forward: %s",
			chasePrefix, slug, stall.Key, stall.Row, stall.detail, idleWayForward)
	case stallKindGate:
		return fmt.Sprintf("%s %s %s: %s; way forward: %s", chasePrefix, slug, stall.Key, stall.detail, gateWayForward)
	case stallKindVerify:
		return fmt.Sprintf("%s %s %s: running at %s, %s; way forward: %s", chasePrefix, slug, stall.Key, stall.Row, stall.detail, gateWayForward)
	case stallKindOverrun:
		return fmt.Sprintf("%s %s %s: running at %s %s; way forward: %s", chasePrefix, slug, stall.Key, stall.Row, stall.detail, overrunWayForward)
	case stallKindUnsettled:
		line = fmt.Sprintf("%s %s %s: %s at %s since %s with no settle stamp, no driver holding the run and no arbiter strand live; way forward: %s",
			chasePrefix, slug, stall.Key, child.State, stall.Row, since, stopWay)
	default:
		line = fmt.Sprintf("%s %s %s: %s at %s for %d minutes with settle: orch, and nothing settled it; way forward: settle the halt",
			chasePrefix, slug, stall.Key, child.State, stall.Row, minutes)
	}
	if d.decisionAfter(slug, stall.Since) {
		line += `; a parent decision was recorded after the halt and the run was not resumed: run "lym loom resume" in the task worktree`
	}
	return line
}

// decisionAfter reports whether the run slug's decision record took a parent decision after since.
// A nil seam or a failed read reads none, logged once per episode.
func (d *daemon) decisionAfter(slug string, since time.Time) bool {
	if d.deps.KnockOff.DecisionAfter == nil {
		return false
	}
	after, err := d.deps.KnockOff.DecisionAfter(slug, since)
	if err != nil {
		d.knockOffFailures.Fail(slug+"|decision", "dobbyengine: the run's decision record is unreadable; the chase names no decision", "slug", slug, "error", err)
		return false
	}
	d.knockOffFailures.Recover(slug+"|decision", "dobbyengine: the run's decision record reads again", "slug", slug)
	return after
}

// knockOffHaltLine renders the knock-off post of a halt whose verdict is operator:
// the halt, what lym tried and the one action it asks for.
func knockOffHaltLine(slug string, child ChildReading) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s %s: %s at %s, class %s, halt %d at this row; lym settled what its bounds allow and handed the halt back",
		knockOffPrefix, slug, child.Halt.Key, child.State, child.CurrentProducer, child.Halt.Class, child.Halt.HaltsAtRow)
	if child.Error != "" {
		fmt.Fprintf(&b, "; waiting: %s", oneLineCut(pairRelative(child.Error, child.PairDir), runNoticeErrorMax))
	}
	b.WriteString("; way forward: reply here with how to settle it")
	return b.String()
}

// stallPostLine renders the knock-off post, made at now, of a stall left unsettled after its chase.
func stallPostLine(now time.Time, slug string, child ChildReading, stall StallState) string {
	what := fmt.Sprintf("%s at %s with settle: orch", child.State, stall.Row)
	switch stall.Kind {
	case stallKindDriver:
		what = fmt.Sprintf("the driver at %s is dead past its respawn cap", stall.Row)
	case stallKindQuestion:
		what = fmt.Sprintf("the question #%d from %s is unanswered", stall.QuestionID, stall.Asker)
	case stallKindArbiter:
		what = fmt.Sprintf("%s at %s with its arbiter missing", child.State, stall.Row)
	case stallKindUnsettled:
		what = fmt.Sprintf("%s at %s with no settle stamp", child.State, stall.Row)
	case stallKindGate:
		what = fmt.Sprintf("a gate slot held at %s past its bound", stall.Row)
	case stallKindVerify:
		what = fmt.Sprintf("the verify at %s running past %s", stall.Row, keyName(gateHoldMinKey))
	}
	return fmt.Sprintf("%s %s %s: %s for %d minutes; nothing settled it since its chase fell due at %s; way forward: reply here with how to settle it",
		knockOffPrefix, slug, stall.Key, what, int(now.Sub(stall.Since).Minutes()), stall.ChasedAt.UTC().Format(time.RFC3339))
}

// warnSlackReach posts the orch one warning per episode when what lym posts cannot reach the operator.
// It warns only while a run of autonomous, the slugs whose level is halts or full, exists.
// The operator is out of reach while the orch's slack button is off or the relay has no operator to mention.
// warned is the state record's memory of the episode.
// A reading that reaches the operator ends it, and so does no listed run being at halts or full:
// mayBeOn is true while one is, or a level did not read.
// The warning changes nothing.
func (d *daemon) warnSlackReach(ctx context.Context, autonomous []string, mayBeOn, warned bool) {
	if d.deps.KnockOff.Reach == nil || d.deps.Notice == nil {
		return
	}
	if len(autonomous) == 0 {
		if warned && !mayBeOn {
			d.saveSlackReachWarned(false)
		}
		return
	}
	reach, err := d.deps.KnockOff.Reach()
	if err != nil {
		d.knockOffFailures.Fail("|reach", "dobbyengine: the Slack reach is unreadable; no reach warning", "error", err)
		return
	}
	d.knockOffFailures.Recover("|reach", "dobbyengine: the Slack reach reads again")
	if reach.ButtonOn && reach.Operator {
		if warned {
			d.saveSlackReachWarned(false)
		}
		return
	}
	if warned {
		return
	}
	var causes, ways []string
	if !reach.ButtonOn {
		causes = append(causes, "the slack button of this worktree's orch is off")
		ways = append(ways, "press the slack button on the orch's status bar")
	}
	if !reach.Operator {
		causes = append(causes, "no operator is configured for the relay to mention")
		ways = append(ways, "run `lym slack setup --operator <user-id>` from the operator's terminal")
	}
	line := fmt.Sprintf("%s: lym chases the stalls of %s under %s and posts them to Slack, but %s, so the knock-offs lym posts reach no one on Slack; way forward: %s, then check with `lym slack status`",
		d.geom.WorktreeName, strings.Join(autonomous, ", "), keyName(AutonomyKey), strings.Join(causes, " and "), strings.Join(ways, " and "))
	if err := d.deps.Notice(ctx, line); err != nil {
		logger.Warn("dobbyengine: the Slack reach warning was not posted; the next probe tick tries again", "error", err)
		return
	}
	d.saveSlackReachWarned(true)
}

// saveKnockOffs writes memory into the run's entry of the state record.
// A write failure is a Warn: a lost memory costs at most one repeated post or chase.
func (d *daemon) saveKnockOffs(slug string, memory KnockOffState) {
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		if s.Runs == nil {
			s.Runs = map[string]RunState{}
		}
		run := s.Runs[slug]
		run.KnockOff = memory
		s.Runs[slug] = run
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the knock-off post memory could not be recorded", "slug", slug, "error", err)
	}
}

// saveSlackReachWarned records whether the Slack reach warning of the current episode went out.
// A write failure is a Warn: a lost record costs at most one repeated warning.
func (d *daemon) saveSlackReachWarned(warned bool) {
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		s.SlackReachWarned = warned
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the Slack reach warning could not be recorded", "error", err)
	}
}

// postedKey reports whether posts holds a post of key.
func postedKey(posts []KnockOffPost, key string) bool {
	return slices.ContainsFunc(posts, func(post KnockOffPost) bool { return post.Key == key })
}

// sameKnockOffs reports whether two memories hold the same posts, stalls, row sight and pause times.
func sameKnockOffs(a, b KnockOffState) bool {
	samePosts := slices.EqualFunc(a.Posts, b.Posts, func(x, y KnockOffPost) bool { return x.Key == y.Key && x.At.Equal(y.At) })
	samePause := a.HeldAt.Equal(b.HeldAt) && a.LiftedAt.Equal(b.LiftedAt)
	sameRow := a.Row.Row == b.Row.Row && a.Row.HistoryLen == b.Row.HistoryLen && a.Row.Since.Equal(b.Row.Since)
	return samePosts && samePause && sameRow && sameNudge(a.Nudge, b.Nudge) && slices.EqualFunc(a.Stalls, b.Stalls, sameStall)
}

// sameStall reports whether two stalls hold the same facts, comparing times as instants.
func sameStall(x, y StallState) bool {
	return x.Key == y.Key && x.Kind == y.Kind && x.Row == y.Row && x.Place == y.Place && x.QuestionID == y.QuestionID && x.Asker == y.Asker &&
		x.Since.Equal(y.Since) && x.StatusModified.Equal(y.StatusModified) && x.ChasedAt.Equal(y.ChasedAt) &&
		x.PostedAt.Equal(y.PostedAt) && x.OrchSentAt.Equal(y.OrchSentAt) && x.HeldAt.Equal(y.HeldAt) && x.LiftedAt.Equal(y.LiftedAt) &&
		x.CoveredAt.Equal(y.CoveredAt)
}
