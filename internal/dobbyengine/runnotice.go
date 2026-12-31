// runnotice.go implements the run notices dobby sends for the running child of each run it drives:
// a dead driver, a usage limit, an API-error stall and a quiet child.

package dobbyengine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// runNoticePrefix is the literal every run notice begins with, so the orch can tell a notice from operator input.
const runNoticePrefix = "[dobby notice]"

// runNoticeErrorMax is the longest error text, in characters, a run notice carries.
const runNoticeErrorMax = 200

// runNoticeMaxAttempts is how many probe ticks try a run notice that was not posted before it is dropped.
const runNoticeMaxAttempts = 3

// apiErrorIdle is how long an agent run whose newest turn end is an API error must stay inactive.
// It counts awake time, and the api-error notice goes only once that much has passed.
const apiErrorIdle = 2 * time.Minute

// apiErrorReviveStreak is how many api-error episodes in a row make the orch noticed at the last of them.
// Each episode of the streak is revived with no write of the child's status file between them.
const apiErrorReviveStreak = 3

// childStateRunning is the child's state while its run has not halted, paused, failed or finished.
const childStateRunning = "running"

// childStateDone is the child's state once its run finished and the task moves on to land.
const childStateDone = "done"

// driverStartGrace is how long a running child may read with no live driver before the driver-dead notice goes.
// It counts awake time from the later of two times:
// the first dead reading of the driver's death and the since of the running episode.
// A child can read as running before its driver reads as live, and a dead driver may be respawned at once,
// so a dead reading inside this grace is a driver still starting.
const driverStartGrace = time.Minute

// loomStartRemedy is the step the operator takes to bring a child's driver back.
const loomStartRemedy = `run "lym loom start" in the task worktree to bring a driver back`

// The conditions a run notice reports.
const (
	// conditionDriverDead is the running child's driver found dead.
	conditionDriverDead = "driver-dead"
	// conditionQuiet is every agent of the running child idle for the quiet window, with its driver alive and no wait live.
	// It is informational: an agent that keeps writing, or a verify or shuttle wait that hangs live, is never quiet.
	conditionQuiet = "quiet"
	// conditionAPIError is a live agent run whose newest turn end is an API error, idle for apiErrorIdle awake time.
	// It takes precedence over conditionQuiet.
	conditionAPIError = "api-error"
	// conditionUsageLimit is a live agent run whose newest turn end is the usage limit, idle for apiErrorIdle awake time.
	// It outranks conditionAPIError and conditionQuiet, sends no revive, and keeps its key while any run is usage-limited.
	conditionUsageLimit = "usage-limit"
)

// ChildReading is what the run notices read of a run's child, the shed run in its task worktree.
type ChildReading struct {
	// State, CurrentProducer and Error are the child status's state, producer and reason.
	State           string
	CurrentProducer string
	Error           string
	// Pause is who asked for the pause the child stands at.
	Pause PauseOrigin
	// HistoryLen is the child's history length; NewestHistory is its newest entry's time, zero when unparsable or absent.
	// LastRepeats is the folded repeats of its newest entry, zero for an empty history.
	HistoryLen    int
	NewestHistory time.Time
	LastRepeats   int
	// Modified is the modification time of the child's status file.
	Modified time.Time
	// Recipe is the recipe the child's run was seeded with, empty when its record does not read.
	Recipe string
	// PairDir is the task worktree's directory, which every path in a notice is rendered relative to.
	PairDir string
	// RespawnCap is the respawn count at which respawning stopped, zero while the child is not capped.
	// No status or progress-record write came between those respawns.
	RespawnCap int
	// Halt is what the hand-back of the child's current halt recorded, zero while it stands at none.
	Halt HaltReading
	// HaltUnread is true when the record of the child's current stop does not read,
	// so a zero Halt then says nothing about the halt.
	HaltUnread bool
}

// AgentRun is one agent run of a child, as the run notices read it.
type AgentRun struct {
	// Producer labels the run, the strand name its agent works under.
	Producer string
	// LastActivity is when the run last wrote anything.
	LastActivity time.Time
	// APIError is true when the run's newest turn end is an API error, and APIErrorText is the error's text.
	APIError     bool
	APIErrorText string
	// UsageLimited is true when the API error is the usage limit; UsageLimitResetsAt is its reset time, zero if unknown.
	UsageLimited       bool
	UsageLimitResetsAt time.Time
	// SessionState, SessionCause and SessionSince are the run's state, cause and RFC 3339 start, empty when unread.
	// A busy state on a running turn counts as work under way; no notice depends on them.
	SessionState string
	SessionCause string
	SessionSince string
}

