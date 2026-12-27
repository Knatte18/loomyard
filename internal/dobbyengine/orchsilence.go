// orchsilence.go follows whether the orch that takes the chases answers at all.
// Each silence of an orch that does not gets one knock-off on Slack.

package dobbyengine

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// OrchReading is how the orch the chases go to stands.
type OrchReading struct {
	// Worktree is the name of the worktree the orch belongs to.
	Worktree string
	// Live reports whether the orch's session runs.
	Live bool
	// UnreadSince is when the oldest mail the orch has not read was sent, zero when it has read everything.
	UnreadSince time.Time
	// TurnRunning reports whether a live orch is in the middle of a turn.
	// It is also true where the turn does not read.
	TurnRunning bool
}

// OrchSilenceState is the memory of one silence of the orch, kept so a restarted dobby posts no silence twice.
// The zero value means the orch answers.
type OrchSilenceState struct {
	// Since is when the silence began: the sending of the oldest unread mail, or the first sight of the orch down.
	Since time.Time `json:"since,omitzero"`
	// PostedAt is when the silence was posted, zero before it was.
	PostedAt time.Time `json:"posted_at,omitzero"`
}

// same reports whether two memories hold the same instants.
func (s OrchSilenceState) same(other OrchSilenceState) bool {
	return s.Since.Equal(other.Since) && s.PostedAt.Equal(other.PostedAt)
}

// orchSilence is what one probe tick knows of the orch's silence.
type orchSilence struct {
	reading OrchReading
	state   OrchSilenceState
	// postDue reports that the silence has lasted long enough to be posted and has not been.
	postDue bool
}

// nextOrchSilence returns the memory of the orch's silence after reading at now, given the recorded one.
// A live orch with no unread mail is not silent.
// A silence that began after the recorded post is a new one.
func nextOrchSilence(recorded OrchSilenceState, reading OrchReading, now time.Time) OrchSilenceState {
	if !reading.Live {
		if recorded.Since.IsZero() {
			return OrchSilenceState{Since: now}
		}
		return recorded
	}
	if reading.UnreadSince.IsZero() {
		return OrchSilenceState{}
	}
	next := OrchSilenceState{Since: reading.UnreadSince, PostedAt: recorded.PostedAt}
	if next.Since.After(next.PostedAt) {
		next.PostedAt = time.Time{}
	}
	return next
}

// readOrchSilence returns the orch's silence at now, given the state record current.
// The orch is read only while a stall stands chased or a silence is recorded.
// A read that fails keeps the recorded silence and makes no post due.
func (d *daemon) readOrchSilence(ctx context.Context, now time.Time, config Config, current State) *orchSilence {
	silence := &orchSilence{state: current.OrchSilence}
	if d.deps.KnockOff.OrchReading == nil || (current.OrchSilence.Since.IsZero() && !holdsChasedStall(current.Runs)) {
		return silence
	}
	reading, err := d.deps.KnockOff.OrchReading(ctx)
	if err != nil {
		d.knockOffFailures.Fail("|orch-reading", "dobbyengine: whether the orch answers is unreadable; no stall is posted", "error", err)
		return silence
	}
	d.knockOffFailures.Recover("|orch-reading", "dobbyengine: whether the orch answers reads again")
	silence.reading, silence.state = reading, nextOrchSilence(current.OrchSilence, reading, now)
	silence.postDue = !silence.state.Since.IsZero() && silence.state.PostedAt.IsZero() &&
		pauserecord.AwakeSince(silence.state.Since, now, current.Sleeps) >= time.Duration(config.HaltChaseMin)*time.Minute
	return silence
}

// holdsChasedStall reports whether a run of runs holds a stall already chased.
func holdsChasedStall(runs map[string]RunState) bool {
	for _, run := range runs {
		if slices.ContainsFunc(run.KnockOff.Stalls, func(stall StallState) bool { return !stall.ChasedAt.IsZero() }) {
			return true
		}
	}
	return false
}

// postOrchSilence posts a silence that is due, naming stall at stop as what stands unsettled because of it.
// A post that fails is logged and leaves the silence due.
func (d *daemon) postOrchSilence(ctx context.Context, now time.Time, slug string, stop knockOffStop, stall StallState, silence *orchSilence) {
	if !silence.postDue {
		return
	}
	line := stallPostLine(now, slug, stop, stall, *silence)
	if err := d.deps.KnockOff.Slack(ctx, line); err != nil {
		logger.Warn("dobbyengine: the orch's silence was not posted to Slack; the next probe tick tries again", "slug", slug, "stall", stall.Key, "error", err)
		return
	}
	silence.postDue, silence.state.PostedAt = false, now
	d.recordEvent(hubevents.KindKnockOff, slug, eventText(line))
}

// silenceText returns what the post of silence says of the orch, and the way forward that brings the orch back.
func silenceText(silence orchSilence) (what, wayForward string) {
	since := silence.state.Since.UTC().Format(time.RFC3339)
	worktree := silence.reading.Worktree
	if silence.reading.Live {
		return fmt.Sprintf("the orch of %s has left its mail unread since %s", worktree, since),
			fmt.Sprintf("open the orch's pane with `lym reed attach` in the worktree %s and see what holds it", worktree)
	}
	// A silence that began as unread mail keeps its start when the orch then goes down.
	return fmt.Sprintf("the orch of %s is not running, and has not answered since %s", worktree, since),
		fmt.Sprintf("start the orch with `lym beam start` in the worktree %s", worktree)
}

// saveOrchSilence records memory as the orch's silence.
// A write failure is a Warn: a lost record costs at most one repeated post.
func (d *daemon) saveOrchSilence(memory OrchSilenceState) {
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		s.OrchSilence = memory
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the orch's silence could not be recorded", "error", err)
	}
}
