// end.go implements the one end sequence of a run's processes,
// for the registered processes of an owner or for one unregistered pid.
// It can also ask a registered process for its goroutine stacks before the end.

package runproc

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

const (
	// endGrace is how long processes get to exit after SIGTERM, before SIGKILL is sent.
	endGrace = 5 * time.Second
	// killBound is the time processes get to disappear after SIGKILL before they count as survivors.
	killBound = 2 * time.Second
	// endPasses is how many times an end lists an owner's records, so a process registered during the end is reached.
	endPasses = 3
	// pollInterval is the pause between the readings that wait for processes to disappear.
	pollInterval = 100 * time.Millisecond
)

// Ended is one process an end sequence signalled and found gone, or, inside a SurvivorsError, one process still alive.
type Ended struct {
	PID int
	// Role is the record's role, with a "descendant of " prefix for a process found below a record.
	Role string
}

// SurvivorsError reports processes that were still alive after SIGKILL and its bound.
type SurvivorsError struct {
	Survivors []Ended
}

// Error names each survivor's pid and role.
func (e *SurvivorsError) Error() string {
	names := make([]string, len(e.Survivors))
	for i, survivor := range e.Survivors {
		names[i] = fmt.Sprintf("%d (%s)", survivor.PID, survivor.Role)
	}
	return "runproc: processes survived the end: " + strings.Join(names, ", ")
}

// End ends every live process registered under owner in dir.
// It also ends the processes below them, except callerPID and its ancestors.
// Before the first signal it writes an EndNotice naming the caller for each process it is about to signal,
// so a process that catches the signal reads who sent it.
// Each process is sent SIGTERM and, once the grace is spent, SIGKILL.
// A signal reaches a pid only while its start time is unchanged.
// A process group receives a signal only while a live process still reports it.
// It returns each process it ended and, when some survive SIGKILL, a *SurvivorsError.
// A record that carries InProcess is left alone with its process and the processes below it, as every end leaves it.
// On Windows, where no process or group can be told apart or signalled, it signals nothing.
func End(dir, owner string, callerPID int) ([]Ended, error) {
	return productionEnder().end(dir, owner, callerPID, endsEveryRole)
}

// EndSparing ends like End, leaving alone every live process registered under owner with a role in spare.
// The processes below such a process are left alone as well.
func EndSparing(dir, owner string, callerPID int, spare ...string) ([]Ended, error) {
	return productionEnder().end(dir, owner, callerPID, endsEveryRoleBut(spare))
}

// SuspendSparing ends like EndSparing,
// and its end notices mark the end as one the next driver of each ended run resumes.
// It serves the end of a run's session that leaves the run itself to go on later.
func SuspendSparing(dir, owner string, callerPID int, spare ...string) ([]Ended, error) {
	e := productionEnder()
	e.resumes = true
	return e.end(dir, owner, callerPID, endsEveryRoleBut(spare))
}

// EndRole ends like End, but only the live processes registered under owner with the given role.
// The processes below them are ended too.
// Every record of another role, and every process below such a record, is left alone.
// It serves the end of one part of a run, such as a beam's dobby, while the rest of the owner's processes go on.
func EndRole(dir, owner, role string, callerPID int) ([]Ended, error) {
	return productionEnder().end(dir, owner, callerPID, endsOnlyRole(role))
}

// SuspendRole ends like EndRole,
// and its end notices mark the end as one the next driver of each ended run resumes.
// It serves the stop of a dobby whose runs are to go on under the next dobby, as after a pause.
func SuspendRole(dir, owner, role string, callerPID int) ([]Ended, error) {
	e := productionEnder()
	e.resumes = true
	return e.end(dir, owner, callerPID, endsOnlyRole(role))
}

// EndRecord ends like End, but only the live process registered under owner with the given pid.
// The processes below it are ended too.
// Every other record of the owner, whatever its role, and every process below such a record, is left alone.
// It serves the end of one child while another of the same role goes on.
func EndRecord(dir, owner string, pid, callerPID int) ([]Ended, error) {
	return productionEnder().end(dir, owner, callerPID, endsOnlyPID(pid))
}

// QuitRecord sends SIGQUIT to the live process registered under owner with the given pid, and to that process alone.
// It then waits up to the grace for the process to exit.
// A Go program prints its goroutine stacks to its standard error and exits on SIGQUIT,
// so the quit shows where a stalled process was blocked.
// Once the process has exited, it calls onExit and then ends the group and the processes below it as End ends them.
// onExit is the caller's chance to read what the process wrote, before those ends take their time.
// It never signals callerPID or its ancestors.
// It returns each process that exited or was ended and, when some survive SIGKILL, a *SurvivorsError.
// A process still running after the grace, and the processes below it, are left for EndRecord.
// On Windows, which has no SIGQUIT, it signals nothing.
func QuitRecord(dir, owner string, pid, callerPID int, onExit func()) ([]Ended, error) {
	return productionEnder().quitRecord(dir, owner, pid, callerPID, onExit)
}

