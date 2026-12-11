// detach.go decides how the front of a capped `lym gate test` call chooses, waits and answers.
// Its functions turn the facts a front read into a result the front acts on.

package gatecore

import (
	"fmt"
	"strings"
	"time"
)

// The states a detached run's phase names.
const (
	// PhaseStarting is the state of a run whose runner has not reached a tier.
	PhaseStarting = "starting"
	// PhaseSlots is the state of a run waiting for gate slots.
	PhaseSlots = "slots"
	// PhaseRunning is the state of a run whose tier or card line runs.
	PhaseRunning = "running"
	// PhaseFixing is the state of a run waiting on a cold fixer.
	PhaseFixing = "fixing"
)

// VerbCardVerify is the verb of a detached run that runs one plan card's `**Verify:**` line.
const VerbCardVerify = "card-verify"

// RestartFlag is the flag, without its dashes, by which a capped call abandons its key's run over a changed tree.
// The call then starts a fresh run over the current tree.
const RestartFlag = "restart"

// CapEntryFacts are what a call shows before any directory is read.
type CapEntryFacts struct {
	// FlagShapeRefused is whether the call's flags are malformed, which the in-process run refuses.
	FlagShapeRefused bool
	// TmuxTierWithoutPackage is whether a run agent's call of the tmux tier names no package.
	TmuxTierWithoutPackage bool
	// DirUnresolved is whether the working directory or the call's directory could not be resolved.
	DirUnresolved bool
	// Wait is whether the call gave `--wait`.
	Wait bool
	// HasStrand is whether the call runs under a strand name.
	HasStrand bool
}

// MayCap reports whether a call can be capped at all, before its directory's worktree is read.
// A call that waits or runs under no strand is never capped.
// Nor is a call with malformed flags, a tmux tier that names no package, or a directory that does not resolve.
func MayCap(facts CapEntryFacts) bool {
	return !facts.FlagShapeRefused && !facts.TmuxTierWithoutPackage && !facts.DirUnresolved && !facts.Wait && facts.HasStrand
}

// CapBar names why a call is not capped after its directory was read, or CapBarNone when no rule bars it.
type CapBar int

// The reasons a call's placement bars the cap.
const (
	// CapBarNone is no bar.
	CapBarNone CapBar = iota
	// CapBarHubUnresolved is a directory whose hub could not be resolved.
	CapBarHubUnresolved
	// CapBarWorktreeUnresolved is a directory outside every hub that is in no resolvable worktree.
	CapBarWorktreeUnresolved
	// CapBarInheritedSlot is a call that runs inside a slot an enclosing gate run holds.
	CapBarInheritedSlot
)

// PlacementFacts are what a front read of where its call's directory lies.
type PlacementFacts struct {
	// HubUnresolved is whether resolving the directory's hub failed.
	HubUnresolved bool
	// InHub is whether the directory is in a hub.
	InHub bool
	// WorktreeUnresolved is whether a directory outside every hub is in no resolvable worktree.
	WorktreeUnresolved bool
	// PlainOfHub is whether a directory outside every hub is in a plain worktree of a hub's repository.
	PlainOfHub bool
	// InheritedSlot is whether the call's environment names a held slot of the hub's pool.
	// It is true only when the holder is the call's own process or an ancestor of it.
	InheritedSlot bool
}

// Placement is where a capped call runs: in a hub, in a plain worktree of a hub's repository, or outside every hub.
type Placement struct {
	// Bar is the rule that bars the cap, CapBarNone for a call that may go on.
	Bar CapBar
	// InHub is whether the call runs under a hub's slots, config and run records.
	InHub bool
	// PlainWorktree is whether the call's directory is a plain worktree of a hub's repository.
	PlainWorktree bool
}

// PlaceCall decides where a call runs and whether that placement bars the cap.
// A plain worktree of a hub's repository runs under that hub, so it counts as in a hub.
func PlaceCall(facts PlacementFacts) Placement {
	if facts.HubUnresolved {
		return Placement{Bar: CapBarHubUnresolved}
	}
	placement := Placement{InHub: facts.InHub}
	if !facts.InHub {
		if facts.WorktreeUnresolved {
			return Placement{Bar: CapBarWorktreeUnresolved}
		}
		placement.InHub, placement.PlainWorktree = facts.PlainOfHub, facts.PlainOfHub
	}
	if placement.InHub && facts.InheritedSlot {
		placement.Bar = CapBarInheritedSlot
	}
	return placement
}