// RunNoticeDeps is every seam the run notices read.
// A nil ReadChild sends no run notice.
type RunNoticeDeps struct {
	// ReadChild reads the child of the run slug; found is false while the child has no status file.
	// The reading then holds PairDir alone, which is empty while the task worktree is absent.
	ReadChild func(slug string) (child ChildReading, found bool, err error)
	// DriverAlive reports whether the child has a live driver: a held driver, run or bootstrap lock.
	DriverAlive func(ctx context.Context, slug string) (bool, error)
	// Agents reads the child's agent runs, and whether a Go-side wait, such as a verify, is live.
	// workLive is true when that wait is work of the run itself: a verify no pause holds or a live gate process.
	Agents func(ctx context.Context, slug string) (runs []AgentRun, waitLive, workLive bool, err error)
	// NewestAgentEnd reads when the child's newest ended agent run ended, zero when none has.
	// It is read only when Agents reads no run; a nil NewestAgentEnd reads none.
	NewestAgentEnd func(ctx context.Context, slug string) (time.Time, error)
	// Pause reads the pause record's coverage of the slug, with its paused intervals.
	Pause func(slug string) (pauserecord.Coverage, error)
	// ReviveAPIError sends the revive line to the child's sessions stalled on an API error.
	// A nil ReviveAPIError revives nothing, and an api-error notice then goes at its first sight.
	// The revive may itself tell the orch of a session it leaves stopped.
	ReviveAPIError func(ctx context.Context, slug string) error
	// MarkerPath returns the path of the marker holding the episode keys of the notices sent for slug, one per line.
	MarkerPath func(slug string) string
	// Post carries one run notice about the run slug for the nearest live orch.
	// A newer run notice of the run replaces one the orch has not read,
	// and the run's teardown drops one still unread.
	// A nil Post sends no run notice.
	Post func(ctx context.Context, slug, line string) error
	// Quiet is how long every agent of a running child may stay idle before the quiet notice; zero sends none.
	Quiet time.Duration
}

// RunNoticeState is dobby's memory of one run's child for the run notices.
// It is kept in the run's entry of the state record, so a re-exec keeps it.
type RunNoticeState struct {
	// ChildState is the child's state at the last sight; Since is the modification time at its first sight in that state.
	ChildState string    `json:"child_state,omitempty"`
	Since      time.Time `json:"since,omitzero"`
	// DriverDeadSince is the first dead reading of the driver's current death.
	// It is zero while the driver reads alive and until one is read in this state.
	DriverDeadSince time.Time `json:"driver_dead_since,omitzero"`
	// APIReviveKey is the episode last revived; APIRevives counts the streak; APIReviveStatusTime is the status time then.
	APIReviveKey        string    `json:"api_revive_key,omitempty"`
	APIRevives          int       `json:"api_revives,omitempty"`
	APIReviveStatusTime time.Time `json:"api_revive_status_time,omitzero"`
	// NudgeHeldKey is the quiet episode last held back for a nudge, so each is logged once.
	NudgeHeldKey string `json:"nudge_held_key,omitempty"`
}

// noticeDelivery is the record of the attempts to post one run notice.
type noticeDelivery struct {
	attempts int
	dropped  bool
}

// noticeFinding is the condition the child is in.
// It carries the stamp of the episode key and the words that follow the child's state in the notice.
// A zero condition means the child is in none.
type noticeFinding struct {
	condition string
	stamp     int64
	text      string
}

// activityStamp is the newest agent activity as an episode stamp, known only when the agents were read.
// usageLimited is true when any run read stands on the provider's usage limit.
// atWork is true when a verify or gate process of the run is live, or an agent read is mid-turn.
// agent is the strand of the run read with the newest activity, the one holding the row; empty when no run was read.
type activityStamp struct {
	nanos        int64
	known        bool
	usageLimited bool
	atWork       bool
	agent        string
}

