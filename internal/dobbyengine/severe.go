// severe.go implements what reaches the operator of a run the dobby drives under autonomy.
// It posts each halt the settlement table makes severe to the hub's Slack program.
// It chases the orch about a stall it leaves unsettled past beam.halt_chase_min.
// It also chases an arbiter attempt left without a driver once the driver start grace has passed.
// Under full autonomy it also posts such a stall as severe.
// A batten run halted at one of its own rows gets its posts and chases as a running run's child does.
// It also warns the orch once per episode when autonomy is on and nothing lym posts can reach the operator on Slack.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// chasePrefix opens every chase line, so the orch can tell a chase from operator input.
const chasePrefix = "[dobby chase]"

// severeHaltPrefix opens every severe post; the Slack relay mentions the operator on a post that opens with it.
const severeHaltPrefix = "[operator] severe halt"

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

// SevereDeps holds the seams of the severe posts, the stall chase and the Slack reach warning, told by the hub wiring.
// The child and the pause they read come through the run notices' seams.
// A nil Level runs none of them.
type SevereDeps struct {
	// Level reads the beam.autonomy level of the run slug.
	// A failed read is an error, never a level.
	Level func(slug string) (AutonomyLevel, error)
	// Slack leaves one line for the hub's Slack program under the dobby's program name.
	Slack func(ctx context.Context, line string) error
	// Orch posts one line about the run slug to the dobby's orch.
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
}

// SevereState is the dobby's memory of what it posted and chased about one run, and of the pauses over it.
// It is kept in the run's entry of the state record.
// A restarted dobby reads it, so it sends no post and no chase twice.
type SevereState struct {
	// Posts are the severe posts whose end event has not come, which the wait reminders remind of.
	Posts []SeverePost `json:"posts,omitempty"`
	// Stalls are the stalls the run stands in: at most one of its own, and each open question.
	Stalls []StallState `json:"stalls,omitempty"`
	// HeldAt is when a pause first covered the run, zero while none is seen to cover it.
	HeldAt time.Time `json:"held_at,omitzero"`
	// LiftedAt is when the last pause over the run was lifted, zero before any was.
	// A stall first read after it and begun before it counts its chase interval from it.
	LiftedAt time.Time `json:"lifted_at,omitzero"`
}

// SeverePost is one severe post the dobby made.
type SeverePost struct {
	// Key is the key of the halt or stall the post named.
	Key string `json:"key"`
	// At is when the post was made.
	At time.Time `json:"at"`
}

// StallState is one stall of a run that nobody settles.
// It is a halt handed to the orch or a dead driver past its cap.
// It is an agent's open question or an arbiter attempt left without a driver.
// It is also a halt with no settle stamp that nothing works to settle.
type StallState struct {
	// Key names the stall.
	// A halt stall takes the halt's key.
	// A dead driver's is `driver-<row>-<unix seconds>` and a question's is `question-<id>`.
	// An arbiter stall's is `arbiter-<row>-<attempt number>`.
	// An unsettled halt's is `unsettled-<row>-<history length>-<repeats>`.
	Key string `json:"key"`
	// Kind is the stall's kind: a halt, a driver, a question, an arbiter or an unsettled halt.
	Kind string `json:"kind"`
	// Row is the row the stop stood at when the stall opened.
	Row string `json:"row"`
	// Since is when the stall began.
	// That is the halt's status write, the first reading of the driver dead past its cap or the question's send time.
	// An arbiter or unsettled-halt stall begins at its first reading with nothing at work to settle its stop.
	Since time.Time `json:"since"`
	// StatusModified is the child status's write time when a driver stall opened.
	// A later write means a revived driver wrote it.
	StatusModified time.Time `json:"status_modified,omitzero"`
	// QuestionID and Asker are the message id and the sending strand of a question stall.
	QuestionID int64  `json:"question_id,omitempty"`
	Asker      string `json:"asker,omitempty"`
	// ChasedAt is when the chase was sent, or, under full autonomy, found no orch strand to go to; zero before that.
	ChasedAt time.Time `json:"chased_at,omitzero"`
	// PostedAt is when the stall was posted as severe, zero before it was.
	PostedAt time.Time `json:"posted_at,omitzero"`
	// OrchSentAt is when the post's line reached the orch, or when a post made with the slack button on needed none.
	// It is zero while the line is still owed.
	OrchSentAt time.Time `json:"orch_sent_at,omitzero"`
	// HeldAt is when a pause first covered the stall.
	// A stall that holds it is neither chased nor posted.
	HeldAt time.Time `json:"held_at,omitzero"`
	// LiftedAt is when the pause over a stall not yet chased was lifted, from which its chase interval counts anew.
	LiftedAt time.Time `json:"lifted_at,omitzero"`
}

