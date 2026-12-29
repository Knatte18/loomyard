// agentrun.go holds the life every helper agent of the dobby has in common, whatever the agent works on:
// its start and record, its deadline, whether its start line reached its session, and its stop.
// It also holds the grace before an idle agent is started anew and the cap on those restarts.

package dobbyengine

import (
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// AgentShuttle starts and stops dobby's agents and names their engine.
// It also reports their waits at usage limits and whether they took their start line.
type AgentShuttle interface {
	// EngineName names the engine a launch with choice resolves to, which the prompt is rendered for.
	EngineName(choice shuttleengine.ModelChoice) (string, error)
	// Start launches spec in a fresh window and returns the new strand's GUID once the agent is running.
	Start(spec shuttleengine.Spec) (strandGUID string, err error)
	// StopStrand ends the strand guid names.
	StopStrand(guid string) error
	// UsageLimitWaitWithin reports how long the run of strand guid waited at usage limits inside the window from to.
	UsageLimitWaitWithin(guid string, from, to time.Time) (time.Duration, error)
	// LineUndelivered reads whether the start line of strand guid has started a turn, and else whether its session is idle.
	LineUndelivered(guid string) (AgentLineReading, error)
}

// NamedAgentShuttle starts and stops the agents whose records carry their strand's full agent name.
// That name is the one to compare with the name of a session acting under such a record.
type NamedAgentShuttle interface {
	AgentShuttle
	// StartNamed launches spec in a fresh window and returns the new strand's GUID and full agent name once the agent runs.
	StartNamed(spec shuttleengine.Spec) (guid, name string, err error)
}

// agentLife is one helper agent of the dobby, from its start until its strand is stopped.
// What the agent works on, where it is recorded and what follows from its outcome are its caller's.
type agentLife struct {
	d       *daemon
	shuttle AgentShuttle
	// guid is the agent's strand, empty before the start.
	guid string
	// title words the agent in the process log's line about a strand that did not stop.
	// name is what the log lines about its start line call the agent.
	title, name string
	// about holds the process log's fields that tell the agent from others of its kind.
	about []any
}

// start launches the agent through launch, which returns its strand, and records that strand through record.
// It leaves no unrecorded agent running.
func (a agentLife) start(launch func() (guid string, err error), record func(guid string) error) error {
	guid, err := launch()
	if err != nil {
		return err
	}
	if err := record(guid); err != nil {
		a.guid = guid
		a.stop()
		return err
	}
	return nil
}

// deadline returns recorded moved later by every wait at a usage limit the agent recorded up to now.
// A wait that cannot be read counts as none, and the read is logged.
func (a agentLife) deadline(recorded, now time.Time) time.Time {
	waited, err := a.shuttle.UsageLimitWaitWithin(a.guid, time.Time{}, now)
	if err != nil {
		logger.Info("dobbyengine: an agent's usage-limit wait is unreadable; its deadline stands", "worktree", a.d.geom.WorktreeName, "strand", a.guid, "error", err)
		return recorded
	}
	return recorded.Add(waited)
}

// stop ends the agent's strand and reports whether it stopped.
// A failure is logged, since the agent ends on its own at its timeout.
func (a agentLife) stop() bool {
	err := a.shuttle.StopStrand(a.guid)
	if err != nil {
		fields := slices.Concat([]any{"worktree", a.d.geom.WorktreeName}, a.about, []any{"strand", a.guid, "error", err})
		logger.Warn("dobbyengine: "+a.title+"'s strand did not stop", fields...)
	}
	return err == nil
}

// The bounds on restarting an agent whose start line never reached its session.
const (
	// agentLineGrace is how long an agent reads idle with its line never started before the dobby restarts it.
	// A delivered line starts its turn within seconds, but a provider can drop a line it read as submitted.
	agentLineGrace = 2 * time.Minute
	// agentLineRestarts caps such restarts since a line was last read as taken.
	// Past it the agent stands until its deadline.
	agentLineRestarts = 2
)

// AgentLineReading is what one reading of an agent's start line finds.
type AgentLineReading struct {
	// Taken reports whether the line has started a turn.
	Taken bool
	// Idle reports whether the agent's session reads idle, or held with a draft in its input box.
	// It is meaningful only while Taken is false.
	Idle bool
}

// lineWatch is what the dobby remembers, in memory only, of the start lines of one kind of agent.
// Its zero value has seen no agent.
type lineWatch struct {
	// idleStrand is the agent read idle with its line never started without a break since idleSince; empty for none.
	idleStrand string
	idleSince  time.Time
	// restarts counts the restarts since a line was last read as taken.
	restarts int
	// capLoggedStrand is the agent whose line about standing past the cap was logged.
	capLoggedStrand string
	// reads is the failure episode of the reading.
	reads logger.Episode
}

// agentLines holds the line watch of each kind of agent the dobby starts.
type agentLines struct {
	triageLine, tidyLine, reflectionLine lineWatch
	// describeLines is keyed by the described beam's slug.
	describeLines map[string]*lineWatch
	// piecerLines is keyed by the piecer's run and stop, and holds the piecers in flight alone.
	piecerLines map[string]*lineWatch
}

// watchOf returns the watch of key in watches, a fresh one when it holds none.
func watchOf(watches *map[string]*lineWatch, key string) *lineWatch {
	if *watches == nil {
		*watches = map[string]*lineWatch{}
	}
	watch, found := (*watches)[key]
	if !found {
		watch = &lineWatch{}
		(*watches)[key] = watch
	}
	return watch
}

// lineLost reports whether the agent, which has written no output and is before its deadline, is to be restarted at now.
// It is once its line has read as never started, in an idle session, without a break for the grace.
// Past the cap on restarts it never is.
// A reading that fails is logged once per episode and changes nothing.
func (a agentLife) lineLost(now time.Time, watch *lineWatch) bool {
	reading, err := a.shuttle.LineUndelivered(a.guid)
	stepFailed(&watch.reads, a.d.geom.WorktreeName, "read whether the "+a.name+" took its line", err)
	switch {
	case err != nil:
		return false
	case reading.Taken:
		watch.idleStrand, watch.restarts = "", 0
		return false
	case !reading.Idle:
		watch.idleStrand = ""
		return false
	case watch.idleStrand != a.guid:
		watch.idleStrand, watch.idleSince = a.guid, now
		if watch.restarts >= agentLineRestarts && watch.capLoggedStrand != a.guid {
			watch.capLoggedStrand = a.guid
			a.d.logLine(now, fmt.Sprintf("%s sits idle with its line never started after %d restarts, so it stands until its deadline",
				a.name, agentLineRestarts))
		}
		return false
	}
	return now.Sub(watch.idleSince) >= agentLineGrace && watch.restarts < agentLineRestarts
}

// noteLineRestart counts and logs the restart of the agent, whose line was lost.
func (a agentLife) noteLineRestart(now time.Time, watch *lineWatch) {
	watch.idleStrand = ""
	watch.restarts++
	a.d.logLine(now, a.name+" restarted: its session sat idle and its line never started a turn")
}
