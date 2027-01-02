// unjudged.go lists the reasons a gate call can judge no code, with the words each reason is reported in.
// It renders and finds the line a call closes with for such a reason.

package gateslot

import (
	"fmt"
	"slices"
	"strings"
)

// UnjudgedCause is a reason a gate call judged no code, so that no change to the code mends it.
// The zero value is no such reason.
type UnjudgedCause string

const (
	// CauseRunnerCrash means every failed run, its one rerun included, ended on a crash with no failing test.
	// A crash is a signal or a fatal error of the runtime itself.
	CauseRunnerCrash UnjudgedCause = "runner crash"
	// CauseMemoryPressure means the memory guard stopped runs, their one rerun included, for a limit other load filled.
	CauseMemoryPressure UnjudgedCause = "memory pressure"
	// CauseTempSpace means the filesystem of the temporary files was short of space while a failed run ran.
	CauseTempSpace UnjudgedCause = "temp space"
	// CauseConfigRefused means the call ran no test, as its gate config did not load.
	CauseConfigRefused UnjudgedCause = "config refused"
	// CausePrebuiltLost means a run's prebuilt lym binary vanished while its tests used it.
	CausePrebuiltLost UnjudgedCause = "prebuilt lost"
	// CauseMissingToolchain means the shell of a build or a tier found no program of the name it starts,
	// or that a program pinned by version could not be fetched or built.
	CauseMissingToolchain UnjudgedCause = "missing toolchain"
	// CauseFarmFault means the farm's own state kept a run and its rerun from a verdict, or no farm took the run.
	CauseFarmFault UnjudgedCause = "farm fault"
	// CauseFarmLack means the farm lacked the same dependency of a run in its attempt and its rerun.
	CauseFarmLack UnjudgedCause = "farm lack"
	// CauseTentRefused means no tent started for a run or a build, so its command never ran.
	CauseTentRefused UnjudgedCause = "tent refused"
	// CauseQuotaUsedUp means every failed test of a run met a used-up quota of an outside service, such as GitHub's.
	CauseQuotaUsedUp UnjudgedCause = "quota used up"
	// CauseServiceDown means an outside service kept every failed test of a run from a verdict.
	// At least one of them got a server error or no answer from it, and the others may have met a used-up quota.
	CauseServiceDown UnjudgedCause = "service down"
)

// Unjudged is one reason a gate call, or a run of it, judged no code.
type Unjudged struct {
	Cause UnjudgedCause
	// Named is what the reason is about, such as the runs a closing line names, a crash's name or a config's error.
	// It is empty when the cause says it all.
	Named string
}

// unjudgedRow holds the words one cause is reported in.
type unjudgedRow struct {
	cause UnjudgedCause
	// prefix opens the cause's closing line, ahead of what the line names.
	prefix string
	// closing ends the line from its first semicolon on.
	// It is empty for a line that names an error in full, semicolons included.
	closing string
	// detail opens the short account of the cause, ahead of what the line names.
	detail string
	// stop says what stopped the call, as words that follow a possessive.
	stop string
	// advice says what running the call again takes.
	advice string
}

