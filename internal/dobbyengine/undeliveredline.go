// undeliveredline.go tells when an agent the dobby waits on sits idle because its start line never reached its session.
// It holds the grace before such an agent is started anew and the cap on those restarts, for every kind of agent alike.

package dobbyengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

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

// lineAgent is one agent in flight whose start line the dobby watches.
type lineAgent struct {
	shuttle AgentShuttle
	// guid is the agent's strand, and name what the log calls the agent.
	guid, name string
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

// lineLost reports whether agent, which has written no output and is before its deadline, is to be restarted at now.
// It is once its line has read as never started, in an idle session, without a break for the grace.
// Past the cap on restarts it never is.
// A reading that fails is logged once per episode and changes nothing.
func (d *daemon) lineLost(now time.Time, watch *lineWatch, agent lineAgent) bool {
	reading, err := agent.shuttle.LineUndelivered(agent.guid)
	stepFailed(&watch.reads, d.geom.WorktreeName, "read whether the "+agent.name+" took its line", err)
	switch {
	case err != nil:
		return false
	case reading.Taken:
		watch.idleStrand, watch.restarts = "", 0
		return false
	case !reading.Idle:
		watch.idleStrand = ""
		return false
	case watch.idleStrand != agent.guid:
		watch.idleStrand, watch.idleSince = agent.guid, now
		if watch.restarts >= agentLineRestarts && watch.capLoggedStrand != agent.guid {
			watch.capLoggedStrand = agent.guid
			d.logLine(now, fmt.Sprintf("%s sits idle with its line never started after %d restarts, so it stands until its deadline",
				agent.name, agentLineRestarts))
		}
		return false
	}
	return now.Sub(watch.idleSince) >= agentLineGrace && watch.restarts < agentLineRestarts
}

// noteLineRestart counts and logs the restart of the agent called name.
func (d *daemon) noteLineRestart(now time.Time, watch *lineWatch, name string) {
	watch.idleStrand = ""
	watch.restarts++
	d.logLine(now, name+" restarted: its session sat idle and its line never started a turn")
}
