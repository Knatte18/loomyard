// placement.go decides whether one tier run of a gate call may go to the farm.

package farmcore

// Bar names why a tier run may not go to the farm.
type Bar int

// The bars, in the order RunBar checks them.
const (
	// BarNone lets the run go to the farm.
	BarNone Bar = iota
	// BarFarmOff says the hub's farm is turned off.
	BarFarmOff
	// BarNoPeer says the hub has no approved peer to send the run to.
	BarNoPeer
	// BarNoListen says this machine names no listen address.
	BarNoListen
	// BarNoFarmLanguage says the hub's scoper names no language the farm runs.
	BarNoFarmLanguage
	// BarHostLocal says the call's host is this machine.
	BarHostLocal
	// BarOverlay says the call's words hold an -overlay flag, whose file and the files it names are on this machine alone.
	BarOverlay
	// BarCheckout says the call runs on a temp checkout, whose paths its targets name and only this machine holds.
	BarCheckout
	// BarPlainWorktree says the call runs in a plain git worktree of a hub's repository.
	BarPlainWorktree
	// BarOutsideHub says the call runs outside a hub.
	BarOutsideHub
	// BarInheritedSlot says the call runs inside the slot an enclosing gate run holds.
	BarInheritedSlot
	// BarCopies says the call runs copies of its tiers.
	BarCopies
	// BarResultsFile says a tier asks for a results file of a kind a farm run cannot write or send back.
	BarResultsFile
	// BarCountedInvocations says a tier runs more than one invocation, whose outputs its counter counts apart.
	// The farm sends those outputs back as one.
	BarCountedInvocations
	// BarResultsInvocations says a tier with a results file runs more than one invocation, and one file holds one run.
	BarResultsInvocations
	// BarBuildOnly says the run is the shared build alone, since its scope selected no test.
	BarBuildOnly
	// BarMemoryCap says the tier sets a memory cap, which only this machine enforces.
	BarMemoryCap
	// BarKeptOffFarm says the tier is kept off the farm and the call does not ask for the farm itself.
	BarKeptOffFarm
)

// RunFacts are the facts about a gate call and one of its tier runs that RunBar reads.
type RunFacts struct {
	// FarmEnabled says the hub's farm is turned on.
	FarmEnabled bool
	// Peer says why the hub has no peer to send the run to, PeerChosen when it has one.
	Peer PeerBar
	// ListenSet says this machine names a listen address.
	ListenSet bool
	// FarmLanguage says the hub's scoper names a language the farm runs.
	FarmLanguage bool
	// HostLocal says the call's host, its own or its worktree's setting, is this machine.
	HostLocal bool
	// Overlay says the call's words hold an -overlay flag.
	Overlay bool
	// Checkout says the call runs on a temp checkout.
	Checkout bool
	// Plain says the call runs in a plain git worktree of a hub's repository.
	Plain bool
	// InHub says the call runs in a hub, which gives it slots of its own.
	InHub bool
	// Inherited says the call runs inside the slot an enclosing gate run holds.
	Inherited bool
	// Copies says the call runs copies of its tiers.
	Copies bool
	// ResultsFile says the tier asks for a results file of any kind.
	ResultsFile bool
	// CountsPerInvocation says the tier's counter kind counts each invocation's output apart.
	CountsPerInvocation bool
	// ResultsFileStaysLocal says the tier's counter kind reads a results file a farm run cannot write or send back.
	ResultsFileStaysLocal bool
	// OneInvocationPerResultsFile says the tier's counter kind reads a results file that holds one invocation.
	OneInvocationPerResultsFile bool
	// Invocations is the number of invocations the run has.
	Invocations int
	// BuildOnly says the run builds only, since its scope selected no test.
	BuildOnly bool
	// MemoryCap says the tier sets a memory cap.
	MemoryCap bool
	// KeptOffFarm says the tier is kept off the farm.
	KeptOffFarm bool
	// FarmAsked says the call's own host names the farm, or the call is an upkeep call that names no host.
	// Either sends a tier kept off the farm there all the same.
	FarmAsked bool
}

// RunBar returns why a tier run may not go to the farm, or BarNone when it may.
// The farm must be turned on and the hub must have a peer to send to.
// The farm must be paired and must run the hub's language.
// The call must not ask for this machine or send anything only this machine holds.
// It must take slots of its own in a hub's own worktree, with no copies.
// The tier's results must be readable from one farm run, and the run must test something under no memory cap.
// A tier kept off the farm goes only when the call itself asks for the farm.
func RunBar(facts RunFacts) Bar {
	switch {
	case !facts.FarmEnabled:
		return BarFarmOff
	case facts.Peer != PeerChosen:
		return BarNoPeer
	case !facts.ListenSet:
		return BarNoListen
	case !facts.FarmLanguage:
		return BarNoFarmLanguage
	case facts.HostLocal:
		return BarHostLocal
	case facts.Overlay:
		return BarOverlay
	case facts.Checkout:
		return BarCheckout
	case facts.Plain:
		return BarPlainWorktree
	case !facts.InHub:
		return BarOutsideHub
	case facts.Inherited:
		return BarInheritedSlot
	case facts.Copies:
		return BarCopies
	case facts.ResultsFileStaysLocal && facts.ResultsFile:
		return BarResultsFile
	case facts.CountsPerInvocation && facts.Invocations > 1:
		return BarCountedInvocations
	case facts.OneInvocationPerResultsFile && facts.ResultsFile && facts.Invocations > 1:
		return BarResultsInvocations
	case facts.BuildOnly:
		return BarBuildOnly
	case facts.MemoryCap:
		return BarMemoryCap
	case facts.KeptOffFarm && !facts.FarmAsked:
		return BarKeptOffFarm
	}
	return BarNone
}
