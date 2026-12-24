// bouncerentryrules.go decides what a Bouncer does over a settled verdict and what a judgment comes to.
// It holds the rules for the entry action, for the end of a judge run and for a verdict being settled.
// Each rule answers the next read to make or the ending to act on, and does no I/O.

package shedadapters

import "github.com/Knatte18/loomyard/internal/shuttleengine"

// entryFacts is what has been read over a settled verdict.
// Each Read flag reports whether the values below it were read.
type entryFacts struct {
	// hasSubject reports whether there is a way to read the live subject.
	hasSubject bool

	settleRead  bool
	settleFound bool
	// settleErr is the error of the settle record's read, or of its liveness read.
	settleErr error

	liveRead bool
	live     bool

	generationRead bool
	// judged reports whether a generation record with a judge subject was found.
	judged        bool
	generationErr error

	subjectRead  bool
	subjectFound bool
	subjectErr   error

	compared   bool
	unchanged  bool
	compareErr error
}

// entryStep is the next read or the ending of a call over a settled verdict.
type entryStep int

// The steps of a call over a settled verdict.
const (
	entryReadSettle entryStep = iota
	entryReadLive
	entryFailSettle
	entryReadGeneration
	entryFailGeneration
	entryReadSubject
	entryFailSubject
	entryCompareSubject
	entryFailCompare
	entryTakeClear
	entryTakeHarvest
	entryTakeReplay
	entryTakeLiveGeneration
	entryTakeChangedGeneration
)

// decideEntry returns the next read or the ending of a call over a settled verdict not re-settled on entry, in order:
// with no live subject to read, it clears;
// a live settle record starts a new generation from that record;
// a settle record that is not live replays through the round-by-round path;
// with no settle record, a generation record whose judge subject equals the live subject harvests;
// one whose judge subject differs starts a new generation from the record's judge base and judge time;
// anything else clears, including a subject read that yields none.
// A read that failed ends the call with that read's error.
func decideEntry(facts entryFacts) entryStep {
	switch {
	case !facts.hasSubject:
		return entryTakeClear
	case !facts.settleRead:
		return entryReadSettle
	case facts.settleErr != nil:
		return entryFailSettle
	case facts.settleFound && !facts.liveRead:
		return entryReadLive
	case facts.settleFound && facts.live:
		return entryTakeLiveGeneration
	case facts.settleFound:
		return entryTakeReplay
	case !facts.generationRead:
		return entryReadGeneration
	case facts.generationErr != nil:
		return entryFailGeneration
	case !facts.judged:
		return entryTakeClear
	case !facts.subjectRead:
		return entryReadSubject
	case facts.subjectErr != nil:
		return entryFailSubject
	case !facts.subjectFound:
		return entryTakeClear
	case !facts.compared:
		return entryCompareSubject
	case facts.compareErr != nil:
		return entryFailCompare
	case facts.unchanged:
		return entryTakeHarvest
	}
	return entryTakeChangedGeneration
}

// judgeEndFacts is what is known once a judge run has returned and its pass is recorded.
type judgeEndFacts struct {
	// recorded reports whether a verdict and ledger that both parse are on disk.
	recorded bool
	runErr   error
	outcome  shuttleengine.Outcome
}

// judgeEndStep is the ending of a judge run.
type judgeEndStep int

// The endings of a judge run.
const (
	judgeEndSettle judgeEndStep = iota
	judgeEndRunFailed
	judgeEndDied
	judgeEndIncomplete
	judgeEndUnparsed
)

// decideJudgeEnd returns the ending of a judge run, in order:
// a judgment that provably happened is settled, whatever the run reported;
// a failed run fails the call;
// a run that died or ended api-error judged nothing,
// so the call fails as an infrastructure failure that spends no bounce budget;
// any other outcome than done degrades as incomplete;
// a done run with no parseable verdict degrades as unparsed.
func decideJudgeEnd(facts judgeEndFacts) judgeEndStep {
	switch {
	case facts.recorded:
		return judgeEndSettle
	case facts.runErr != nil:
		return judgeEndRunFailed
	case facts.outcome == shuttleengine.OutcomeDied || facts.outcome == shuttleengine.OutcomeAPIError:
		return judgeEndDied
	case facts.outcome != shuttleengine.OutcomeDone:
		return judgeEndIncomplete
	}
	return judgeEndUnparsed
}

// settleVerdictFacts is what has been read of a verdict being settled.
// Each Read flag reports whether the values below it were read.
type settleVerdictFacts struct {
	verdict    bouncerVerdict
	round      int
	checkpoint int

	decisionRead   bool
	decisionExists bool
	decisionErr    error

	evidenceRead bool
	// evidenced reports whether a gating finding is open in this round and an earlier one.
	evidenced bool
}

// settleVerdictStep is the next read or the ending of a verdict being settled.
type settleVerdictStep int

// The steps of a verdict being settled.
const (
	settleVerdictDone settleVerdictStep = iota
	settleVerdictUnconverged
	settleVerdictReadDecision
	settleVerdictNarrowEarly
	settleVerdictReadEvidence
	settleVerdictNarrowUnevidenced
	settleVerdictUnrecognized
)

// decideSettleVerdict returns the next read or the ending of a verdict being settled.
// CONVERGED settles to Done and CONTINUE settles as a round that has not converged.
// CIRCLING is narrowed to CONTINUE and nothing else, in order:
// a round with a decision file stands as recorded;
// so does one whose decision file cannot be read, and the unconverged settlement then degrades on that file;
// otherwise it narrows below the circling checkpoint;
// from the checkpoint on it narrows unless a gating key is open in this round and an earlier one;
// a CIRCLING that stands settles as a round that has not converged.
// Every fact comes from files in the run directory, so a harvest and a later replay of the same round agree.
func decideSettleVerdict(facts settleVerdictFacts) settleVerdictStep {
	switch {
	case facts.verdict == verdictConverged:
		return settleVerdictDone
	case facts.verdict == verdictContinue:
		return settleVerdictUnconverged
	case facts.verdict != verdictCircling:
		return settleVerdictUnrecognized
	case !facts.decisionRead:
		return settleVerdictReadDecision
	case facts.decisionErr != nil || facts.decisionExists:
		return settleVerdictUnconverged
	case facts.round < facts.checkpoint:
		return settleVerdictNarrowEarly
	case !facts.evidenceRead:
		return settleVerdictReadEvidence
	case !facts.evidenced:
		return settleVerdictNarrowUnevidenced
	}
	return settleVerdictUnconverged
}