// EndSubject ends every process this machine runs for a subject that another machine now owns.
// subject is the owner the subject's own processes register under: a beam's slug, or HubOwner for the hub's root.
// runs are the owners of the runs the subject holds.
// It ends each run's processes first, then the subject's own processes but its dobby.
// When endDobby is set, the dobby ends last, so no dobby pass starts a run again while the rest end.
// A caller whose dobby hands the subject over itself leaves endDobby unset, so the hand-over runs to its end.
// A teardown child is always left alone.
// Only an operator's deliberate end may stop the remote steps of a teardown.
// Among the subject's own processes, those that serve the whole hub are left alone too:
// the board syncs, the detached pushes, the Slack relay and the farm listener and starter.
// So is the runner of an action's script, since a script cut off half-way leaves its work half done.
// A failed end does not stop the others.
// It returns every process it ended, with the failures joined;
// errors.As still finds a *SurvivorsError among them.
func EndSubject(dir, subject string, runs []string, callerPID int, endDobby bool) ([]Ended, error) {
	return productionEnder().endSubject(dir, subject, runs, callerPID, endDobby)
}

var (
	// runPassSpared lists the roles the pass over a subject's run leaves alone.
	runPassSpared = []string{RoleTeardown}
	// subjectPassSpared lists the roles the pass over the subject's own records leaves alone:
	// the dobby, which the last pass ends or leaves to its own hand-over, the roles that serve the whole hub,
	// and the runner of an action's script.
	subjectPassSpared = []string{
		RoleDobby, RoleTeardown, RoleSync, RolePush, RoleSlackRelay, RoleFarmListener, RoleActionRunner,
	}
)

// endSubject ends the processes of runs and then those of subject, its dobby only when endDobby is set.
// It returns every process it ended, with the failures joined.
func (e ender) endSubject(dir, subject string, runs []string, callerPID int, endDobby bool) ([]Ended, error) {
	var ended []Ended
	var failures []error
	collect := func(more []Ended, err error) {
		ended = append(ended, more...)
		if err != nil {
			failures = append(failures, err)
		}
	}
	for _, run := range runs {
		collect(e.end(dir, run, callerPID, endsEveryRoleBut(runPassSpared)))
	}
	collect(e.end(dir, subject, callerPID, endsEveryRoleBut(subjectPassSpared)))
	if endDobby {
		collect(e.end(dir, subject, callerPID, endsOnlyRole(RoleDobby)))
	}
	return ended, errors.Join(failures...)
}

// endsEveryRole selects every record.
func endsEveryRole(Record) bool { return true }

// endsEveryRoleBut returns a selector of the records whose role is not in spare.
func endsEveryRoleBut(spare []string) func(Record) bool {
	return func(record Record) bool { return !slices.Contains(spare, record.Role) }
}

// endsOnlyRole returns a selector of the records with the given role.
func endsOnlyRole(role string) func(Record) bool {
	return func(record Record) bool { return record.Role == role }
}

// endsOnlyPID returns a selector of the records with the given pid.
func endsOnlyPID(pid int) func(Record) bool {
	return func(record Record) bool { return record.PID == pid }
}

// EndProcess ends one process that is registered nowhere.
// It sends SIGTERM, then SIGKILL after the grace, and signals only while startTime still matches.
// It returns a *SurvivorsError when the process is alive after the bound.
func EndProcess(pid int, startTime, role string) ([]Ended, error) {
	return productionEnder().endProcess(pid, startTime, role)
}

// ender carries the seams of the end sequence, so it can be driven over a scripted process table and a fake clock.
type ender struct {
	stats         func() ([]proc.StatEntry, error)
	startTime     func(pid int) (string, bool)
	isAlive       func(pid int) bool
	isAncestor    func(pid int) bool
	signalProcess func(pid int, kill bool) error
	signalGroup   func(pgid int, kill bool) error
	quitProcess   func(pid int) error
	sleep         func(time.Duration)
	now           func() time.Time
	goos          string
	// callerArgv is the command line an end notice names the caller by.
	callerArgv []string
	// resumes marks every end notice the sequence writes as an end the ended runs' next driver resumes.
	resumes bool
}