// runNotices runs the run notices of every listed run with no cancel under way that is not parked.
// The run's batten state is running, paused, or a halt at one of its own rows.
// Each of those can leave the run's child running on.
// A cancel under way is an unfinished cancel intent, or a cancel lock another process holds.
// A parked run has no driver at work by design, so it is never noticed as a dead driver here.
// It runs on a probe tick only, and keeps for the same tick each run found quiet or at work,
// and each whose quiet finding or work it could not judge.
// It keeps each run that waits for a usage limit until the next probe tick.
// A failure is logged once per episode and never fails the tick.
func (d *daemon) runNotices(ctx context.Context, now time.Time) {
	if d.deps.RunNotices.ReadChild == nil || !d.probeDue {
		return
	}
	d.quietRuns = map[string]time.Time{}
	d.atWorkRuns = map[string]bool{}
	d.unjudgedWork = map[string]bool{}
	d.unreadQuiet = map[string]bool{}
	d.rowAgents = map[string]string{}
	d.limitedRuns = map[string]bool{}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		d.noticeFailures.Fail("state", "dobbyengine: the state record is unreadable; no run notice this tick", "error", err)
		return
	}
	d.noticeFailures.Recover("state", "dobbyengine: the state record reads again for the run notices")
	listed := map[string]bool{}
	for _, run := range d.runs {
		if (run.State != runStateRunning && run.State != runStatePaused && !haltedState(run.State)) || run.CancelMarker || parked(run) {
			continue
		}
		listed[run.Slug] = true
		d.runNotice(ctx, now, run, current.Runs[run.Slug].Notice, current.Sleeps)
	}
	for key := range d.deliveries {
		if slug, _, _ := strings.Cut(key, "|"); !listed[slug] {
			delete(d.deliveries, key)
		}
	}
}

// runNotice sends the notice the child of run calls for, once per episode.
// It records the episode keys and the memory.
// A child that is not running is in no condition, and its keys are dropped.
// A quiet notice is held back, with no key recorded, while the dobby's nudge takes its idle stall.
func (d *daemon) runNotice(ctx context.Context, now time.Time, run RunView, memory RunNoticeState, sleeps []pauserecord.Interval) {
	slug := run.Slug
	seams := d.deps.RunNotices
	child, found, err := seams.ReadChild(slug)
	if err != nil {
		d.noticeFailures.Fail(slug+"|child", "dobbyengine: the child is unreadable; no run notice", "slug", slug, "error", err)
		d.unreadQuiet[slug] = true
		return
	}
	d.noticeFailures.Recover(slug+"|child", "dobbyengine: the child reads again for the run notices", "slug", slug)
	if !found {
		return
	}
	// A batten run halted at its own row notes its own halt, which the stall chase reads as its stop.
	if run.State == runStateRunning {
		d.noteHalt(slug, child)
	}
	recorded := memory
	if memory.ChildState != child.State || memory.Since.IsZero() {
		since := child.Modified
		if since.IsZero() {
			since = now
		}
		memory.ChildState, memory.Since, memory.DriverDeadSince = child.State, since, time.Time{}
	}

	markerPath := seams.MarkerPath(slug)
	old := readNoticeKeys(markerPath)
	finding, activity := d.noticeCondition(ctx, now, slug, child, &memory, sleeps)
	if finding.condition == conditionQuiet {
		d.quietRuns[slug] = time.Unix(0, finding.stamp)
	}
	if activity.atWork {
		d.atWorkRuns[slug] = true
	}
	if activity.usageLimited && !activity.atWork {
		d.limitedRuns[slug] = true
	}
	if activity.agent != "" {
		d.rowAgents[slug] = activity.agent
	}
	kept := keepEpisode(old, child.State, memory.DriverDeadSince, activity)
	defer func() {
		saveNoticeKeys(markerPath, slug, kept, old)
		d.saveNoticeMemory(slug, memory, recorded)
	}()
	if finding.condition == "" {
		return
	}
	key := noticeKey(finding.condition, child.State, finding.stamp)
	for _, k := range kept {
		if k == key {
			return
		}
	}
	if finding.condition == conditionAPIError && seams.ReviveAPIError != nil && !d.apiErrorNoticeDue(ctx, slug, key, child.Modified, &memory) {
		return
	}
	if finding.condition == conditionQuiet {
		takes, read := d.nudgeTakesIdle(run, child, activity.agent)
		// One failed read must not release a notice already held back.
		if takes || (!read && memory.NudgeHeldKey == key) {
			if memory.NudgeHeldKey != key {
				d.logLine(now, fmt.Sprintf("held the quiet notice %s of %s back for the nudge of its idle stall", key, slug))
				memory.NudgeHeldKey = key
			}
			return
		}
	}
	line := renderRunNotice(slug, conditionText(finding, child), child, memory.Since)
	piecer := piecerStop{slug: slug, key: key, class: hubevents.ClassRunNotice, line: line, child: child}
	if d.offerPiecer(ctx, now, piecer) || d.batchEvent(hubevents.KindRunNotice, slug, eventText(line), hubevents.ClassRunNotice) ||
		d.deliverRunNotice(ctx, slug, key, finding.condition, line) {
		kept = append(kept, key)
	}
}

