// run.go decides how a gate call starts, ends and judges its tier runs.
// It covers whether a tier starts its tests, how a run's exit is forced and the shared build.
// It also covers the guard step's arguments and the call's small refusals.

package gatecore

import (
	"slices"
	"sort"
	"strings"
)

// FailedExit is the exit code a run takes when a cause other than its commands fails it.
const FailedExit = 1

// The outcomes a run record names.
const (
	// OutcomePassed is the outcome of a run that exited 0.
	OutcomePassed = "passed"
	// OutcomeFailed is the outcome of a run that exited non-zero.
	OutcomeFailed = "failed"
)

// TierDeclaration holds what a tier declares that decides whether its runs start their tests or reuse a pass.
type TierDeclaration struct {
	// NoCarry is set for a tier whose `carry` is false.
	NoCarry bool
	// Manual is set for a tier that runs only when a call names it.
	Manual bool
	// Billed is set for the billed tier, which runs only when named.
	Billed bool
}

// StartFacts are what decides whether a tier run starts its tests.
type StartFacts struct {
	Tier TierDeclaration
	// RunsLive is set for a call whose every run must start its tests.
	RunsLive bool
}

// StartsTests reports whether a tier run starts every test, whatever its test_cache says.
// A run that does not reuses the results the test cache keeps.
func StartsTests(facts StartFacts) bool {
	return facts.RunsLive || facts.Tier.NoCarry || facts.Tier.Manual || facts.Tier.Billed
}

// LiveFacts are what decides whether every run of a call must start its tests.
type LiveFacts struct {
	// NoCarry is set when the call asks that nothing be carried.
	NoCarry bool
	// Copies is the number of copies the call asks for.
	Copies int
	// GateKeySet is set when the call names a gate key.
	GateKeySet bool
	// KeyReuses is whether the named gate key lets its runs reuse earlier passes;
	// it matters only with a key set.
	KeyReuses bool
}

// RunsLive reports whether every run of a call, guard steps included, must start its tests.
func RunsLive(facts LiveFacts) bool {
	return facts.NoCarry || facts.Copies > 0 || (facts.GateKeySet && !facts.KeyReuses)
}

// TimeoutFacts are what decides whether a timeout bound ended a child.
type TimeoutFacts struct {
	// CallCancelled is set when the call's own context is cancelled.
	CallCancelled bool
	// CauseIsTimeout is set when the bounded context ended with the timeout bound as its cause.
	CauseIsTimeout bool
	// Exit is the child's exit code.
	Exit int
}

// TimedOut reports whether the timeout bound ended a child that exited non-zero, in a call not otherwise cancelled.
func TimedOut(facts TimeoutFacts) bool {
	return !facts.CallCancelled && facts.CauseIsTimeout && facts.Exit != 0
}

// ExitAfterSignal returns 128 plus the caught terminating signal's number, or code when signal is 0.
func ExitAfterSignal(signal, code int) int {
	if signal != 0 {
		return 128 + signal
	}
	return code
}

// PreTierExpired reports whether the work before the first tier outlived its ceiling.
// A call a terminating signal cancelled has no expiry.
func PreTierExpired(callCancelled, ceilingPassed bool) bool {
	return !callCancelled && ceilingPassed
}

// ExitFacts are the causes that can force a tier run's exit code to failure.
type ExitFacts struct {
	// Exit is the exit code of the run's commands.
	Exit int
	// TimedOut is set when the tier's timeout ended the commands.
	TimedOut bool
	// ProcessCapped is set when the guard stopped the run at its process cap.
	ProcessCapped bool
	// MemoryStopped is set when the memory guard stopped a process of the run.
	MemoryStopped bool
}

// ForcedExit returns the exit code of a run after its causes are applied.
// A timeout forces 1 whatever the commands exited with.
// The process cap and the memory guard force 1 only over a run that exited 0.
// Otherwise the commands' own code stands.
func ForcedExit(facts ExitFacts) int {
	switch {
	case facts.TimedOut:
		return FailedExit
	case facts.Exit == 0 && (facts.ProcessCapped || facts.MemoryStopped):
		return FailedExit
	}
	return facts.Exit
}

// RunOutcome returns the outcome a run record names for exit.
func RunOutcome(exit int) string {
	if exit != 0 {
		return OutcomeFailed
	}
	return OutcomePassed
}