// severeHalts runs the severe posts and the stall chase of each listed run.
// It covers a run with no cancel under way that is running or halted at one of its own batten rows.
// The Slack reach warning runs after them.
// It runs on a probe tick only.
// Such a run whose level reads off keeps no memory, so nothing it did under autonomy is chased or reminded of.
// Any other listed run keeps its memory.
// A paused one has its stalls held and the pause recorded, whatever its level.
// A failure is logged once per episode and never fails the tick.
func (d *daemon) severeHalts(ctx context.Context, now time.Time) {
	seams := d.deps.Severe
	if seams.Level == nil || d.deps.RunNotices.ReadChild == nil || !d.probeDue {
		return
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		d.severeFailures.Fail("|state", "dobbyengine: the state record is unreadable; no severe post or chase this tick", "error", err)
		return
	}
	d.severeFailures.Recover("|state", "dobbyengine: the state record reads again for the severe posts")
	config, err := d.deps.LoadConfig()
	if err != nil {
		d.severeFailures.Fail("|config", "dobbyengine: the beam config does not load; no severe post or chase this tick", "error", err)
		return
	}
	d.severeFailures.Recover("|config", "dobbyengine: the beam config loads again for the severe posts")
	chaseAfter := time.Duration(config.HaltChaseMin) * time.Minute
	var autonomous []string
	// mayBeOn is true while any listed run, driven or not, has autonomy on or a level that does not read.
	mayBeOn := false
	for _, run := range d.runs {
		recorded := current.Runs[run.Slug].Severe
		next := recorded
		// A parked run has no driver at work by design, so its dead driver is no stall.
		driven := run.State == runStateRunning && !run.CancelMarker && !parked(run)
		// A batten run halted at one of its own rows stands at a stop its own driver handed back.
		battenHalted := haltedState(run.State) && !run.CancelMarker && seams.BattenHalt != nil
		level, err := seams.Level(run.Slug)
		if err != nil {
			d.severeFailures.Fail(run.Slug+"|level", "dobbyengine: the run's autonomy level is unreadable; no severe post or chase", "slug", run.Slug, "error", err)
		} else {
			d.severeFailures.Recover(run.Slug+"|level", "dobbyengine: the run's autonomy level reads again", "slug", run.Slug)
		}
		mayBeOn = mayBeOn || err != nil || level.On()
		switch {
		case run.State == runStatePaused:
			next = holdSevere(recorded, now)
		case (driven || battenHalted) && err == nil:
			next = SevereState{}
			if level.On() {
				autonomous = append(autonomous, run.Slug)
				next = d.severeRun(ctx, now, run, level, recorded, chaseAfter, current.Sleeps)
			}
		}
		if !sameSevere(recorded, next) {
			d.saveSevere(run.Slug, next)
		}
	}
	d.warnSlackReach(ctx, autonomous, mayBeOn, current.SlackReachWarned)
}