// productionEnder returns an ender that works on the machine's real processes and clock.
func productionEnder() ender {
	return ender{
		callerArgv:    os.Args,
		stats:         proc.ListStats,
		startTime:     proc.StartTime,
		isAlive:       proc.IsAlive,
		isAncestor:    proc.IsAncestor,
		signalProcess: proc.SignalProcess,
		signalGroup:   proc.SignalGroup,
		quitProcess:   proc.QuitProcess,
		sleep:         time.Sleep,
		now:           time.Now,
		goos:          runtime.GOOS,
	}
}

// watched is a process an end sequence waits for, identified by pid and the start time read with it.
type watched struct {
	pid       int
	startTime string
	role      string
}

// unit is one signal an end sequence sends: to a pid, or to a group when group is set.
// members are the processes the signal is meant to end.
type unit struct {
	pid       int
	startTime string
	group     int
	members   []watched
}

// recordLister returns the lister an end reads records through.
// A record whose leader is a zombie stays listed:
// members of its group may still run, and the group signal must reach them.
func (e ender) recordLister() lister {
	return lister{startTime: e.startTime, isAlive: e.isAlive, isRunning: e.isAlive}
}

// end signals every live record of owner in dir that ends selects, and the processes below it.
// A record that ends rejects is skipped like callerPID, with the processes below it.
func (e ender) end(dir, owner string, callerPID int, ends func(Record) bool) ([]Ended, error) {
	if e.goos == "windows" {
		return nil, nil
	}
	list := e.recordLister()
	attempted := map[string]bool{}
	var ended, survivors []Ended
	var unrecorded []watched
	defer func() { e.removeNotices(dir, owner, unrecorded) }()
	for pass := 0; pass < endPasses; pass++ {
		records, err := list.list(dir, owner)
		if err != nil {
			return ended, err
		}
		var todo []Record
		spared := map[int]bool{}
		for _, record := range records {
			if !ends(record) || record.InProcess {
				spared[record.PID] = true
			}
		}
		for _, record := range records {
			key := strconv.Itoa(record.PID) + "-" + record.StartTime
			if record.PID == callerPID || e.isAncestor(record.PID) || spared[record.PID] || attempted[key] {
				continue
			}
			attempted[key] = true
			todo = append(todo, record)
		}
		if len(todo) == 0 {
			break
		}
		stats, err := e.stats()
		if errors.Is(err, errors.ErrUnsupported) {
			return ended, nil
		}
		if err != nil {
			return ended, fmt.Errorf("runproc: read processes: %w", err)
		}
		skip := func(pid int) bool { return pid == callerPID || e.isAncestor(pid) || spared[pid] }
		units := planRecords(todo, stats, skip)
		unrecorded = append(unrecorded, e.writeNotices(dir, owner, records, todo, units, callerPID)...)
		passEnded, passSurvivors, err := e.runUnits(units, stats)
		ended = append(ended, passEnded...)
		for _, survivor := range passSurvivors {
			if !slices.Contains(survivors, survivor) {
				survivors = append(survivors, survivor)
			}
		}
		if err != nil {
			return ended, err
		}
	}
	logger.Info("runproc: ended the processes of an owner", "owner", owner, "ended", len(ended), "survivors", len(survivors))
	if len(survivors) > 0 {
		return ended, &SurvivorsError{Survivors: survivors}
	}
	return ended, nil
}

// quitRecord sends SIGQUIT to the live process registered under owner with the given pid.
// Once that process has exited, it calls onExit and ends what the process left.
// It returns each process that exited or was ended.
func (e ender) quitRecord(dir, owner string, pid, callerPID int, onExit func()) ([]Ended, error) {
	skip := func(candidate int) bool { return candidate == callerPID || e.isAncestor(candidate) }
	if e.goos == "windows" || skip(pid) {
		return nil, nil
	}
	records, err := e.recordLister().list(dir, owner)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(records, func(record Record) bool { return record.PID == pid })
	if at < 0 || records[at].InProcess {
		return nil, nil
	}
	target := watched{pid: pid, startTime: records[at].StartTime, role: records[at].Role}
	stats, err := e.stats()
	if errors.Is(err, errors.ErrUnsupported) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("runproc: read processes: %w", err)
	}
	if !hasRunning(target, stats) {
		return nil, nil
	}
	// Planned before the quit: once the process has exited, its children no longer name it as their parent.
	units := planRecords([]Record{records[at]}, stats, skip)
	err = e.quitProcess(pid)
	logger.Info("runproc: signalled a process", "signal", "SIGQUIT", "pid", pid, "err", err)
	// A process already gone is awaited like a signalled one, so what it left is still ended.
	if err != nil && !errors.Is(err, syscall.ESRCH) {
		return nil, fmt.Errorf("runproc: send SIGQUIT to %d: %w", pid, err)
	}
	remaining, latest, err := e.await([]watched{target}, endGrace)
	if err != nil || len(remaining) > 0 {
		return nil, err
	}
	onExit()
	left, survivors, err := e.runUnits(units, latest)
	ended := []Ended{{PID: pid, Role: target.role}}
	for _, process := range left {
		if process.PID != pid {
			ended = append(ended, process)
		}
	}
	if err != nil {
		return ended, err
	}
	if len(survivors) > 0 {
		return ended, &SurvivorsError{Survivors: survivors}
	}
	return ended, nil
}

