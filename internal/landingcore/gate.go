// gate.go holds the choices a landing gate makes over the result of its verify.
// They are its reruns, the reason a result gives and whether a change may run a narrowed gate.

package landingcore

import (
	"fmt"
)

// GateStatus is how a verify ended.
type GateStatus int

// The statuses of a verify.
const (
	// GateStatusUnknown is a status no rule knows.
	GateStatusUnknown GateStatus = iota
	// GatePassed is a command that ran and passed.
	GatePassed
	// GateSkipped is a tree already recorded as passed.
	GateSkipped
	// GateDirty is a tree with uncommitted paths.
	GateDirty
	// GateFailed is a command that ran and failed.
	GateFailed
)

// RerunStage names how far the gate's reruns have come, and so which facts have been read.
type RerunStage int

// The stages of a gate's reruns.
const (
	// StageFirstRun is the call's first run.
	StageFirstRun RerunStage = iota
	// StageFailedRun is the run to be judged, before its log is read.
	StageFailedRun
	// StageLogRead is that run with the kinds of its failed runs read.
	StageLogRead
	// StageTestsNamed is that run with the call of its failed tests rendered or refused.
	StageTestsNamed
	// StageRerunEnded is the run of the failed tests alone.
	StageRerunEnded
	// StageProbeBuild is a failed run whose failed tests may be probed alone later.
	StageProbeBuild
	// StageProbeRan is a probe of failed tests.
	StageProbeRan
	// StageProbeRead is that probe with its failed tests read.
	StageProbeRead
)

// GateRead is a read a verdict needs before it can be told.
type GateRead int

// The reads of a verdict.
const (
	// GateReadNone needs no read.
	GateReadNone GateRead = iota
	// GateReadLog is the failing tier or build the verify's log names.
	GateReadLog
	// GateReadTiers is the highest tier of the gate key.
	GateReadTiers
	// GateReadWatchdog is the CPU watchdog clause of the verify's log.
	GateReadWatchdog
)

// GateResultFacts is what has been read of one gate result.
// A field a stage or a status does not ask for is left at its zero value.
type GateResultFacts struct {
	// Stage is how far the reruns have come.
	Stage RerunStage
	// Head is set for the gate over the commits made while a review waits, which has its own reasons.
	Head bool

	Status     GateStatus
	StatusName string
	TimedOut   bool
	// BuildTimeout is set for a timeout of the gate's build.
	BuildTimeout bool
	// Unjudged is set for a result that judged no code.
	Unjudged bool
	// BudgetOnly is set for a result whose only failures are test packages over a budget.
	BudgetOnly bool
	// CarriesBudget is set when the first run had budget findings beside its other failures.
	CarriesBudget bool
	ExitCode      int
	ConfigRefused bool
	PrebuiltLost  bool

	// FlakyPassWired is set when a flaky pass has somewhere to be recorded.
	FlakyPassWired bool
	HasLog         bool
	// TierRunsOnly is set when the log's report lists tier and guard runs alone.
	TierRunsOnly bool
	// TestsNamed is set when the failed tests can run alone.
	TestsNamed bool
	// WholePackage is set when a failed package is to run whole.
	WholePackage bool
	// ProbedNamed is set when a failed probe's report names a probed test.
	ProbedNamed bool
	// FirstRunMissed is set when the first run failed a test the probe does not run.
	FirstRunMissed     bool
	FirstRunOverBudget bool

	LogRead    bool
	TierFound  bool
	Build      bool
	FailedTier int
	TiersRead  bool
	// TiersListed is set when the gate key's read named at least one tier.
	TiersListed bool
	// TopTier is the highest of those tiers.
	TopTier      int
	WatchdogRead bool
	Watchdog     string

	// DirtyReason is the reason of a dirty tree.
	DirtyReason string
	// What names the gate in its messages.
	What           string
	Producer       string
	ParentBranch   string
	Detail         string
	Log            string
	UnjudgedStop   string
	UnjudgedAdvice string
	BudgetStop     string
	BudgetAdvice   string
	// HaltPrefix opens the reason of a halt.
	HaltPrefix string
	// ResumeStep sends the run to the gate's row and resumes it.
	ResumeStep      string
	BuildTimeoutKey string
	TierTimeoutKey  string
}

// Rerun is what a gate does about a result before it judges it.
type Rerun int

