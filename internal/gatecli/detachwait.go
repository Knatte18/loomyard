// detachwait.go chooses how long a capped call waits for its run.
// It reads this machine's runs of the call's gate key in the last day to decide whether the long cap pays off.

package gatecli

import (
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
)

// chooseCap returns how long the call, started at now, waits for its run.
// It returns the call's long cap when the call names a gate key and allows reruns,
// and the runs of that key within a day before now outlast its cap times its reruns.
// Otherwise it returns the call's cap, including when the run records cannot be read.
// An estimate from a few earlier calls can pick wrong, but a wrong pick costs only cache money, never a verdict.
func chooseCap(call frontCall, now time.Time, readRecords func(dir string, since time.Time) ([]gateslot.RunRecord, error)) time.Duration {
	if call.gateKey == "" || call.maxReruns <= 0 {
		return call.cap
	}
	records, err := readRecords(call.recordsDir, now.Add(-gateslot.HistoryMaxAge))
	if err != nil {
		logger.Warn("gate test: could not read the run records, so the call waits its short cap", "dir", call.recordsDir, "cause", err)
		return call.cap
	}
	if longWait(records, call.gateKey, call.cap, call.maxReruns) {
		return call.longCap
	}
	return call.cap
}

// longWaitCalls is how many of a key's latest full calls longWait weighs.
const longWaitCalls = 5

// longWaitMinCalls is how many full calls a host needs before its calls are weighed.
const longWaitMinCalls = 3

// longWait reports whether the runs of the gate key outlast the break-even of capWait times maxReruns.
// The break-even means one long wait costs less than as many short ones.
// Only a full call counts: each tier it lists has a record that is not a build,
// and no record of the call is carried, abandoned or of an empty scope.
// An empty scope is a record that is neither a build nor carried, and has neither a command nor a blocking build.
// A tier a failed build blocked names that build as its blocker, so a call whose build failed still counts.
// Records without a call id, or with no verdict, are left out.
// A call whose tiers ran on more than one host is left out, and a record that names no host is this machine's.
// A call's wall time runs from its earliest start to its latest end.
// A record starts at its wait start, or at its start when it has none.
// Per host, the latest `longWaitCalls` full calls by start are weighed,
// and a host needs at least `longWaitMinCalls` of them.
// The answer is true when the longer of the hosts' median wall times exceeds capWait times maxReruns.
func longWait(records []gateslot.RunRecord, key string, capWait time.Duration, maxReruns int) bool {
	byCall := map[string][]gateslot.RunRecord{}
	for _, record := range records {
		if record.GateKey == key && record.CallID != "" && record.Outcome != gateslot.OutcomeNoVerdict {
			byCall[record.CallID] = append(byCall[record.CallID], record)
		}
	}
	type fullCall struct {
		start time.Time
		wall  time.Duration
	}
	byHost := map[string][]fullCall{}
	for _, call := range byCall {
		if !ranEveryListedTier(call) {
			continue
		}
		host, oneHost := callHost(call)
		if !oneHost {
			continue
		}
		start, end := callSpan(call)
		byHost[host] = append(byHost[host], fullCall{start: start, wall: end.Sub(start)})
	}
	longest, found := time.Duration(0), false
	for _, calls := range byHost {
		if len(calls) < longWaitMinCalls {
			continue
		}
		slices.SortFunc(calls, func(a, b fullCall) int { return a.start.Compare(b.start) })
		calls = calls[max(0, len(calls)-longWaitCalls):]
		walls := make([]time.Duration, len(calls))
		for i, call := range calls {
			walls[i] = call.wall
		}
		slices.Sort(walls)
		median := walls[len(walls)/2]
		if len(walls)%2 == 0 {
			median = (walls[len(walls)/2-1] + walls[len(walls)/2]) / 2
		}
		if !found || median > longest {
			longest, found = median, true
		}
	}
	return found && longest > capWait*time.Duration(maxReruns)
}

// callHost returns the host every tier record of one call names, "" standing for this machine.
// It returns false when the call's tiers ran on more than one host.
// The build step's record names no host and is left out.
func callHost(call []gateslot.RunRecord) (string, bool) {
	host, seen := "", false
	for _, record := range call {
		if record.Build {
			continue
		}
		if seen && record.Host != host {
			return "", false
		}
		host, seen = record.Host, true
	}
	return host, true
}

// ranEveryListedTier reports whether the records of one call show every tier its tier list names ran to an outcome.
// A call counts as full only when this holds.
func ranEveryListedTier(call []gateslot.RunRecord) bool {
	ran := map[int]bool{}
	for _, record := range call {
		emptyScope := !record.Build && !record.Carried && record.Command == "" && record.BlockedBy == ""
		if record.Carried || record.Abandoned || emptyScope {
			return false
		}
		if !record.Build {
			ran[record.Tier] = true
		}
	}
	// Every record of one call carries the call's tier list.
	return !slices.ContainsFunc(call[0].TierList, func(tier int) bool { return !ran[tier] })
}

// callSpan returns the earliest start and the latest end of the records of one call.
func callSpan(call []gateslot.RunRecord) (start, end time.Time) {
	for i, record := range call {
		recordStart := record.WaitStart
		if recordStart.IsZero() {
			recordStart = record.Start
		}
		if i == 0 || recordStart.Before(start) {
			start = recordStart
		}
		if record.End.After(end) {
			end = record.End
		}
	}
	return start, end
}