// endProcess ends the process pid while its start time is startTime, and returns it under role once it is gone.
func (e ender) endProcess(pid int, startTime, role string) ([]Ended, error) {
	if e.goos == "windows" {
		return nil, nil
	}
	stats, err := e.stats()
	if errors.Is(err, errors.ErrUnsupported) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("runproc: read processes: %w", err)
	}
	target := watched{pid: pid, startTime: startTime, role: role}
	if !hasRunning(target, stats) {
		return nil, nil
	}
	ended, survivors, err := e.runUnits([]unit{{pid: pid, startTime: startTime, members: []watched{target}}}, stats)
	if err != nil {
		return ended, err
	}
	if len(survivors) > 0 {
		return ended, &SurvivorsError{Survivors: survivors}
	}
	return ended, nil
}

// runUnits signals units with SIGTERM and, where a member is left after endGrace, with SIGKILL.
// A unit gets SIGTERM only while it holds against first, and SIGKILL only while it holds against a newer reading.
// It returns the signalled members that went as ended, and those still running killBound after SIGKILL as survivors.
func (e ender) runUnits(units []unit, first []proc.StatEntry) (ended, survivors []Ended, err error) {
	var signalled []watched
	for _, u := range units {
		if e.signal(u, false, first) {
			signalled = append(signalled, u.members...)
		}
	}
	if len(signalled) == 0 {
		return nil, nil, nil
	}
	remaining, latest, err := e.await(signalled, endGrace)
	if err != nil {
		return nil, nil, err
	}
	if len(remaining) > 0 {
		for _, u := range units {
			if overlaps(u.members, remaining) {
				e.signal(u, true, latest)
			}
		}
		if remaining, _, err = e.await(remaining, killBound); err != nil {
			return nil, nil, err
		}
	}
	for _, member := range signalled {
		target := Ended{PID: member.pid, Role: member.role}
		if contains(remaining, member) {
			survivors = append(survivors, target)
		} else {
			ended = append(ended, target)
		}
	}
	return ended, survivors, nil
}

// signal sends SIGTERM, or SIGKILL when kill is set, to the unit if it still holds against stats.
// It reports whether a signal was attempted.
// A failed call still counts as attempted, so that a member it left running is reported as a survivor.
func (e ender) signal(u unit, kill bool, stats []proc.StatEntry) bool {
	signalName := "SIGTERM"
	if kill {
		signalName = "SIGKILL"
	}
	var err error
	switch {
	case u.group != 0 && groupHolds(u, stats):
		err = e.signalGroup(u.group, kill)
		logger.Info("runproc: signalled a process group", "signal", signalName, "pgid", u.group, "err", err)
	case u.group == 0 && hasRunning(watched{pid: u.pid, startTime: u.startTime}, stats):
		err = e.signalProcess(u.pid, kill)
		logger.Info("runproc: signalled a process", "signal", signalName, "pid", u.pid, "err", err)
	default:
		return false
	}
	return true
}

// await waits until no member is running or bound is spent.
// It returns the members still running, with the last reading.
// A member is gone when its pid is absent, a zombie, or carries another start time.
func (e ender) await(members []watched, bound time.Duration) ([]watched, []proc.StatEntry, error) {
	deadline := e.now().Add(bound)
	for {
		stats, err := e.stats()
		if err != nil {
			return nil, nil, fmt.Errorf("runproc: read processes: %w", err)
		}
		var remaining []watched
		for _, member := range members {
			if hasRunning(member, stats) {
				remaining = append(remaining, member)
			}
		}
		if len(remaining) == 0 || !e.now().Before(deadline) {
			return remaining, stats, nil
		}
		e.sleep(pollInterval)
	}
}