// KeepWarmFacts are what the keep-warm resolver answered for a call's strand.
type KeepWarmFacts struct {
	// Cap is how long the call waits for its run before it answers that the run goes on.
	Cap time.Duration
	// Fallback is whether the resolver fell back to its default cap.
	Fallback bool
}

// KeepWarmVerdict is whether the resolver's answer caps the call, and whether its fallback is logged.
type KeepWarmVerdict struct {
	// Capped is whether the call is capped.
	Capped bool
	// WarnFallback is whether the front logs that the resolver fell back.
	WarnFallback bool
}

// CapByKeepWarm decides whether the resolver's answer caps the call.
// A cap of zero or less leaves the call uncapped, and a fallback answer still caps and is logged once.
func CapByKeepWarm(facts KeepWarmFacts) KeepWarmVerdict {
	return KeepWarmVerdict{Capped: facts.Cap > 0, WarnFallback: facts.Fallback}
}

// LockStep is what a front does after one try of the key directory's lock.
type LockStep int

// The steps after a lock attempt.
const (
	// LockHold is a lock the front holds.
	LockHold LockStep = iota
	// LockAnswerGoing is a front that answers its run goes on, in the phase starting.
	// It does so once too little of its cap is left to wait for the lock.
	LockAnswerGoing
	// LockRetry is a front that tries the lock again after a poll period.
	LockRetry
)

// DecideLockStep decides what a front does after a lock attempt.
// A front that did not get the lock answers going once less than margin of its cap remains.
func DecideLockStep(acquired bool, remaining, margin time.Duration) LockStep {
	switch {
	case acquired:
		return LockHold
	case remaining < margin:
		return LockAnswerGoing
	}
	return LockRetry
}

// RunFacts are what a front read of its key's current run, and whether its call asks to start over.
type RunFacts struct {
	// Found is whether the key has a current run.
	Found bool
	// Joinable is whether the run can be joined:
	// its lease holds, no front printed its result, the front read the tree,
	// and the run ended without the abandoned mark over that tree, or has a live runner over any tree.
	Joinable bool
	// TreeChanged is whether HEAD's tree or the dirty paths differ from those the run started over.
	TreeChanged bool
	// Restart is whether the call gave RestartFlag.
	Restart bool
}

// RunChoice is which run a front waits on once it found the key's current run, if any.
type RunChoice int

// The runs a front may wait on.
const (
	// RunStartFresh is a key with no current run.
	RunStartFresh RunChoice = iota
	// RunJoin is a current run the front joins.
	RunJoin
	// RunJoinChangedTree is a current run the front joins although the tree changed since the run started.
	// The front's answer says its result is for the tree the run started over.
	RunJoinChangedTree
	// RunSupersede is a current run that cannot be joined, or one over a changed tree the call asks to abandon.
	// Its stray line is ended and its lease expired before a fresh run starts.
	RunSupersede
)

// ChooseRun decides which run a front waits on.
// A tree change alone never abandons a joinable run, so a caller polling after an edit keeps the run it waits on.
// Only RestartFlag supersedes a run that can be joined, and only one started over a tree that changed since,
// so a caller that polls again with RestartFlag joins the run its first call started.
func ChooseRun(facts RunFacts) RunChoice {
	switch {
	case !facts.Found:
		return RunStartFresh
	case !facts.Joinable, facts.TreeChanged && facts.Restart:
		return RunSupersede
	case facts.TreeChanged:
		return RunJoinChangedTree
	}
	return RunJoin
}

// StrayLineFacts are what a front read of a run it supersedes.
type StrayLineFacts struct {
	// RequestRead is whether the run's request could be read.
	RequestRead bool
	// Verb is the verb of the run's request.
	Verb string
	// RunnerLive is whether the run's runner is live with the start it recorded.
	RunnerLive bool
	// LineRecorded is whether the run recorded the process group of its card line.
	LineRecorded bool
}

// EndsStrayLine reports whether a front kills the process group a superseded run recorded for its card line.
// It does so only for a card-verify run whose runner is gone and which recorded a line.
// A live runner ends its own line, and a test run has none.
func EndsStrayLine(facts StrayLineFacts) bool {
	return facts.RequestRead && facts.Verb == VerbCardVerify && !facts.RunnerLive && facts.LineRecorded
}