// noticeCondition returns the condition the child is in and the newest agent activity it could read.
// The finding carries the stamp of its episode key.
// Only a running child that no pause covers is in a condition.
// An agent-based condition needs a live driver.
// A dead driver is a condition only once its death has stood the driver start grace of awake time.
// A dead driver names `lym loom start`, and the respawn count when it has respawned without progress.
// It records in memory when the driver's current death was first read, and clears that once the driver reads alive.
func (d *daemon) noticeCondition(ctx context.Context, now time.Time, slug string, child ChildReading, memory *RunNoticeState, sleeps []pauserecord.Interval) (noticeFinding, activityStamp) {
	if child.State != childStateRunning {
		return noticeFinding{}, activityStamp{}
	}
	seams := d.deps.RunNotices
	pause, err := seams.Pause(slug)
	if err != nil {
		d.noticeFailures.Fail(slug+"|pause", "dobbyengine: the pause record is unreadable; no run notice", "slug", slug, "error", err)
		d.unreadQuiet[slug] = true
		return noticeFinding{}, activityStamp{}
	}
	d.noticeFailures.Recover(slug+"|pause", "dobbyengine: the pause record reads again for the run notices", "slug", slug)
	// A running child under a pause has no agents at work and no driver to wait for, so no condition applies to it.
	if pause.Covered {
		return noticeFinding{}, activityStamp{}
	}
	alive, err := seams.DriverAlive(ctx, slug)
	if err != nil {
		d.noticeFailures.Fail(slug+"|driver", "dobbyengine: the child's driver liveness is unreadable; no run notice", "slug", slug, "error", err)
		d.unreadQuiet[slug] = true
		return noticeFinding{}, activityStamp{}
	}
	d.noticeFailures.Recover(slug+"|driver", "dobbyengine: the child's driver liveness reads again", "slug", slug)
	if !alive {
		d.unjudgedWork[slug] = true
		if memory.DriverDeadSince.IsZero() {
			memory.DriverDeadSince = now
		}
		from := memory.Since
		if memory.DriverDeadSince.After(from) {
			from = memory.DriverDeadSince
		}
		if pauserecord.AwakeSince(from, now, sleeps, pause.Intervals) < driverStartGrace {
			return noticeFinding{}, activityStamp{}
		}
		text := "driver is dead; "
		if child.RespawnCap > 0 {
			text += fmt.Sprintf("respawned %d times without progress; ", child.RespawnCap)
		}
		return noticeFinding{condition: conditionDriverDead, stamp: memory.DriverDeadSince.UnixNano(), text: text + loomStartRemedy}, activityStamp{}
	}
	memory.DriverDeadSince = time.Time{}
	runs, waitLive, workLive, err := seams.Agents(ctx, slug)
	if err != nil {
		d.noticeFailures.Fail(slug+"|agents", "dobbyengine: the child's agent activity is unreadable; no activity notice", "slug", slug, "error", err)
		d.unreadQuiet[slug] = true
		return noticeFinding{}, activityStamp{}
	}
	d.noticeFailures.Recover(slug+"|agents", "dobbyengine: the child's agent activity reads again", "slug", slug)
	var newestEnd time.Time
	if len(runs) == 0 && seams.NewestAgentEnd != nil {
		newestEnd, err = seams.NewestAgentEnd(ctx, slug)
		if err != nil {
			d.noticeFailures.Fail(slug+"|agent-end", "dobbyengine: the child's ended agent runs are unreadable; no activity notice", "slug", slug, "error", err)
			d.unreadQuiet[slug] = true
			return noticeFinding{}, activityStamp{}
		}
		d.noticeFailures.Recover(slug+"|agent-end", "dobbyengine: the child's ended agent runs read again", "slug", slug)
	}
	return judgeAgents(now, slug, child, memory.Since, runs, newestEnd, waitLive, workLive, seams.Quiet, sleeps, pause.Intervals)
}

