// attempt.go decides what the end of one farm attempt makes of its tier run.

package farmcore

// AttemptEnd names what the end of a farm attempt makes of its tier run.
type AttemptEnd int

// The ends AttemptEndOf returns.
const (
	// EndVerdict lets the farm's result judge the code.
	EndVerdict AttemptEnd = iota
	// EndLowFreeSpace says the farm ran short of free space during the run, so its result judges nothing.
	EndLowFreeSpace
	// EndCacheFault says a build step failed on a damaged file of the farm's own cache, so the result judges nothing.
	EndCacheFault
	// EndRefused says the farm's result refuses the run, so it judges nothing.
	EndRefused
	// EndNoResultsFile says the tier's JUnit results file did not come back whole beside the result, so it judges nothing.
	EndNoResultsFile
	// EndDeadline says the farm sent no result within the run's allowance from the tree's send.
	EndDeadline
	// EndCancelled says the call was cancelled before the farm sent a result.
	EndCancelled
	// EndFallback says the attempt failed before the farm ran anything,
	// so the tier runs on this machine and the attempt keeps no record.
	EndFallback
	// EndNoResult says the farm run ended with no result and no other cause.
	EndNoResult
)

// AttemptFacts are the facts about the end of one farm attempt that AttemptEndOf reads.
type AttemptFacts struct {
	// Finished says the farm sent a result.
	Finished bool
	// LowFreeSpace says the result reports that the free space for run files fell too low during the run.
	LowFreeSpace bool
	// CacheFault says the result reports a build step that failed on a damaged file of the farm's own cache.
	CacheFault bool
	// Refused says the result refuses the run.
	Refused bool
	// ResultsFile says the tier reads its results from a JUnit file the farm sends back.
	ResultsFile bool
	// ResultsWhole says that file came back whole.
	ResultsWhole bool
	// DeadlinePassed says the run's allowance from the tree's send passed.
	DeadlinePassed bool
	// Cancelled says the call's own context ended.
	Cancelled bool
	// Failed says the attempt returned an error.
	Failed bool
}

// AttemptEndOf returns what the end of a farm attempt makes of its tier run.
// A result judges the code unless it reports low free space, a damaged cache or a refusal,
// or the results file it needs is not whole.
// With no result, a passed deadline or a cancelled call judges nothing.
// An error with neither falls back to this machine, and any other end judges nothing.
func AttemptEndOf(facts AttemptFacts) AttemptEnd {
	switch {
	case facts.Finished && facts.LowFreeSpace:
		return EndLowFreeSpace
	case facts.Finished && facts.CacheFault:
		return EndCacheFault
	case facts.Finished && facts.Refused:
		return EndRefused
	case facts.Finished && facts.ResultsFile && !facts.ResultsWhole:
		return EndNoResultsFile
	case facts.Finished:
		return EndVerdict
	case facts.DeadlinePassed:
		return EndDeadline
	case facts.Cancelled:
		return EndCancelled
	case facts.Failed:
		return EndFallback
	}
	return EndNoResult
}