// unjudgedRows holds one row per cause, in the order that decides for a log naming several.
var unjudgedRows = []unjudgedRow{
	{
		cause:  CauseRunnerCrash,
		prefix: "lym gate test: runner crash: ",
		closing: "; every failed run ended on a signal or a fatal error of the runtime with no failing test, in its run and its one rerun, so no test judged the code; " +
			"way forward: re-run the same command, and when the runner crashes again, look in the runs' logs for a fault of the runtime itself, " +
			"such as a .NET CLR or Go runtime error",
		detail: "gate test runner crashed with no failing test: ",
		stop:   "test runner crashed in its run and its one rerun",
		advice: "when the runner crashes again, find the runtime's own fault in the output",
	},
	{
		cause:  CauseMemoryPressure,
		prefix: "lym gate test: memory pressure stop: ",
		closing: "; the memory guard killed a test binary of each in its run and its one rerun " +
			"because other load had nearly filled the memory limit the call runs under, so no test judged the code; " +
			"way forward: wait for that load to end, then re-run the same command",
		detail: "gate test stopped for a memory limit other load filled: ",
		stop:   "run was stopped for a memory limit other load filled, as was its one rerun",
		advice: "the other load has to end before that run",
	},
	{
		cause:  CauseTempSpace,
		prefix: "lym gate test: temp space stop: ",
		closing: "; the filesystem that holds the temporary files was short of space while each of them ran, " +
			"which fails tests whatever the code does, so no failed run judged the code; " +
			"way forward: free space on the filesystem the line names, then re-run the same command",
		detail: "gate test ran short of temporary space: ",
		stop:   "run was short of space for its temporary files, which is a fault of the machine and not of the code",
		advice: "space has to be freed for temporary files on the machine before that run",
	},
	{
		cause:  CauseConfigRefused,
		prefix: "lym gate test: config refusal: ",
		detail: "gate test ran no test, as its gate config did not load: ",
		stop:   "gate call ran no test, as its gate config did not load",
		advice: "when the config refuses again, take the step its refusal in the output names, the current lym binary for a build skew",
	},
	{
		cause:  CauseTentRefused,
		prefix: "lym gate test: tent refusal: ",
		closing: "; no tent started for it, which is a fault of the machine and not of the code, so its command never ran; " +
			"way forward: the operator takes the step the refusal in the output names, and `lym tent status` shows what the hub's tents wait for, then re-run the same command",
		detail: "gate test got no tent to run in: ",
		stop:   "run got no tent to run in, which is a fault of the machine and not of the code",
		advice: "the hub's tents have to start before that run, and `lym tent status` shows what they wait for",
	},
	{
		cause:  CausePrebuiltLost,
		prefix: "lym gate test: prebuilt lym lost: ",
		closing: "; the prebuilt lym binary of each vanished while its tests used it, and no other failed run judged the code; " +
			"way forward: re-run the same command",
		detail: "gate test ran without its prebuilt lym binary, which vanished: ",
		stop:   "run lost its prebuilt lym binary, which vanished while its tests used it",
		advice: "when the binary vanishes again, find what removed it from the gate's store of prebuilt lym binaries",
	},
	{
		cause:  CauseMissingToolchain,
		prefix: "lym gate test: missing toolchain: ",
		closing: "; a program was not found on the PATH, or a pinned one could not be fetched or built, so no test judged the code and no change to the code mends it; " +
			"way forward: install the program where it is missing, and put it on the PATH of the process that runs the gate, " +
			"or for a pinned program run the command its error names with the network up, then re-run the same command; " +
			"a gate that lym starts itself has the PATH of the lym process that started it, which can lack what a shell's own profile adds, " +
			"so start that process again from a shell that finds the program",
		detail: "gate test lacked a program: ",
		stop:   "build, test or lint command needs a program that was not found on its PATH or could not be fetched",
		advice: "the program has to be on the PATH of the lym process that starts that run, which can lack what a shell's profile adds, " +
			"so resume from a shell that finds the program, and fetch a pinned one with the network up",
	},
	{
		cause:  CauseFarmLack,
		prefix: "lym gate test: farm lacks a dependency: ",
		closing: "; the farm lacked the same dependency in the run and its one rerun, so no failed run judged the code, and waiting does not help; " +
			"way forward: re-run the same command with `--host local`, which runs it on this machine",
		detail: "gate test got no verdict, as the farm lacks a dependency: ",
		stop:   "run failed on the farm, which lacks a dependency of it in its rerun too",
		advice: "waiting does not help, so first run the gate command with `--host local`, which runs it on this machine",
	},
	{
		cause:  CauseFarmFault,
		prefix: "lym gate test: farm fault: ",
		closing: "; the farm gave no verdict for the farm's own state, and no failed run judged the code; " +
			"way forward: wait until `lym gate status` shows that the farm takes runs, then re-run the same command",
		detail: "gate test got no verdict from the farm: ",
		stop:   "run got no verdict from the farm, for the farm's own state",
		advice: "the farm has to take runs before that run, which `lym gate status` shows",
	},
	{
		cause:  CauseQuotaUsedUp,
		prefix: "lym gate test: quota used up: ",
		closing: "; every failed test of each met a used-up quota of an outside service, so no failed run judged the code; " +
			"way forward: wait for the reset the line names, then re-run the same command",
		detail: "gate test got no verdict, as an outside service's quota was used up: ",
		stop:   "tests met a used-up quota of an outside service, which is no fault of the code",
		advice: "the quota has to reset before that run",
	},
	{
		cause:  CauseServiceDown,
		prefix: "lym gate test: service down: ",
		closing: "; an outside service gave every failed test of each a server error, no answer or a used-up quota, so no failed run judged the code; " +
			"way forward: wait until the service answers this machine again, and for the reset of any quota the line names, then re-run the same command",
		detail: "gate test got no verdict, as an outside service was down: ",
		stop:   "tests got a server error or no answer from an outside service, which is no fault of the code",
		advice: "the service has to answer this machine before that run",
	},
}

// row returns the words of c, which is one of the declared causes.
func (c UnjudgedCause) row() unjudgedRow {
	for _, row := range unjudgedRows {
		if row.cause == c {
			return row
		}
	}
	panic(fmt.Sprintf("gateslot: %q is no unjudged cause", string(c)))
}

// Stop says what kept a call from judging the code, as words that follow a possessive such as "the verify command's".
// c is one of the declared causes.
func (c UnjudgedCause) Stop() string { return c.row().stop }

// Advice returns the clause that closes the way forward of running such a call again.
// c is one of the declared causes.
func (c UnjudgedCause) Advice() string { return c.row().advice }

// Line renders the line that closes a call u kept from judging the code, with its way forward.
// The line is only for a call none of whose failed runs judged the code.
// Named is a config's error for a refused config, written on the line with every run of whitespace as one space.
// For any other cause it names each such run, and holds no semicolon.
func (u Unjudged) Line() string {
	row := u.Cause.row()
	if row.closing == "" {
		return row.prefix + strings.Join(strings.Fields(u.Named), " ")
	}
	return row.prefix + u.Named + row.closing
}

// Detail returns a short account of u: its cause, then what it names.
func (u Unjudged) Detail() string { return u.Cause.row().detail + u.Named }

// FindUnjudged returns the reason the closing lines of log give for judging no code, and false when they give none.
// A log can hold the lines of several calls;
// a fixed order of the causes then decides, not the order of the lines.
// A line of a cause in except counts as absent.
func FindUnjudged(log string, except ...UnjudgedCause) (found Unjudged, ok bool) {
	for _, row := range unjudgedRows {
		if slices.Contains(except, row.cause) {
			continue
		}
		named, ok := findLineAfter(log, row.prefix)
		if !ok {
			continue
		}
		if row.closing != "" {
			named, _, _ = strings.Cut(named, ";")
		}
		return Unjudged{Cause: row.cause, Named: named}, true
	}
	return Unjudged{}, false
}