// judgeAgents returns the usage-limit, api-error or quiet finding of a running child with a live driver.
// It also returns the newest agent activity, at work while workLive holds or any run's session is mid-turn.
// With several runs read, usage-limit and api-error need any one and quiet needs every run idle.
// With no run read, quiet measures from the latest of three times:
// the state episode's since, the child's newest history entry, and newestEnd, the end of its newest ended agent run.
// So a session that has ended before its row writes the history entry is not read as idle since the row began.
// Both idle clocks measure awake unpaused time, as the recorded sleeps and paused intervals tell it,
// so a sleep or a pause can delay a notice and never raise one earlier.
func judgeAgents(now time.Time, slug string, child ChildReading, since time.Time, runs []AgentRun, newestEnd time.Time, waitLive, workLive bool, quiet time.Duration, sleeps, paused []pauserecord.Interval) (noticeFinding, activityStamp) {
	awakeSince := func(at time.Time) time.Duration {
		return pauserecord.AwakeSince(at, now, sleeps, paused)
	}

	if len(runs) == 0 {
		newest := since
		for _, at := range []time.Time{child.NewestHistory, newestEnd} {
			if at.After(newest) {
				newest = at
			}
		}
		stamp := activityStamp{nanos: newest.UnixNano(), known: true, atWork: workLive}
		if idle := awakeSince(newest); quiet > 0 && !waitLive && idle >= quiet {
			text := fmt.Sprintf("no agent activity readable for %s", idle.Round(time.Second))
			return noticeFinding{condition: conditionQuiet, stamp: stamp.nanos, text: text}, stamp
		}
		return noticeFinding{}, stamp
	}

	newest, agent := runs[0].LastActivity, runs[0].Producer
	for _, run := range runs[1:] {
		if run.LastActivity.After(newest) {
			newest, agent = run.LastActivity, run.Producer
		}
	}
	stamp := activityStamp{nanos: newest.UnixNano(), known: true, atWork: workLive, agent: agent}
	for _, run := range runs {
		stamp.usageLimited = stamp.usageLimited || run.UsageLimited
		session := shuttleengine.SessionState{Name: shuttleengine.SessionStateName(run.SessionState), Cause: run.SessionCause}
		stamp.atWork = stamp.atWork || session.RunningTurn()
	}
	for _, run := range runs {
		if run.UsageLimited && awakeSince(run.LastActivity) >= apiErrorIdle {
			text := fmt.Sprintf("agent %s hit a usage limit, %s: %s", run.Producer, resetText(run.UsageLimitResetsAt), oneLineCut(run.APIErrorText, runNoticeErrorMax))
			logSessionStatesAtNotice(slug, runs, conditionUsageLimit)
			return noticeFinding{condition: conditionUsageLimit, stamp: resetStamp(run.UsageLimitResetsAt), text: text}, stamp
		}
	}
	for _, run := range runs {
		if run.APIError && awakeSince(run.LastActivity) >= apiErrorIdle {
			text := fmt.Sprintf("agent %s hit an API error: %s", run.Producer, oneLineCut(run.APIErrorText, runNoticeErrorMax))
			logSessionStatesAtNotice(slug, runs, conditionAPIError)
			return noticeFinding{condition: conditionAPIError, stamp: stamp.nanos, text: text}, stamp
		}
	}
	if idle := awakeSince(newest); quiet > 0 && !waitLive && idle >= quiet {
		text := fmt.Sprintf("agents idle for %s", idle.Round(time.Second))
		logSessionStatesAtNotice(slug, runs, conditionQuiet)
		return noticeFinding{condition: conditionQuiet, stamp: stamp.nanos, text: text}, stamp
	}
	return noticeFinding{}, stamp
}

// logSessionStatesAtNotice logs at Debug the session state of each run beside the condition.
// The logs let each notice be checked against the session state it was raised with.
// It is shadow logging: no notice depends on the state fields.
func logSessionStatesAtNotice(slug string, runs []AgentRun, condition string) {
	for _, run := range runs {
		logger.Debug("dobbyengine: session state at notice", "producer", run.Producer, "slug", slug, "condition", condition, "state", run.SessionState, "cause", run.SessionCause, "since", run.SessionSince)
	}
}

