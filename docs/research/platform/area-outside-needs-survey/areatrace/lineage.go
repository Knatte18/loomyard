// lineage.go rebuilds the process tree of a trace.
// It tells which thread belongs to which thread group.
// It also tells each group's Landlock depth, process name and working directory at any moment.
// Trace files are per thread, so the tree is built by replaying every fork, exec, chdir and landlock event in time order.

package areatrace

import (
	"fmt"
	"math"
	"path"
	"sort"
	"strconv"
	"strings"
)

// Landlock domain names, by the depth of a thread group's stack of rulesets.
const (
	domainOutside = "outside"
	domainArea    = "area"
	domainSession = "session"
)

// unknownProcessName is the name of a thread group that has not exec'd and has no exec'd ancestor.
const unknownProcessName = "?"

// domainOf returns the domain name of a Landlock depth: 0 is outside, 1 is area and 2 or more is session.
func domainOf(depth int) string {
	switch {
	case depth <= 0:
		return domainOutside
	case depth == 1:
		return domainArea
	}
	return domainSession
}

// processName returns name, or unknownProcessName when the group has no known name.
func processName(name string) string {
	if name == "" {
		return unknownProcessName
	}
	return name
}

// threadKey names one traced thread by the strace run that wrote its file and by its thread id.
type threadKey struct {
	run string
	tid int
}

// traceFile is one per-thread file of the trace directory.
type traceFile struct {
	path   string
	thread threadKey
}

// eventKind says what a lineage event changes.
type eventKind int

const (
	// eventFork creates a child process or adds a thread to the caller's thread group.
	eventFork eventKind = iota
	// eventExec renames the caller's thread group.
	eventExec
	// eventChdir changes the caller's thread group's working directory.
	eventChdir
	// eventLandlock deepens the caller's thread group's Landlock domain by one.
	eventLandlock
)

// event is one successful call that changes the lineage.
// For a fork, child is the new thread id and isThread tells whether it joins the caller's group.
// For an exec or chdir, raw and dir are the call's path argument and its directory descriptor's path.
type event struct {
	time     float64
	kind     eventKind
	thread   threadKey
	child    threadKey
	isThread bool
	raw      string
	dir      string
}

// eventOf returns the lineage event a successful call causes, if any.
func eventOf(thread threadKey, c call) (event, bool) {
	if c.result.failed {
		return event{}, false
	}
	switch c.name {
	case "clone", "clone3", "fork", "vfork":
		if c.result.value <= 0 {
			return event{}, false
		}
		return event{
			time:     c.time,
			kind:     eventFork,
			thread:   thread,
			child:    threadKey{run: thread.run, tid: int(c.result.value)},
			isThread: flagSet(c.argText)["CLONE_THREAD"],
		}, true
	case "execve", "execveat", "chdir":
		raw, dir, ok := c.pathArgument(pathCalls[c.name])
		if !ok {
			return event{}, false
		}
		kind := eventExec
		if c.name == "chdir" {
			kind = eventChdir
		}
		return event{time: c.time, kind: kind, thread: thread, raw: raw, dir: dir}, true
	case "landlock_restrict_self":
		return event{time: c.time, kind: eventLandlock, thread: thread}, true
	}
	return event{}, false
}

// groupState is what the trace knows about a thread group at one moment.
type groupState struct {
	depth int
	name  string
	cwd   string
}

// snapshot is the state a thread group holds from one moment until its next snapshot.
type snapshot struct {
	from  float64
	state groupState
}

// threadGroup is one traced process, with the history of its state.
// history is ordered by time and starts with a snapshot that holds from the beginning of time.
type threadGroup struct {
	state   groupState
	history []snapshot
}

// newThreadGroup returns a group that starts in state.
func newThreadGroup(state groupState) *threadGroup {
	return &threadGroup{state: state, history: []snapshot{{from: math.Inf(-1), state: state}}}
}

// record stores the group's current state as holding from time at on.
func (g *threadGroup) record(at float64) {
	g.history = append(g.history, snapshot{from: at, state: g.state})
}