// RegisterFacts are what a front read of where its runner's pair is.
type RegisterFacts struct {
	// InHub is whether the call runs under a hub.
	InHub bool
	// PlainWorktree is whether the call's directory is a plain worktree of a hub's repository.
	PlainWorktree bool
	// HasOriginSlug is whether the worktree has a fabric origin slug.
	HasOriginSlug bool
}

// RegistersRunner reports whether a front records its runner in the owner record of its pair.
// Only a pair registers.
// A worktree outside every hub, a plain worktree of a hub's repository and a worktree with no origin slug have none.
func RegistersRunner(facts RegisterFacts) bool {
	return facts.InHub && !facts.PlainWorktree && facts.HasOriginSlug
}

// ClaimFacts are what a front read on one poll while it waits for its runner to claim the run.
type ClaimFacts struct {
	// ProcessFile is whether the run's process file exists.
	ProcessFile bool
	// RunnerAlive is whether the runner process is alive.
	RunnerAlive bool
	// BoundPassed is whether the claim bound has passed.
	BoundPassed bool
}

// ClaimStep is what a front does after one poll of the claim.
type ClaimStep int

// The steps after a claim poll.
const (
	// ClaimWait is a poll that polls again.
	ClaimWait ClaimStep = iota
	// ClaimSeen is a run the runner claimed.
	ClaimSeen
	// ClaimGiveUp is a runner that ended unclaimed, or none that claimed by the bound.
	ClaimGiveUp
)

// DecideClaimStep decides what a front does after one poll of the claim.
func DecideClaimStep(facts ClaimFacts) ClaimStep {
	switch {
	case facts.ProcessFile:
		return ClaimSeen
	case !facts.RunnerAlive || facts.BoundPassed:
		return ClaimGiveUp
	}
	return ClaimWait
}

// AwaitFacts are what a front read once its wait for the run's exit ended.
type AwaitFacts struct {
	// Ended is whether the run's exit record appeared before the front's deadline.
	Ended bool
	// Abandoned is whether the exit record carries the abandoned mark; false when the run has not ended.
	Abandoned bool
}

// Reply is how a front answers once its wait ended.
type Reply int

// The answers a front gives.
const (
	// ReplyGoing is the answer that the run goes on.
	ReplyGoing Reply = iota
	// ReplyReplay is the replay of the run's result.
	ReplyReplay
)

// DecideReply decides how a front answers: a run still going or abandoned answers going, an ended one replays.
func DecideReply(facts AwaitFacts) Reply {
	if !facts.Ended || facts.Abandoned {
		return ReplyGoing
	}
	return ReplyReplay
}

// ReplayFacts are what a front read of the run it replays.
type ReplayFacts struct {
	// Code is the exit code the run recorded.
	Code int
	// BusyExit is the exit code that reads as a run still going.
	BusyExit int
	// CopyFailed is whether the run's output could not be copied in full.
	CopyFailed bool
	// TreeChanged is whether the tree changed since the run started.
	TreeChanged bool
}

// ReplayVerdict is how a front closes the replay of a run.
type ReplayVerdict struct {
	// Exit is the call's exit code.
	Exit int
	// BusyLine is whether the front prints the line saying the run's own 75 was no busy hub.
	BusyLine bool
	// TreeChangedLine is whether the front prints the line saying the result is for the tree the run started over.
	TreeChangedLine bool
	// MarkDelivered is whether the front marks the run delivered, so no later call joins it.
	MarkDelivered bool
}

// DecideReplay decides the exit code of a replay, its lines, and whether the run is marked delivered.
// A recorded busy code is a test's own code, so the replay exits 1 for it with a line saying so.
// A run started over a tree that changed since gets a line saying the result is for that tree.
// A run whose output was not copied in full stays undelivered, so the next call over the same tree joins it again.
func DecideReplay(facts ReplayFacts) ReplayVerdict {
	verdict := ReplayVerdict{Exit: facts.Code, TreeChangedLine: facts.TreeChanged, MarkDelivered: !facts.CopyFailed}
	if facts.Code == facts.BusyExit {
		verdict.Exit, verdict.BusyLine = 1, true
	}
	return verdict
}