// severeRun returns the memory of run after this tick's severe post, chases and stall posts, given recorded.
// A halt whose verdict is operator is posted at once.
// A stall is chased once it has stood chaseAfter, an arbiter stall once it has stood driverStartGrace.
// Under full autonomy it is posted as severe once the chase has stood chaseAfter.
// An arbiter or unsettled-halt stall counts awake time, net of sleeps, the machine sleeps the state record holds.
// A post stays in the memory until its end event: the run leaving the halt, or the stall ending or being held.
// A stop, a pause record or a liveness that does not read keeps the recorded memory.
func (d *daemon) severeRun(ctx context.Context, now time.Time, run RunView, level AutonomyLevel, recorded SevereState, chaseAfter time.Duration, sleeps []pauserecord.Interval) SevereState {
	slug := run.Slug
	stop, ok := d.readSevereStop(slug, run)
	if !ok {
		return recorded
	}
	child := stop.reading
	pause, err := d.deps.RunNotices.Pause(slug)
	if err != nil {
		d.severeFailures.Fail(slug+"|pause", "dobbyengine: the pause record is unreadable; no severe post or chase", "slug", slug, "error", err)
		return recorded
	}
	d.severeFailures.Recover(slug+"|pause", "dobbyengine: the pause record reads again for the severe posts", "slug", slug)
	haltKey := ""
	if child.State != childStateRunning {
		haltKey = child.Halt.Key
	}

	var next SevereState
	// unasked is true while the open questions do not read, and no question is then chased.
	unasked := false
	if pause.Covered {
		next = holdSevere(recorded, now)
	} else {
		next.LiftedAt = recorded.LiftedAt
		if !recorded.HeldAt.IsZero() {
			next.LiftedAt = now
		}
		own, ok := d.readRunStall(ctx, now, slug, stop, haltKey, recorded.Stalls, next.LiftedAt)
		if !ok {
			return recorded
		}
		if own != nil {
			next.Stalls = append(next.Stalls, *own)
		}
		var questions []StallState
		questions, unasked = d.readQuestionStalls(ctx, now, slug, child, recorded.Stalls, next.LiftedAt)
		next.Stalls = append(next.Stalls, questions...)
	}

	next.Posts = openPosts(recorded.Posts, next.Stalls, haltKey)
	if haltKey != "" && child.Halt.Settle == string(stopclass.VerdictOperator) && !postedKey(next.Posts, haltKey) {
		if err := d.deps.Severe.Slack(ctx, severeHaltLine(slug, child)); err != nil {
			logger.Warn("dobbyengine: a severe halt was not posted to Slack; the next probe tick tries again", "slug", slug, "halt", haltKey, "error", err)
		} else {
			next.Posts = append(next.Posts, SeverePost{Key: haltKey, At: now})
		}
	}
	for i := range next.Stalls {
		if unasked && next.Stalls[i].Kind == stallKindQuestion {
			continue
		}
		d.chaseStall(ctx, now, slug, level, child, &next.Stalls[i], &next.Posts, chaseAfter, sleeps)
	}
	return next
}