// The answers of RerunChoice.
const (
	// RerunNone judges the result in hand.
	RerunNone Rerun = iota
	// RerunWhole runs the same call once more.
	RerunWhole
	// RerunReadLog reads the failed run's log.
	RerunReadLog
	// RerunNameTests renders the call of the failed tests alone.
	RerunNameTests
	// RerunFailedTests runs that call.
	RerunFailedTests
	// RerunFlaky judges the passing rerun, the first failures being flaky.
	RerunFlaky
	// RerunFlakyBudget judges the first run's budget findings alone, its other failures being flaky.
	RerunFlakyBudget
	// RerunProbe probes the failed tests, whose pass does not stand for a pass of the gate.
	RerunProbe
	// RerunProbeCovers probes the failed tests, whose pass stands for a pass of the gate.
	RerunProbeCovers
	// RerunRepeated is a probe that failed again.
	RerunRepeated
)

// RerunChoice answers what a gate does about a result at its stage.
// A run that judged no code for a refused config or a lost binary runs once more.
// A failure of test runs has its failed tests run once more when a flaky pass can be recorded.
// A probe repeats a failure only on a judged failed run that names a probed test.
func RerunChoice(f GateResultFacts) Rerun {
	failed := f.Status == GateFailed
	judged := failed && !f.TimedOut && !f.Unjudged && !f.BudgetOnly
	switch f.Stage {
	case StageFirstRun:
		if failed && (f.ConfigRefused || f.PrebuiltLost) {
			return RerunWhole
		}
	case StageFailedRun:
		if f.FlakyPassWired && judged && f.ExitCode >= 0 && f.HasLog {
			return RerunReadLog
		}
	case StageLogRead:
		if f.TierRunsOnly {
			return RerunNameTests
		}
	case StageTestsNamed:
		if f.TestsNamed {
			return RerunFailedTests
		}
	case StageRerunEnded:
		switch {
		case f.Status != GatePassed && f.Status != GateSkipped:
		case f.CarriesBudget:
			return RerunFlakyBudget
		default:
			return RerunFlaky
		}
	case StageProbeBuild:
		switch {
		case !f.TestsNamed || f.WholePackage:
		case f.FirstRunMissed || f.FirstRunOverBudget:
			return RerunProbe
		default:
			return RerunProbeCovers
		}
	case StageProbeRan:
		if judged && f.ExitCode > 0 {
			return RerunReadLog
		}
	case StageProbeRead:
		if f.TestsNamed && f.ProbedNamed {
			return RerunRepeated
		}
	}
	return RerunNone
}

// GateVerdict is what a gate result means for the row.
// The zero value lets the row proceed.
type GateVerdict struct {
	// Reason is why the row is stopped, with its way forward.
	Reason string
	// Error is the fault of a result no rule knows.
	Error string
	// Halting is set for a failed result no fixer can mend.
	Halting bool
	// Need is the read that is due before the reason can be told.
	Need GateRead
}

// JudgeGate answers what a gate result means for the row.
func JudgeGate(f GateResultFacts) GateVerdict {
	switch f.Status {
	case GatePassed, GateSkipped:
		return GateVerdict{}
	case GateDirty:
		return GateVerdict{Reason: f.DirtyReason}
	case GateFailed:
	default:
		return GateVerdict{Error: fmt.Sprintf("landingshed: %s: unknown %s status %q", f.Producer, f.What, f.StatusName)}
	}
	var verdict GateVerdict
	if f.Head {
		verdict = judgeHeadFailure(f)
	} else {
		verdict = judgeMergeFailure(f)
	}
	verdict.Halting = f.Unjudged || f.BudgetOnly
	return verdict
}