// apiErrorNoticeDue revives the stalled sessions of slug when the api-error episode key has not been revived yet.
// It reports whether the orch is noticed now.
// The first sight of an episode revives and sends no run notice of the dobby's own;
// the same episode standing at a later probe tick after its revive is noticed.
// From the revive in a row that reaches the api-error revive streak on, the episode is noticed too,
// and that revive is sent as well.
// statusTime is the child status's modification time;
// a write of the child's status file since the last revive resets the count of episodes in a row.
// A revive error is logged once per episode and still counts as the revive.
func (d *daemon) apiErrorNoticeDue(ctx context.Context, slug, key string, statusTime time.Time, memory *RunNoticeState) bool {
	next, notice, revive := apiErrorDue(*memory, key, statusTime)
	if revive {
		if err := d.deps.RunNotices.ReviveAPIError(ctx, slug); err != nil {
			if ctx.Err() == nil {
				d.noticeFailures.Fail(slug+"|revive", "dobbyengine: could not revive the session stalled on an API error", "slug", slug, "error", err)
			}
		} else {
			d.noticeFailures.Recover(slug+"|revive", "dobbyengine: the API-error revive succeeds again", "slug", slug)
		}
	}
	*memory = next
	return notice
}

// deliverRunNotice makes one attempt to post line about the run slug, and reports whether it was posted.
// A posted notice records its run-notice event as a wake.
// A notice not posted within its allowed probe ticks is dropped with a Warn.
func (d *daemon) deliverRunNotice(ctx context.Context, slug, key, condition, line string) bool {
	deliveryKey := slug + "|" + key
	if d.deliveries == nil {
		d.deliveries = map[string]*noticeDelivery{}
	}
	delivery := d.deliveries[deliveryKey]
	if delivery == nil {
		delivery = &noticeDelivery{}
		d.deliveries[deliveryKey] = delivery
	}
	post := d.deps.RunNotices.Post
	if delivery.dropped || post == nil {
		return false
	}
	err := post(ctx, slug, line)
	if err == nil {
		delete(d.deliveries, deliveryKey)
		_ = d.recordRunEvent(hubevents.KindRunNotice, slug, eventText(line), hubevents.ClassRunNotice, hubevents.DeliveryWake)
		return true
	}
	delivery.attempts++
	logger.Warn("dobbyengine: run notice not delivered", "slug", slug, "condition", condition, "attempt", delivery.attempts, "error", err)
	if delivery.attempts >= runNoticeMaxAttempts {
		delivery.dropped = true
		logger.Warn("dobbyengine: run notice dropped", "slug", slug, "condition", condition, "attempts", delivery.attempts)
	}
	return false
}

// saveNoticeMemory writes memory into the run's entry of the state record unless it equals old.
// A write failure is a Warn: a lost memory costs at most one repeated notice.
func (d *daemon) saveNoticeMemory(slug string, memory, old RunNoticeState) {
	if memory == old {
		return
	}
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		if s.Runs == nil {
			s.Runs = map[string]RunState{}
		}
		rs := s.Runs[slug]
		rs.Notice = memory
		s.Runs[slug] = rs
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the run notice memory could not be recorded", "slug", slug, "error", err)
	}
}

// renderRunNotice renders one run notice line:
// the prefix, the slug, the condition, the child's reason if any, when its state began and its history length.
// Every path under the pair directory is rendered relative to it, since the slug already names the pair.
func renderRunNotice(slug, condition string, child ChildReading, since time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s: %s", runNoticePrefix, slug, pairRelative(condition, child.PairDir))
	if child.Error != "" {
		fmt.Fprintf(&b, "; waiting: %s", oneLineCut(pairRelative(child.Error, child.PairDir), runNoticeErrorMax))
	}
	fmt.Fprintf(&b, "; since %s; history %d", since.UTC().Format(time.RFC3339), child.HistoryLen)
	return b.String()
}

// conditionText renders the condition as the words a notice carries:
// the child's state and row, then `; `, then the finding's own text.
func conditionText(finding noticeFinding, child ChildReading) string {
	state := child.State
	if child.CurrentProducer != "" {
		state += " at " + child.CurrentProducer
	}
	return state + "; " + finding.text
}

// pairRelative strips the pair directory prefix from every path in text that lies under it.
// The prefix is stripped only where it starts a path,
// so a longer path that merely contains the pair directory is left whole.
func pairRelative(text, pairDir string) string {
	if pairDir == "" {
		return text
	}
	pathUnderPair := regexp.MustCompile(`(^|[^\w./\\~-])` + regexp.QuoteMeta(pairDir+string(filepath.Separator)))
	return pathUnderPair.ReplaceAllString(text, "${1}")
}