// holdSevere returns memory with the run and every stall held since now, unless held already.
// The held stalls' posts are left out, so their reminders stop.
func holdSevere(memory SevereState, now time.Time) SevereState {
	held := SevereState{HeldAt: memory.HeldAt, LiftedAt: memory.LiftedAt}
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
// One already chased stays held, so a stall gets one chase and at most one severe post.
func liftStall(stall StallState, now time.Time) StallState {
	if !stall.HeldAt.IsZero() && stall.ChasedAt.IsZero() {
		stall.HeldAt, stall.LiftedAt = time.Time{}, now
	}
	return stall
}

// openPosts returns the recorded posts whose end event has not come.
// A stall's post stands while the stall is not held.
// Any other post is of a halt, and stands while the child is at the halt of haltKey.
func openPosts(recorded []SeverePost, stalls []StallState, haltKey string) []SeverePost {
	var open []SeverePost
	for _, post := range recorded {
		i := slices.IndexFunc(stalls, func(stall StallState) bool { return stall.Key == post.Key })
		if (i >= 0 && stalls[i].HeldAt.IsZero()) || (i < 0 && post.Key == haltKey) {
			open = append(open, post)
		}
	}
	return open
}

// readRunStall returns the stall of its own the stop of slug stands in, nil for none.
// It carries over the recorded one when it is the same stall.
// A stall with no record that began before lifted, when the last pause over the run lifted, counts from lifted.
// haltKey is the key of the halt the stop stands at, empty for none.
// At a halted stop the stalls come in this order: an arbiter stall, a halt stall, an unsettled-halt stall.
// A halt stall is a halt whose verdict is orch.
// A driver stall is a running child whose driver is dead past its respawn cap.
// ok is false when a liveness, lock or arbiter read the stall needs failed.
// A halt stamped with who settles it goes on without a stop stall instead, unless recorded holds one,
// so its own chase and severe post survive the failed read and a recorded stop stall keeps its memory.
func (d *daemon) readRunStall(ctx context.Context, now time.Time, slug string, stop severeStop, haltKey string, recorded []StallState, lifted time.Time) (*StallState, bool) {
	child := stop.reading
	var stall StallState
	same := func(held StallState) bool { return held.Kind == stall.Kind && held.Key == stall.Key }
	var stopStall *StallState
	if haltedState(child.State) {
		var ok bool
		if stopStall, ok = d.readStopStall(ctx, now, slug, stop); !ok && (child.Halt.Settle == "" || holdsStopStall(recorded)) {
			return nil, false
		}
	}
	switch {
	case stopStall != nil && stopStall.Kind == stallKindArbiter:
		stall = *stopStall
	case haltKey != "" && child.Halt.Settle == string(stopclass.VerdictOrch):
		since := child.Modified
		if since.IsZero() {
			since = now
		}
		stall = StallState{Key: haltKey, Kind: stallKindHalt, Row: child.CurrentProducer, Since: since}
	case stopStall != nil:
		stall = *stopStall
	case child.State == childStateRunning && child.RespawnCap > 0:
		alive, err := d.deps.RunNotices.DriverAlive(ctx, slug)
		if err != nil {
			d.severeFailures.Fail(slug+"|driver", "dobbyengine: the child's driver liveness is unreadable; no driver chase", "slug", slug, "error", err)
			return nil, false
		}
		d.severeFailures.Recover(slug+"|driver", "dobbyengine: the child's driver liveness reads again for the driver chase", "slug", slug)
		if alive {
			return nil, true
		}
		stall = StallState{
			Key:  fmt.Sprintf("driver-%s-%d", child.CurrentProducer, now.Unix()),
			Kind: stallKindDriver, Row: child.CurrentProducer, Since: now, StatusModified: child.Modified,
		}
		same = func(held StallState) bool {
			return held.Kind == stallKindDriver && held.Row == child.CurrentProducer && held.StatusModified.Equal(child.Modified)
		}
	default:
		return nil, true
	}
	if i := slices.IndexFunc(recorded, same); i >= 0 {
		stall = liftStall(recorded[i], now)
	} else if lifted.After(stall.Since) {
		stall.LiftedAt = lifted
	}
	return &stall, true
}

// holdsStopStall reports whether recorded holds an arbiter or unsettled-halt stall.
func holdsStopStall(recorded []StallState) bool {
	return slices.ContainsFunc(recorded, func(stall StallState) bool {
		return stall.Kind == stallKindArbiter || stall.Kind == stallKindUnsettled
	})
}

// readQuestionStalls returns one stall for each open question of the agents of slug.
// It carries over the recorded one of the same question.
// A question with no record that was asked before lifted, when the last pause over the run lifted, counts from lifted.
// unread is true when the questions do not read; the recorded question stalls are then returned as they go on.
func (d *daemon) readQuestionStalls(ctx context.Context, now time.Time, slug string, child ChildReading, recorded []StallState, lifted time.Time) (stalls []StallState, unread bool) {
	if d.deps.Severe.Questions == nil {
		return nil, false
	}
	questions, err := d.deps.Severe.Questions(ctx, slug)
	if err != nil {
		d.severeFailures.Fail(slug+"|questions", "dobbyengine: the agents' open questions are unreadable; no question chase", "slug", slug, "error", err)
		for _, stall := range recorded {
			if stall.Kind == stallKindQuestion {
				stalls = append(stalls, liftStall(stall, now))
			}
		}
		return stalls, true
	}
	d.severeFailures.Recover(slug+"|questions", "dobbyengine: the agents' open questions read again", "slug", slug)
	for _, question := range questions {
		stall := StallState{
			Key: fmt.Sprintf("question-%d", question.ID), Kind: stallKindQuestion, Row: child.CurrentProducer,
			Since: question.Asked, QuestionID: question.ID, Asker: question.From,
		}
		if i := slices.IndexFunc(recorded, func(held StallState) bool { return held.Key == stall.Key }); i >= 0 {
			stall = liftStall(recorded[i], now)
		} else if lifted.After(stall.Since) {
			stall.LiftedAt = lifted
		}
		stalls = append(stalls, stall)
	}
	return stalls, false
}

// chaseStall sends stall its chase line once it has stood chaseAfter.
// An arbiter stall is chased once it has stood driverStartGrace.
// Under full autonomy a chase that finds no orch strand counts as sent, so the post still follows.
// Under full autonomy it posts the stall as severe once the chase has stood chaseAfter more.
// An arbiter or unsettled-halt stall counts awake time net of sleeps, and any other wall time.
// It appends that post to posts.
// The line of a post made while the orch's slack button is off or unreadable goes to the orch too.
// The relay drops the post while the button is off.
// A send that fails is tried again on the next probe tick.
// A held stall is left alone.
func (d *daemon) chaseStall(ctx context.Context, now time.Time, slug string, level AutonomyLevel, child ChildReading, stall *StallState, posts *[]SeverePost, chaseAfter time.Duration, sleeps []pauserecord.Interval) {
	seams := d.deps.Severe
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
		err := d.sendOrch(ctx, slug, d.chaseLine(now, slug, child, *stall))
		if err == nil || (level == AutonomyFull && errors.Is(err, ErrNoOrchStrand)) {
			stall.ChasedAt = now
		}
		return
	}
	if stall.PostedAt.IsZero() {
		if level != AutonomyFull || stood(stall.ChasedAt) < chaseAfter {
			return
		}
		if err := seams.Slack(ctx, stallPostLine(now, slug, child, *stall)); err != nil {
			logger.Warn("dobbyengine: a severe stall was not posted to Slack; the next probe tick tries again", "slug", slug, "stall", stall.Key, "error", err)
			return
		}
		stall.PostedAt = now
		*posts = append(*posts, SeverePost{Key: stall.Key, At: now})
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
	err := d.deps.Severe.Orch(ctx, slug, line)
	if err != nil {
		d.severeFailures.Fail(slug+"|orch", "dobbyengine: a line about a stall did not reach the orch", "slug", slug, "error", err)
		return err
	}
	d.severeFailures.Recover(slug+"|orch", "dobbyengine: a line reaches the orch again", "slug", slug)
	return nil
}

// chaseLine renders the chase line of stall: what stands unsettled, for how long, and the way forward.
// A halt or unsettled-halt stall whose run's decision record took a parent decision after the halt says so.
// It then names `lym loom resume`.
func (d *daemon) chaseLine(now time.Time, slug string, child ChildReading, stall StallState) string {
	minutes := int(now.Sub(stall.Since).Minutes())
	var line string
	switch stall.Kind {
	case stallKindDriver:
		return fmt.Sprintf("%s %s %s: the driver at %s is dead past its respawn cap for %d minutes; way forward: %s",
			chasePrefix, slug, stall.Key, stall.Row, minutes, loomStartRemedy)
	case stallKindQuestion:
		return fmt.Sprintf("%s %s %s: the question #%d from %s is unanswered for %d minutes; way forward: answer it with `lym creel post --reply %d \"<text>\"` when you hold it, else read it with `lym creel log --id %d`",
			chasePrefix, slug, stall.Key, stall.QuestionID, stall.Asker, minutes, stall.QuestionID, stall.QuestionID)
	case stallKindArbiter:
		return fmt.Sprintf("%s %s %s: %s at %s with its arbiter missing for %d minutes, no driver holding the run and no arbiter strand live; way forward: settle the stop yourself as a hand-back of the arbiter",
			chasePrefix, slug, stall.Key, child.State, stall.Row, minutes)
	case stallKindUnsettled:
		line = fmt.Sprintf("%s %s %s: %s at %s for %d minutes with no settle stamp, no driver holding the run and no arbiter strand live; way forward: settle the halt",
			chasePrefix, slug, stall.Key, child.State, stall.Row, minutes)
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
	if d.deps.Severe.DecisionAfter == nil {
		return false
	}
	after, err := d.deps.Severe.DecisionAfter(slug, since)
	if err != nil {
		d.severeFailures.Fail(slug+"|decision", "dobbyengine: the run's decision record is unreadable; the chase names no decision", "slug", slug, "error", err)
		return false
	}
	d.severeFailures.Recover(slug+"|decision", "dobbyengine: the run's decision record reads again", "slug", slug)
	return after
}

// severeHaltLine renders the severe post of a halt whose verdict is operator:
// the halt, what lym tried and the one action it asks for.
func severeHaltLine(slug string, child ChildReading) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s %s: %s at %s, class %s, halt %d at this row; lym settled what its bounds allow and handed the halt back",
		severeHaltPrefix, slug, child.Halt.Key, child.State, child.CurrentProducer, child.Halt.Class, child.Halt.HaltsAtRow)
	if child.Error != "" {
		fmt.Fprintf(&b, "; waiting: %s", oneLineCut(pairRelative(child.Error, child.PairDir), runNoticeErrorMax))
	}
	b.WriteString("; way forward: reply here with how to settle it")
	return b.String()
}

