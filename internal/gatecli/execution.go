// execution.go declares the state one `lym gate test` call keeps over its tier runs once they are planned.

package gatecli

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/lymnet/farmcore"
)

// execution holds the state of one call's tier runs after planning.
// It records where slots come from, the environment the tiers get, and where their records go.
type execution struct {
	ctx      context.Context
	out      io.Writer
	request  testRequest
	cfg      gateslot.Config
	location *lymcwd.Location
	// inHub is whether the call runs inside a hub.
	inHub bool
	// plain is whether the call runs in a plain git worktree of a hub's repository, made outside the hub.
	plain bool
	// paired is whether the hub holds a farm token.
	paired bool
	// peer is the peer the call's farm paths go to, chosen once at the call's start.
	// The zero choice counts as chosen, so a call that resolved none is barred by no peer.
	peer farmcore.PeerChoice
	// keptOff are the entries of this machine's peer record that keep a language row, or every row, off it, empty for none.
	// A run whose tier is of such a row waits for a peer when it may leave this machine, and never runs here.
	keptOff []string
	// faultedMachine is the farm machine that gave the attempt a rerun repeats no standing result, empty outside a rerun.
	// It takes that rerun only while no other peer can.
	faultedMachine string
	// waitedForPeers is how long the runs of a finalize call that prefers the farm have waited for peers in all.
	// It includes their waits on a farm that held new runs back.
	waitedForPeers time.Duration
	// passedOver holds the refusing peers the call has named as passed over, each with the cause it named.
	passedOver map[string]string
	// startListener starts the hub's farm listener again once a drain has ended; nil means the default start.
	startListener func(location *lymcwd.Location) error
	// reportLag is how long a failed lease request waits for its farm's queue report to show a refusal.
	// 0 means the default bound.
	reportLag time.Duration
	// pool is the hub's slot pool; nil outside a hub, where the tiers run unslotted.
	pool *gateslot.Pool
	// inherited is whether an enclosing gate run's slot is held, so no tier acquires one.
	inherited bool
	// placeOn is where the call's tier runs go: auto, local, farm or farm-first.
	// It is empty, read as auto, unless the call runs in the hub's own worktree with the farm on.
	placeOn string
	// env is the environment the call's commands start from outside a tent.
	env []string
	// tentEnv is the environment they start from in one, nil for a call without a tent.
	tentEnv []string
	// accounts keeps the provider accounts of the worktree's sessions; nil outside a hub's own worktree.
	accounts  shuttleengine.AccountKeeper
	runLogDir string
	// recordReader reads the run records of runLogDir for the whole call.
	recordReader gateslot.RunRecordReader
	// retained holds the history of each tier whose older run records the call has read, by tier key, under retainedMu.
	retainedMu sync.Mutex
	retained   map[string]gateslot.RunHistory
	slug       string
	// priority is the rank every tier of the call waits for its slots with.
	priority gateslot.Priority
	tierList []int
	// guards maps tier to directory to guard names, which the plan's guard runs are built over.
	guards map[int]map[string][]string
	// green is the green record the call uses; nil when the worktree is dirty or it cannot apply, so every tier runs.
	green *greenRun
	// uncommitted is whether the worktree was read and held uncommitted changes when the call started.
	uncommitted bool
	// builds holds how each build step whose shell started ended, so only the first opted-in tier that starts one runs it.
	// Later tiers that opt into a step that failed run no command.
	builds map[gateslot.BuildID]buildOutcome
	// shortBuilds holds the shortage of temporary space of each failed build step that a tier run reported.
	shortBuilds map[gateslot.BuildID][]gateslot.Unjudged
	// shared guards builds and shortBuilds while the call's runs go in two lanes; nil while they go in turn.
	shared *laneMutex
	// callID identifies this call; every record the call writes carries it.
	callID string
	// failed holds the call's failed runs in plan order, its lint steps last, for the failure report.
	failed []failedRun
	// slotClock reads the times that bound a tier's wait for its slots; nil reads time.Now.
	slotClock func() time.Time
	// choiceClock reads the moment a weighing of the two machines counts the expected waits from; nil reads time.Now.
	// A farm's hold is timed by the same clock.
	choiceClock func() time.Time
	// buildClock starts the clock that one run of the build is timed out by.
	// elapsed reads the time passed since the start, and after waits as time.After does.
	// Nil starts the monotonic clock.
	buildClock func() (elapsed func() time.Duration, after func(time.Duration) <-chan time.Time)
	// executor runs each attempt of a tier run inside its slots; nil runs it locally.
	executor executor
	// farmLeaser asks for farm slots; nil asks the hub's farm listener.
	farmLeaser farmLeaser
	// peerLeasers asks for the slots of the live peer each key names; a peer it does not name asks the hub's farm listener.
	peerLeasers map[string]farmLeaser
	// choicePeriod is how often a run that waits for slots weighs the two machines and reads a redialing farm;
	// 0 means the default interval.
	choicePeriod time.Duration
	// startReported is set when a farm run that ran nothing has told the observer the tier run started.
	// The run of it on local slots then reports no second start.
	startReported bool
	// listUntracked lists the untracked files a local attempt is checked against; nil means the default listing.
	listUntracked func(root string) (map[string]bool, error)
	// budget is the call's package time budget.
	budget budgetPolicy
	// ratchet is the call's cost ratchet.
	ratchet ratchetPolicy
	// measured are the costs of the packages that passed in a finalize call's runs, kept once the call's runs have ended.
	measured []gateslot.Measurement
	// touched holds the directories of the packages the change under test touches, once a budget check read them.
	touched map[string]bool
	// touchedTests holds those of touched that hold a test or fixture file the change touches, read with touched.
	touchedTests map[string]bool
	// commitsLacked maps each landing commit read for a cost finding to whether the branch lacks it.
	// A commit the parent branch does not hold maps to false.
	commitsLacked map[string]bool
	// host is this machine's name, once a budget check read it.
	host string
	// placement is how the tier run under way was placed, which its records keep; nil outside a placed run.
	placement *gateslot.PlacementRecord
	// builtHere is whether the tier run under way ran its build step on this machine.
	builtHere bool
	// tempSpace watches the space of the call's temporary files; nil watches none.
	tempSpace *tempSpaceWatch
	// farmReads holds what the call has read of the worktree for the farm, by the farm language of a tier.
	farmReads farmReads
	// throttleWarning guards the one warning of a farm machine's throttle that cannot be read.
	throttleWarning sync.Once
}

// slotNow returns the moment a tier's wait for its slots is timed by.
func (e *execution) slotNow() time.Time {
	if e.slotClock != nil {
		return e.slotClock()
	}
	return time.Now()
}

// choiceNow returns the moment a weighing of the two machines counts the expected waits from.
// A farm's hold is timed by it too.
func (e *execution) choiceNow() time.Time {
	if e.choiceClock != nil {
		return e.choiceClock()
	}
	return time.Now()
}

// printReport writes the failure report of the call's failed runs to stderr, and nothing when no run failed.
// The report names the files the change touches.
func (e *execution) printReport(inHub bool) {
	if len(e.failed) == 0 {
		return
	}
	printFailureReport(e.request.stderr, e.failed, touchedFiles(e.ctx, e.location, e.request.root, inHub))
}