// oneLineCut replaces control characters and line separators in s with spaces and cuts it to max characters.
func oneLineCut(s string, max int) string {
	runes := []rune(s)
	for i, r := range runes {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			runes[i] = ' '
		}
	}
	if len(runes) > max {
		runes = runes[:max]
	}
	return string(runes)
}

// resetText renders when a usage limit resets, in UTC as a notice's since is, or that its reset time is unknown.
func resetText(resetsAt time.Time) string {
	if resetsAt.IsZero() {
		return "reset time unknown"
	}
	return "resets " + resetsAt.UTC().Format(time.RFC3339)
}

// resetStamp returns the episode stamp of a usage limit that resets at resetsAt:
// its Unix seconds, or 0 for an unknown reset time.
func resetStamp(resetsAt time.Time) int64 {
	if resetsAt.IsZero() {
		return 0
	}
	return resetsAt.Unix()
}

// noticeKey renders the episode key of one condition:
// the condition, the child's state and the stamp that tells its episodes apart.
// The stamp of a driver-dead notice is the first dead reading of that death;
// a quiet and an api-error notice's is the newest agent activity, and a usage-limit notice's the limit's reset time.
func noticeKey(condition, state string, stampNanos int64) string {
	return condition + "|" + state + "|" + strconv.FormatInt(stampNanos, 10)
}

// keepEpisode drops the keys the child's current reading no longer belongs to.
// A key ends with its episode when the child's state changed.
// A quiet or api-error key also ends when the newest agent activity moved.
// A usage-limit key also ends when no run reads usage-limited any more.
// A driver-dead key also ends with its death: driverDeadSince is the start of the current one, zero while there is none.
// A quiet, api-error or usage-limit key stays while the activity cannot be read.
func keepEpisode(keys []string, state string, driverDeadSince time.Time, activity activityStamp) []string {
	var kept []string
	for _, k := range keys {
		parts := strings.Split(k, "|")
		if len(parts) != 3 || parts[1] != state {
			continue
		}
		switch parts[0] {
		case conditionUsageLimit:
			if activity.known && !activity.usageLimited {
				continue
			}
		case conditionQuiet, conditionAPIError:
			if activity.known && parts[2] != strconv.FormatInt(activity.nanos, 10) {
				continue
			}
		default:
			if driverDeadSince.IsZero() || parts[2] != strconv.FormatInt(driverDeadSince.UnixNano(), 10) {
				continue
			}
		}
		kept = append(kept, k)
	}
	return kept
}

// LiveNotice is one notice the dobby sent for a run whose episode the run's marker still holds.
type LiveNotice struct {
	// Condition is the notice's condition: driver-dead, quiet, api-error or usage-limit.
	Condition string
	// Since is when the marker was last written, which is when the run's notices last changed.
	// Every notice of a run shares it, since the marker holds no time per notice.
	Since time.Time
}

// LiveNotices returns the notices the episode marker at path holds for a child now in childState.
// A key of another state belongs to an episode that ended.
// A marker that is absent or unreadable holds none.
func LiveNotices(path, childState string) []LiveNotice {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	var notices []LiveNotice
	for _, key := range readNoticeKeys(path) {
		parts := strings.Split(key, "|")
		if len(parts) == 3 && parts[1] == childState {
			notices = append(notices, LiveNotice{Condition: parts[0], Since: info.ModTime()})
		}
	}
	return notices
}

// readNoticeKeys reads the episode keys the marker at path holds, none when it is absent or unreadable.
func readNoticeKeys(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var keys []string
	for _, line := range strings.Split(string(raw), "\n") {
		if line != "" {
			keys = append(keys, line)
		}
	}
	return keys
}

// saveNoticeKeys writes keys to the marker at path unless they equal old.
// A write failure is a Warn: a lost marker costs at most one repeated notice.
func saveNoticeKeys(path, slug string, keys, old []string) {
	if strings.Join(keys, "\n") == strings.Join(old, "\n") {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		logger.Warn("dobbyengine: create the run notice marker's directory failed", "slug", slug, "path", path, "error", err)
		return
	}
	content := ""
	if len(keys) > 0 {
		content = strings.Join(keys, "\n") + "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		logger.Warn("dobbyengine: write the run notice marker failed", "slug", slug, "path", path, "error", err)
	}
}