// stallPostLine renders the severe post, made at now, of a stall left unsettled after its chase.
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
	}
	return fmt.Sprintf("%s %s %s: %s for %d minutes; nothing settled it since its chase fell due at %s; way forward: reply here with how to settle it",
		severeHaltPrefix, slug, stall.Key, what, int(now.Sub(stall.Since).Minutes()), stall.ChasedAt.UTC().Format(time.RFC3339))
}

// warnSlackReach posts the orch one warning per episode when what lym posts cannot reach the operator.
// It warns only while a run of autonomous, the slugs whose level is on, exists.
// The operator is out of reach while the orch's slack button is off or the relay has no operator to mention.
// warned is the state record's memory of the episode.
// A reading that reaches the operator ends it, and so does no listed run having autonomy on:
// mayBeOn is true while one has it on, or a level did not read.
// The warning changes nothing.
func (d *daemon) warnSlackReach(ctx context.Context, autonomous []string, mayBeOn, warned bool) {
	if d.deps.Severe.Reach == nil || d.deps.Notice == nil {
		return
	}
	if len(autonomous) == 0 {
		if warned && !mayBeOn {
			d.saveSlackReachWarned(false)
		}
		return
	}
	reach, err := d.deps.Severe.Reach()
	if err != nil {
		d.severeFailures.Fail("|reach", "dobbyengine: the Slack reach is unreadable; no reach warning", "error", err)
		return
	}
	d.severeFailures.Recover("|reach", "dobbyengine: the Slack reach reads again")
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
	line := fmt.Sprintf("%s: %s is on for %s, but %s, so the severe halts and stalls lym posts reach no one on Slack; way forward: %s, then check with `lym slack status`",
		d.geom.WorktreeName, keyName(AutonomyKey), strings.Join(autonomous, ", "), strings.Join(causes, " and "), strings.Join(ways, " and "))
	if err := d.deps.Notice(ctx, line); err != nil {
		logger.Warn("dobbyengine: the Slack reach warning was not posted; the next probe tick tries again", "error", err)
		return
	}
	d.saveSlackReachWarned(true)
}