// Holder is one holder of a gate slot, as a going answer names it.
type Holder struct {
	// Worktree is the worktree that holds the slot.
	Worktree string
	// Site is the place in the code that took the slot.
	Site string
	// Tier is the tier the holder runs, empty for none.
	Tier string
}

// GoingFacts are what a front read to answer that its run goes on.
type GoingFacts struct {
	// VerbName is the full command name, such as `gate test`.
	VerbName string
	// State is the run's phase state, `starting` when the run wrote none.
	State string
	// Tier is the tier the phase is for, empty for none.
	Tier string
	// Line is the card line the phase is for, empty for a tier run.
	Line string
	// Farm is the farm machine whose slots the phase waits for, empty for this machine's.
	Farm string
	// Waited is how long the call waited.
	Waited time.Duration
	// HasPool is whether the call runs under a hub's slot pool.
	HasPool bool
	// Holders are the pool's holders, read when the phase waits for this machine's slots.
	Holders []Holder
	// TreeChanged is whether the tree changed since the run started.
	TreeChanged bool
	// BusyExit is the exit code of an answer that the run goes on.
	BusyExit int
}

// GoingKind is which of its three forms a going answer takes.
type GoingKind int

// The forms of a going answer.
const (
	// GoingPlain is an answer with the phase alone.
	GoingPlain GoingKind = iota
	// GoingOnFarm is an answer for a run waiting for a farm's slots.
	GoingOnFarm
	// GoingOnSlots is an answer for a run waiting for this machine's slots, naming the holders.
	GoingOnSlots
)

// Going is the answer of a front whose run goes on.
type Going struct {
	// Kind is the form of the answer.
	Kind GoingKind
	// Phase is the phase text, such as `running tier0`.
	Phase string
	// Message tells the caller what is going on and to run the same command again.
	Message string
	// Farm is the farm machine a GoingOnFarm answer names.
	Farm string
	// Holders are the holders a GoingOnSlots answer names, empty and not nil when none holds a slot.
	Holders []Holder
	// TreeChanged is whether the answer says the tree changed since the run started.
	TreeChanged bool
	// Exit is the exit code of the call.
	Exit int
}

// PhaseText names a phase as its state followed by the tier and the line it is for, such as `running tier0`.
func PhaseText(state, tier, line string) string {
	var words []string
	for _, word := range []string{state, tier, line} {
		if word != "" {
			words = append(words, word)
		}
	}
	return strings.Join(words, " ")
}

// DecideGoing decides what a front answers when its run goes on.
// A run waiting for a farm's slots names that farm and no holder of this machine's.
// A run waiting for this machine's slots under a pool names each holder.
// A run started over a tree that changed since says its result will be for that tree, and that RestartFlag starts over.
// Every message ends by telling the caller to run the same command again in a turn that does nothing else.
func DecideGoing(facts GoingFacts) Going {
	phase := PhaseText(facts.State, facts.Tier, facts.Line)
	going := Going{
		Kind:    GoingPlain,
		Phase:   phase,
		Message: fmt.Sprintf("%s: the run is still going after %s (%s)", facts.VerbName, facts.Waited, phase),
		Exit:    facts.BusyExit,
	}
	switch {
	case facts.State == PhaseSlots && facts.Farm != "":
		going.Kind, going.Farm = GoingOnFarm, facts.Farm
		going.Message = fmt.Sprintf("%s: the run still waits for slots on the farm on %s after %s", facts.VerbName, facts.Farm, facts.Waited)
	case facts.State == PhaseSlots && facts.HasPool:
		described := make([]string, 0, len(facts.Holders))
		for _, holder := range facts.Holders {
			described = append(described, fmt.Sprintf("%s (%s)", holder.Worktree, holder.Site))
		}
		going.Kind = GoingOnSlots
		going.Holders = append(make([]Holder, 0, len(facts.Holders)), facts.Holders...)
		going.Message = fmt.Sprintf("%s: no gate slot is free yet after %s; held by %s", facts.VerbName, facts.Waited, strings.Join(described, ", "))
	}
	if facts.TreeChanged {
		going.TreeChanged = true
		going.Message += "; the tree changed since the run started, so its result will be for the tree it started over," +
			" and the same command with --" + RestartFlag + " abandons it and starts over the current tree"
	}
	going.Message += "; run the same command again in a turn that does nothing else, so the prompt cache stays warm between calls"
	return going
}