// planRecords builds the signals that end records and everything below them in one reading.
// A leader's group is signalled as a whole.
// A process outside a group already signalled is signalled by pid, and one that leads its own group through that group.
// A group unit's members are its leader and every other live process of the group, so each is awaited and escalated;
// skip names the processes never watched.
func planRecords(records []Record, stats []proc.StatEntry, skip func(pid int) bool) []unit {
	byPID := map[int]proc.StatEntry{}
	children := map[int][]proc.StatEntry{}
	for _, entry := range stats {
		byPID[entry.PID] = entry
		children[entry.PPID] = append(children[entry.PPID], entry)
	}

	var units []unit
	groups := map[int]bool{}
	claimed := map[int]bool{}
	running := map[int]bool{}
	recorded := map[int]bool{}
	for _, record := range records {
		recorded[record.PID] = true
	}
	for _, record := range records {
		member := watched{pid: record.PID, startTime: record.StartTime, role: record.Role}
		running[record.PID] = hasRunning(member, stats)
		var members []watched
		if running[record.PID] {
			claimed[record.PID] = true
			members = []watched{member}
		}
		switch {
		case record.PGID > 1:
			if !groups[record.PGID] {
				members = append(members, groupMembers(record.PGID, "descendant of "+record.Role, stats, claimed, recorded, skip)...)
			}
			groups[record.PGID] = true
			units = append(units, unit{pid: record.PID, startTime: record.StartTime, group: record.PGID, members: members})
		case running[record.PID]:
			units = append(units, unit{pid: record.PID, startTime: record.StartTime, members: members})
		}
	}

	visited := map[int]bool{}
	for _, record := range records {
		if !running[record.PID] {
			continue
		}
		role := "descendant of " + record.Role
		pending := []int{record.PID}
		for len(pending) > 0 {
			parent := pending[0]
			pending = pending[1:]
			for _, child := range children[parent] {
				if visited[child.PID] {
					continue
				}
				visited[child.PID] = true
				pending = append(pending, child.PID)
				if child.Zombie || claimed[child.PID] || groups[child.PGID] {
					continue
				}
				claimed[child.PID] = true
				member := watched{pid: child.PID, startTime: child.StartTime, role: role}
				next := unit{pid: child.PID, startTime: child.StartTime, members: []watched{member}}
				if child.PGID == child.PID && child.PGID > 1 {
					next.group = child.PGID
					groups[child.PGID] = true
					next.members = append(next.members, groupMembers(child.PGID, role, stats, claimed, recorded, skip)...)
				}
				units = append(units, next)
			}
		}
	}
	return units
}

// groupMembers returns the live processes of group that no unit claims yet.
// It leaves out recorded pids, which each form their own unit, and the pids skip reports.
// It marks the returned processes claimed.
func groupMembers(group int, role string, stats []proc.StatEntry, claimed, recorded map[int]bool, skip func(pid int) bool) []watched {
	var members []watched
	for _, entry := range stats {
		if entry.PGID != group || entry.Zombie || claimed[entry.PID] || recorded[entry.PID] || skip(entry.PID) {
			continue
		}
		claimed[entry.PID] = true
		members = append(members, watched{pid: entry.PID, startTime: entry.StartTime, role: role})
	}
	return members
}

// hasRunning reports whether stats holds member's pid, with its start time, and not as a zombie.
func hasRunning(member watched, stats []proc.StatEntry) bool {
	for _, entry := range stats {
		if entry.PID == member.pid && entry.StartTime == member.startTime && !entry.Zombie {
			return true
		}
	}
	return false
}

// groupHolds reports whether a live process still holds the unit's group, with a start time at or after the unit's.
// A pid reused under another start time does not count.
// Linux keeps a group id unassigned while any member lives, so a match is the recorded group.
func groupHolds(u unit, stats []proc.StatEntry) bool {
	unitStart, err := strconv.ParseUint(u.startTime, 10, 64)
	if err != nil {
		return false
	}
	for _, entry := range stats {
		if entry.PGID != u.group || entry.Zombie || (entry.PID == u.pid && entry.StartTime != u.startTime) {
			continue
		}
		if start, err := strconv.ParseUint(entry.StartTime, 10, 64); err == nil && start >= unitStart {
			return true
		}
	}
	return false
}

// overlaps reports whether any of members is in remaining.
func overlaps(members, remaining []watched) bool {
	for _, member := range members {
		if contains(remaining, member) {
			return true
		}
	}
	return false
}

// contains reports whether members holds a process with member's pid and start time.
func contains(members []watched, member watched) bool {
	for _, candidate := range members {
		if candidate.pid == member.pid && candidate.startTime == member.startTime {
			return true
		}
	}
	return false
}