// saveSevere writes memory into the run's entry of the state record.
// A write failure is a Warn: a lost memory costs at most one repeated post or chase.
func (d *daemon) saveSevere(slug string, memory SevereState) {
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		if s.Runs == nil {
			s.Runs = map[string]RunState{}
		}
		run := s.Runs[slug]
		run.Severe = memory
		s.Runs[slug] = run
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the severe post memory could not be recorded", "slug", slug, "error", err)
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
func postedKey(posts []SeverePost, key string) bool {
	return slices.ContainsFunc(posts, func(post SeverePost) bool { return post.Key == key })
}

// sameSevere reports whether two memories hold the same posts, stalls and pause times.
func sameSevere(a, b SevereState) bool {
	samePosts := slices.EqualFunc(a.Posts, b.Posts, func(x, y SeverePost) bool { return x.Key == y.Key && x.At.Equal(y.At) })
	samePause := a.HeldAt.Equal(b.HeldAt) && a.LiftedAt.Equal(b.LiftedAt)
	return samePosts && samePause && slices.EqualFunc(a.Stalls, b.Stalls, sameStall)
}

// sameStall reports whether two stalls hold the same facts, comparing times as instants.
func sameStall(x, y StallState) bool {
	return x.Key == y.Key && x.Kind == y.Kind && x.Row == y.Row && x.QuestionID == y.QuestionID && x.Asker == y.Asker &&
		x.Since.Equal(y.Since) && x.StatusModified.Equal(y.StatusModified) && x.ChasedAt.Equal(y.ChasedAt) &&
		x.PostedAt.Equal(y.PostedAt) && x.OrchSentAt.Equal(y.OrchSentAt) && x.HeldAt.Equal(y.HeldAt) && x.LiftedAt.Equal(y.LiftedAt)
}