// BuildFacts are the facts of one tier run that decide its part in the call's shared build.
type BuildFacts struct {
	// OptsIn is set when the tier declares shared_build.
	OptsIn bool
	// GuardStep and VetStep are set for the guard and vet steps of a tier, which never build.
	GuardStep, VetStep bool
	// Done is set once the build step's shell has started in this call.
	Done bool
	// Failed is set once the build failed or timed out in this call.
	Failed bool
}

// BuildPlan is a tier run's part in the shared build.
type BuildPlan struct {
	// Needed is set when the run needs the build before its command.
	Needed bool
	// Runs is set when this run starts the build, as the first needing run to do so.
	Runs bool
	// Blocked is set when a failed build stops the tier from running its command.
	Blocked bool
}

// PlanBuild returns what the shared build means for a tier run.
// A tier that does not opt in needs no build and is never blocked by one.
func PlanBuild(facts BuildFacts) BuildPlan {
	needed := facts.OptsIn && !facts.GuardStep && !facts.VetStep
	return BuildPlan{Needed: needed, Runs: needed && !facts.Done, Blocked: facts.OptsIn && facts.Failed}
}

// CallKind says how a call goes on once its gate config is loaded.
type CallKind int

// The kinds of call.
const (
	// CallRuns goes on to plan and run its tiers.
	CallRuns CallKind = iota
	// CallPlainNeedsTargets is refused: a plain git worktree runs explicit targets only.
	CallPlainNeedsTargets
	// CallKeyLintsOnly runs only the lints of its gate key, since the hub declares no tier.
	CallKeyLintsOnly
)

// CallFacts are what decides a call's kind.
type CallFacts struct {
	// PlainWorktree is set when the call runs in a plain git worktree of a hub's repository.
	PlainWorktree bool
	// Targets is the number of explicit targets the call names.
	Targets int
	// GateKeySet is set when the call names a gate key.
	GateKeySet bool
	// HubTiers is the number of tiers the hub declares.
	HubTiers int
}

// ClassifyCall returns how the call goes on.
// A plain worktree's call with no target is refused before anything else.
func ClassifyCall(facts CallFacts) CallKind {
	switch {
	case facts.PlainWorktree && facts.Targets == 0:
		return CallPlainNeedsTargets
	case facts.GateKeySet && facts.HubTiers == 0:
		return CallKeyLintsOnly
	}
	return CallRuns
}

// SlotAcquire says how a tier's wait for its gate slots ended.
type SlotAcquire int

// The ways a wait for slots ends.
const (
	// SlotHeld means the slots are held and the tier runs.
	SlotHeld SlotAcquire = iota
	// SlotCancelled means the call was cancelled, which ends it with exit 1 and no refusal of its own.
	SlotCancelled
	// SlotRefused means the acquire failed, which refuses the call.
	SlotRefused
)

// AcquireOutcome returns how a wait for slots ended;
// a cancelled call outranks a failed acquire.
func AcquireOutcome(acquireFailed, callCancelled bool) SlotAcquire {
	switch {
	case !acquireFailed:
		return SlotHeld
	case callCancelled:
		return SlotCancelled
	}
	return SlotRefused
}

// GuardStepArgs returns the package arguments and the extra words of the guard step over guards.
// guards maps a module-relative directory to the names of the guard tests it holds;
// a directory with none is left out.
// The packages are the directories in sorted order, "." for the root package and "./<dir>" for any other.
// The words are callerArgs followed by `-run ^(<names>)$` over the sorted, unique names of every directory.
func GuardStepArgs(guards map[string][]string, callerArgs []string) (packages, args []string) {
	var dirs, names []string
	for dir, dirNames := range guards {
		if len(dirNames) > 0 {
			dirs = append(dirs, dir)
			names = append(names, dirNames...)
		}
	}
	sort.Strings(dirs)
	sort.Strings(names)
	for _, dir := range dirs {
		if dir == "." {
			packages = append(packages, ".")
			continue
		}
		packages = append(packages, "./"+dir)
	}
	args = append(slices.Clone(callerArgs), "-run", "^("+strings.Join(slices.Compact(names), "|")+")$")
	return packages, args
}