// stateBefore returns the state the group had just before time at.
// A change made by a call stamped exactly at is not yet visible, so a call sees the state it ran in.
func (g *threadGroup) stateBefore(at float64) groupState {
	next := sort.Search(len(g.history), func(i int) bool { return g.history[i].from >= at })
	return g.history[next-1].state
}

// lineage maps every traced thread to its thread group.
type lineage struct {
	groupOf map[threadKey]*threadGroup
	groups  []*threadGroup
}

// groupFor returns the group of a thread.
// A thread that no fork event created is a root, such as the traced command itself, and gets a group of its own.
func (l *lineage) groupFor(thread threadKey) *threadGroup {
	if group, ok := l.groupOf[thread]; ok {
		return group
	}
	group := newThreadGroup(groupState{})
	l.groupOf[thread] = group
	l.groups = append(l.groups, group)
	return group
}

// apply replays one event.
func (l *lineage) apply(ev event) {
	group := l.groupFor(ev.thread)
	switch ev.kind {
	case eventFork:
		if ev.isThread {
			l.groupOf[ev.child] = group
			return
		}
		if _, exists := l.groupOf[ev.child]; exists {
			return
		}
		child := newThreadGroup(group.state)
		l.groupOf[ev.child] = child
		l.groups = append(l.groups, child)
	case eventExec:
		group.state.name = path.Base(resolvePath(ev.raw, ev.dir, group.state.cwd))
		group.record(ev.time)
	case eventChdir:
		group.state.cwd = nextCwd(group.state.cwd, ev.raw)
		group.record(ev.time)
	case eventLandlock:
		group.state.depth++
		group.record(ev.time)
	}
}

// traceStats counts what the first pass over the trace files read and skipped.
type traceStats struct {
	files         int
	lines         int
	unparsable    int
	unfinished    int
	landlockCalls int
}

// collectEvents reads every trace file once and returns the lineage events of all of them, ordered by time.
// Only the events are kept in memory, never the lines.
func collectEvents(files []traceFile) ([]event, traceStats, error) {
	var events []event
	var stats traceStats
	for _, file := range files {
		stats.files++
		err := readTraceLines(file.path, func(c call, kind lineKind) {
			stats.lines++
			switch kind {
			case lineUnparsable:
				stats.unparsable++
			case lineUnfinished:
				stats.unfinished++
			case lineCall:
				if ev, ok := eventOf(file.thread, c); ok {
					if ev.kind == eventLandlock {
						stats.landlockCalls++
					}
					events = append(events, ev)
				}
			}
		})
		if err != nil {
			return nil, traceStats{}, fmt.Errorf("collect lineage events: %w", err)
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].time < events[j].time })
	return events, stats, nil
}

// replayLineage builds the lineage by replaying events in order.
// Every thread that has a file ends up in a group, and a thread no event created becomes a root.
func replayLineage(events []event, files []traceFile) *lineage {
	l := &lineage{groupOf: make(map[threadKey]*threadGroup)}
	for _, ev := range events {
		l.apply(ev)
	}
	for _, file := range files {
		l.groupFor(file.thread)
	}
	return l
}

// domainCounts returns how many thread groups ended in each domain.
func (l *lineage) domainCounts() map[string]int {
	counts := map[string]int{domainOutside: 0, domainArea: 0, domainSession: 0}
	for _, group := range l.groups {
		counts[domainOf(group.state.depth)]++
	}
	return counts
}

// parseThreadKey reads a trace file name of the form <prefix>.<tid>.
func parseThreadKey(name string) (threadKey, error) {
	dot := strings.LastIndexByte(name, '.')
	if dot < 0 {
		return threadKey{}, fmt.Errorf("trace file %q has no .<tid> suffix", name)
	}
	tid, err := strconv.Atoi(name[dot+1:])
	if err != nil || tid <= 0 {
		return threadKey{}, fmt.Errorf("trace file %q has no numeric thread id after its last dot", name)
	}
	return threadKey{run: name[:dot], tid: tid}, nil
}