// judgeMergeFailure is the verdict of a failed gate over a merged tree.
func judgeMergeFailure(f GateResultFacts) GateVerdict {
	var reason string
	switch {
	case f.TimedOut && f.BuildTimeout:
		reason = fmt.Sprintf("%s timed out after merging parent branch %q: %s; output: %s; fix the hanging build, such as a stalled restore or compile, on the task branch, or, for a build that is slow but healthy, rewrite the build whole from the prime with `lym config gate --set 'build={...}'`, carrying every key of the build and the raised %s, since a dotted key under the build writes an entry the loader refuses; a session that is not the prime reports status: FAILED and the orch runs it; then resume", f.What, f.ParentBranch, f.Detail, f.Log, f.BuildTimeoutKey)
	case f.TimedOut:
		reason = fmt.Sprintf("%s timed out after merging parent branch %q: %s; output: %s; fix the hanging test on the task branch, or, for a tier that is slow but healthy, rewrite the tier whole from the prime with `lym config gate --set 'tiers.tier<N>={...}'`, carrying every key of the tier and the raised %s, since a dotted key under the tier writes an entry the loader refuses; a session that is not the prime reports status: FAILED and the orch runs it; then resume", f.What, f.ParentBranch, f.Detail, f.Log, f.TierTimeoutKey)
	case f.ExitCode < 0:
		reason = fmt.Sprintf("%s could not start after merging parent branch %q: %s; output: %s", f.What, f.ParentBranch, f.Detail, f.Log)
	case f.Unjudged:
		reason = fmt.Sprintf("%s%s's %s after merging parent branch %q (%s), so no test judged the code and no fixer runs; output: %s; way forward: `lym loom resume`, which runs the gate again, and %s", f.HaltPrefix, f.What, f.UnjudgedStop, f.ParentBranch, f.Detail, f.Log, f.UnjudgedAdvice)
	case f.BudgetOnly:
		reason = fmt.Sprintf("%s%s's %s, after merging parent branch %q, so no rerun or fixer runs; output: %s; way forward: %s", f.HaltPrefix, f.What, f.BudgetStop, f.ParentBranch, f.Log, f.BudgetAdvice)
	case !f.WatchdogRead:
		return GateVerdict{Need: GateReadWatchdog}
	default:
		reason = fmt.Sprintf("%s failed after merging parent branch %q (exit code %d); output: %s%s; fix forward on the task branch, then resume", f.What, f.ParentBranch, f.ExitCode, f.Log, f.Watchdog)
	}
	return GateVerdict{Reason: reason}
}

// judgeHeadFailure is the verdict of a failed gate over the commits made while a review waits.
func judgeHeadFailure(f GateResultFacts) GateVerdict {
	var reason string
	switch {
	case f.TimedOut:
		reason = fmt.Sprintf("the pr-review gate timed out: %s; output: %s; fix the hanging test or build in a new commit", f.Detail, f.Log)
	case f.Unjudged:
		reason = fmt.Sprintf("%sthe pr-review gate's %s (%s), so no test judged the head and no change to the code mends it; output: %s; way forward: `lym loom resume`, which runs the gate again, and %s", f.HaltPrefix, f.UnjudgedStop, f.Detail, f.Log, f.UnjudgedAdvice)
	case f.BudgetOnly:
		reason = fmt.Sprintf("%sthe pr-review gate's %s, so no fixer gets it; output: %s; way forward: %s", f.HaltPrefix, f.BudgetStop, f.Log, f.BudgetAdvice)
	case f.ExitCode < 0:
		reason = fmt.Sprintf("the pr-review gate could not start: %s; output: %s", f.Detail, f.Log)
	case !f.LogRead:
		return GateVerdict{Need: GateReadLog}
	case f.TierFound && f.Build:
		reason = fmt.Sprintf("the pr-review gate build failed; output: %s; fix it in a new commit", f.Log)
	case f.TierFound:
		reason = headTierReason(f.FailedTier, f.Log)
	case !f.TiersRead:
		return GateVerdict{Need: GateReadTiers}
	case f.TiersListed:
		reason = headTierReason(f.TopTier, f.Log)
	default:
		reason = fmt.Sprintf("the pr-review gate failed; output: %s; fix it in a new commit", f.Log)
	}
	return GateVerdict{Reason: reason}
}

// headTierReason names the tier a gate over a head failed at.
func headTierReason(tier int, log string) string {
	return fmt.Sprintf("the pr-review gate failed at tier %d; output: %s; fix it in a new commit", tier, log)
}

// NarrowingFacts is what has been read against running a narrowed gate.
// The zero value holds nothing against it, so a caller asks again after each read.
type NarrowingFacts struct {
	// Beam is set for a landing of a beam on its parent.
	Beam bool
	// NoMergeBase is set when no merge base was read before the merge-in.
	NoMergeBase bool
	// Unwired is set when the change or the answer on it cannot be read.
	Unwired bool
	// KeyNotWhole is set when the gate key's scope is not all.
	KeyNotWhole bool
	// ReadFailed is set when a read of the change or of the answer on it failed.
	ReadFailed bool
	// Untrusted is set when the change is not trusted to a narrowed gate.
	Untrusted bool
}

// NarrowingTrusted reports whether nothing read so far rules out a narrowed gate.
func NarrowingTrusted(f NarrowingFacts) bool {
	return !f.Beam && !f.NoMergeBase && !f.Unwired && !f.KeyNotWhole && !f.ReadFailed && !f.Untrusted
}
