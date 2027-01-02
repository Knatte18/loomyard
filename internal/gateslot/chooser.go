// chooser.go picks the machine a tier run waits on for its slots, this machine's pool or the farm's.
// It estimates each machine's expected finish from the run records and that machine's queue.

package gateslot

import (
	"cmp"
	"slices"
	"time"

	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmwire"
)

// Machine is a machine a tier run may wait on for its slots.
type Machine int

const (
	// MachineNone is the zero value: the run waits on no machine yet.
	MachineNone Machine = iota
	// MachineLocal is the calling machine's slot pool.
	MachineLocal
	// MachineFarm is the farm's slots.
	MachineFarm
)

const (
	// historyRuns is how many of a host's latest runs to a verdict the expected run time is the median of.
	historyRuns = 20
	// historyMinRuns is how many runs of the tier and gate key a host needs before their median stands alone.
	historyMinRuns = 3
	// HistoryMaxAge is how long before the weighing a run may have started and still count toward the weighed run's run time.
	// An older run may predate a change to its host's setup, such as the farm's slots or parallel.
	// A figure from such runs that makes a host look slower lasts while no run goes there to refresh it.
	HistoryMaxAge = 24 * time.Hour
	// overrunRuns is how many of this machine's latest weighed runs its overrun is the median of.
	overrunRuns = 5
	// overrunMaxAge is how long before the weighing a run may have started and still tell the load this machine carries.
	overrunMaxAge = time.Hour
)

// Placement is what ChooseMachine weighs for one tier run.
type Placement struct {
	// Now is the moment the expected waits count from.
	Now time.Time
	// Tier is the run's tier key, such as tier0.
	Tier string
	// GateKey is the gate key of the call, empty for a call with none.
	GateKey string
	// Slots is how many slots the run asks for; 0 asks for every slot.
	Slots int
	// Priority is the rank the run waits with.
	Priority Priority
	// PID is the calling process, whose own queue tickets never count as ahead of it.
	PID int
	// Worktree is the caller's worktree; its own request in the farm's queue never counts as ahead of it.
	Worktree string
	// History is what the run records the caller's machine wrote within HistoryMaxAge tell.
	History PlacementHistory
	// Retained returns the history of tier, a key such as tier0, from records older than those of History too;
	// nil stands for none.
	// It is called, at every weighing, only for a holder or waiter whose tier History gives no run time.
	Retained func(tier string) RunHistory
	// Host is the caller's machine name, which a record that names no host reads as.
	Host string
	// Local is this machine's pool as it stands now.
	Local LocalQueue
	// Farms are the candidate peers' farm queues as their last reports gave them, in the order of their machine names.
	// It is empty when no peer is a candidate for the run.
	Farms []FarmQueue
	// Waiting is the machine the run already waits on, MachineNone before it waits anywhere.
	Waiting Machine
	// WaitingPeer is the peer whose farm the run already waits on, read only when Waiting is MachineFarm.
	WaitingPeer string
	// Pinned is the machine the caller pins the run to, MachineNone to wait where it is expected to finish first.
	Pinned Machine
	// FarmFirst sends the run to the first peer with free slots for it, with no weighing.
	// With none free, the run waits here only when it is expected to finish here before a peer's slots come free.
	FarmFirst bool
	// LocalBarred says this machine is no candidate, as for a language row it keeps off itself.
	LocalBarred bool
}

// LocalQueue is the state of this machine's pool.
type LocalQueue struct {
	// Slots is the pool's slot count.
	Slots int
	// Holders are the records of the held slots, each with its slot number.
	Holders []Holder
	// Waiters are the waiters whose queue tickets are held.
	Waiters []Waiter
}

// FarmQueue is the state of one peer's farm slots.
type FarmQueue struct {
	// Peer is the peer's name in this machine's peer record.
	Peer string
	// Host is the farm's machine name, which its runs' records name.
	Host string
	// Report is the farm's last queue report.
	Report farmwire.QueueReport
}

// String returns the name of m: local, farm or none.
func (m Machine) String() string {
	switch m {
	case MachineLocal:
		return "local"
	case MachineFarm:
		return "farm"
	}
	return "none"
}

// Choice is where a tier run waits and the expected finishes the choice was made on, each counted from Placement.Now.
// The farm figures are those of the peer the run waits on, or of the one weighed against this machine.
type Choice struct {
	Machine Machine
	// Peer and FarmHost name the peer whose farm figures the choice holds, by record name and machine name.
	Peer        string
	FarmHost    string
	LocalFinish time.Duration
	FarmFinish  time.Duration
	// LocalRunTime is the run's expected run time on this machine, scaled by LocalOverrun.
	LocalRunTime time.Duration
	// LocalOverrun is the factor this machine's run times were scaled by for its load, 0 when none scaled them.
	LocalOverrun float64
	// FarmRunTime is the run's expected run time on the farm.
	FarmRunTime time.Duration
	// LocalWait and FarmWait are the run's expected waits for slots on this machine and on the farm.
	LocalWait, FarmWait time.Duration
	// FarmFirst says a farm-first run went to the farm for its free slots, so the finishes did not decide.
	FarmFirst bool
	// WaitDecided says LocalFinish was weighed against FarmWait, as for a farm-first run of a full farm.
	WaitDecided bool
}

// PlacementRecord is how a tier run's machine was decided, as its run record keeps it for a later read.
type PlacementRecord struct {
	// Machine is the machine the run took its slots on, local or farm.
	Machine string `json:"machine"`
	// Cause is why the run did not go to the farm, empty when the weighing alone decided.
	Cause string `json:"cause,omitempty"`
	// Choice is the weighing that placed the run, nil for a run that weighed none.
	Choice *ChoiceRecord `json:"choice,omitempty"`
	// ThrottledUntil is when the throttle of the farm machine ends, for a run placed while one held; nil otherwise.
	ThrottledUntil *time.Time `json:"throttled_until,omitempty"`
}

// throttleNote returns what a tier's summary line adds after its host for placement:
// ` farm-throttled` for a run placed while its farm machine was throttled, and nothing otherwise.
func throttleNote(placement *PlacementRecord) string {
	if placement == nil || placement.ThrottledUntil == nil {
		return ""
	}
	return " farm-throttled"
}

// ChoiceRecord is one weighing of the two machines, with the figures it compared and the queues it read.
type ChoiceRecord struct {
	// Machine is the machine the weighing picked, local or farm.
	Machine string `json:"machine"`
	// Pinned says the caller pinned the run to a machine, so the finishes did not decide.
	Pinned bool `json:"pinned,omitempty"`
	// FarmFirst says the run was placed farm-first and the farm had free slots for it, so the finishes did not decide.
	FarmFirst bool `json:"farm_first,omitempty"`
	// WaitDecided says LocalFinishSec was weighed against FarmWaitSec, as for a farm-first run of a full farm.
	WaitDecided bool `json:"wait_decided,omitempty"`
	// The expected finishes, run times and waits, in seconds from the weighing.
	LocalFinishSec float64 `json:"local_finish_seconds"`
	FarmFinishSec  float64 `json:"farm_finish_seconds"`
	LocalRunSec    float64 `json:"local_run_seconds"`
	FarmRunSec     float64 `json:"farm_run_seconds"`
	LocalWaitSec   float64 `json:"local_wait_seconds"`
	FarmWaitSec    float64 `json:"farm_wait_seconds"`
	// LocalOverrun is the factor the local run time and wait were scaled by for this machine's load, 0 when none.
	// Unless it is 0, LocalRunSec divided by it is the unscaled expected run time.
	LocalOverrun float64 `json:"local_overrun,omitempty"`
	// LocalSlots is this machine's slot count, and LocalHolders and LocalWaiters are its pool's holders and queue tickets.
	LocalSlots   int          `json:"local_slots"`
	LocalHolders []QueueEntry `json:"local_holders,omitempty"`
	LocalWaiters []QueueEntry `json:"local_waiters,omitempty"`
	// Peer is the record name of the peer weighed, FarmHost its farm's machine name and FarmQueue its last queue report.
	// All three are unset when no farm was a candidate.
	Peer      string                `json:"peer,omitempty"`
	FarmHost  string                `json:"farm_host,omitempty"`
	FarmQueue *farmwire.QueueReport `json:"farm_queue,omitempty"`
	// Waiting is the machine the run already waited on, which the move margin favours; empty before it waited anywhere.
	Waiting string `json:"waiting,omitempty"`
	// Priority is the run's own rank, which decides the waiters and queued requests that count ahead of it.
	Priority int `json:"priority"`
	// LocalUnread is why this machine's pool could not be read, which leaves the figures above at zero.
	LocalUnread string `json:"local_unread,omitempty"`
}

// QueueEntry is one holder or queue ticket of this machine's pool as a weighing read it.
type QueueEntry struct {
	Tier     string `json:"tier,omitempty"`
	GateKey  string `json:"gate_key,omitempty"`
	Priority int    `json:"priority"`
	// Slots is how many slots the entry holds or asks for; 0 asks for every slot.
	Slots int `json:"slots"`
	// Since is when the holder took its slot or the waiter began to wait.
	Since time.Time `json:"since"`
	// Own says the ticket is the weighing run's own, which never counts as ahead of it; no holder is own.
	Own bool `json:"own,omitempty"`
}

// Record returns choice, a weighing of p, as a run record keeps it.
// It holds the two queues p holds, the machine the run already waits on and the run's priority.
// It marks the waiter that is the run's own.
func (p Placement) Record(choice Choice) ChoiceRecord {
	record := ChoiceRecord{
		Machine: choice.Machine.String(), Pinned: p.Pinned != MachineNone, FarmFirst: choice.FarmFirst, WaitDecided: choice.WaitDecided,
		LocalFinishSec: choice.LocalFinish.Seconds(), FarmFinishSec: choice.FarmFinish.Seconds(),
		LocalRunSec: choice.LocalRunTime.Seconds(), FarmRunSec: choice.FarmRunTime.Seconds(),
		LocalWaitSec: choice.LocalWait.Seconds(), FarmWaitSec: choice.FarmWait.Seconds(), LocalOverrun: choice.LocalOverrun,
		LocalSlots: p.Local.Slots, Priority: int(p.Priority),
	}
	if p.Waiting != MachineNone {
		record.Waiting = p.Waiting.String()
	}
	for _, holder := range p.Local.Holders {
		record.LocalHolders = append(record.LocalHolders, QueueEntry{
			Tier: holder.Tier, GateKey: holder.GateKey, Priority: int(holder.Priority), Slots: 1, Since: holder.Started,
		})
	}
	for _, waiter := range p.Local.Waiters {
		record.LocalWaiters = append(record.LocalWaiters, QueueEntry{
			Tier: waiter.Tier, GateKey: waiter.GateKey, Priority: int(waiter.Priority), Slots: waiter.Slots, Since: waiter.Started,
			Own: waiter.PID == p.PID,
		})
	}
	if i := slices.IndexFunc(p.Farms, func(farm FarmQueue) bool { return farm.Peer == choice.Peer && farm.Host == choice.FarmHost }); i >= 0 {
		report := p.Farms[i].Report
		record.Peer, record.FarmHost, record.FarmQueue = p.Farms[i].Peer, p.Farms[i].Host, &report
	}
	return record
}

// ChooseMachine returns the machine a tier run waits on: the one with the earlier expected finish, the farm on a tie.
// It weighs this machine, unless it is barred, beside every candidate peer.
// A run that already waits on one machine moves only when another's finish is earlier by at least a tenth of its own.
// A later peer takes the run from an earlier one only by the same tenth.
// So a tie inside it goes by machine name.
// A run with no farm candidate waits locally.
// A farm-first run goes to the first peer with free slots for it, whatever the finishes.
// That peer's report shows as many free slots as the run asks for, no hold,
// and no request of the run's priority or above queued ahead of it.
// While every peer is full, a farm-first run waits here only when its finish here is earlier than its slots on the farm.
// With several peers, those are the slots that come free soonest on any peer that holds no runs back.
// The same tenth decides which peer that is.
// Otherwise it waits on the farm, and the same tenth holds for a move between the two.
// Its weighing takes a farm holder past its expected end to need as long again as it has run over.
// Under a hold of the farm the finishes decide for it too.
// A run pinned to a machine waits there whatever the finishes.
// The one exception is a run pinned to the farm while no farm is a candidate, which waits locally.
//
// A machine's expected finish is its expected wait plus the run's expected run time there.
func ChooseMachine(p Placement) Choice {
	if len(p.Farms) == 0 {
		return Choice{Machine: MachineLocal}
	}
	history := p.History.runs.startedSince(p.Now.Add(-HistoryMaxAge))
	other := p.Farms[0].Host
	overrun := p.History.localOverrun(p.Now)
	localRun := history.Expected(p.Host, other, p.Tier, p.GateKey)
	localWait := p.localWait(history, other, overrun)
	runs := make([]time.Duration, len(p.Farms))
	waits := make([]time.Duration, len(p.Farms))
	finishes := make([]farmcore.Finish, len(p.Farms))
	for i, farm := range p.Farms {
		runs[i] = history.Expected(farm.Host, p.Host, p.Tier, p.GateKey)
		waits[i] = p.farmWait(farm.Report)
	}
	// A host with no run of the tier, and none of this machine's to stand in, takes the first run time another candidate has.
	// Left at zero it would weigh as a host that runs in no time and take the run from every peer listed before it.
	fallback := cmp.Or(localRun, cmp.Or(runs...))
	localRun = scaleRunTime(fallback, overrun)
	for i := range runs {
		runs[i] = cmp.Or(runs[i], fallback)
	}
	for i, farm := range p.Farms {
		finishes[i] = farmcore.Finish{
			Peer: farm.Peer, Finish: waits[i] + runs[i], SlotWait: waits[i],
			FreeSlots: p.farmHasFreeSlots(farm.Report), Held: farm.Report.Hold != "",
		}
	}
	pick := farmcore.PickMachine(farmcore.PickFacts{
		Local: !p.LocalBarred && p.Pinned != MachineFarm, LocalFinish: localWait + localRun, Peers: finishes,
		WaitingHere: p.Waiting == MachineLocal, WaitingOnPeer: p.Waiting == MachineFarm, Waiting: p.WaitingPeer,
		FarmFirst: p.FarmFirst,
	})
	chosen := slices.IndexFunc(finishes, func(finish farmcore.Finish) bool { return finish.Peer == pick.Peer })
	choice := Choice{
		Machine: MachineFarm, Peer: pick.Peer, FarmHost: p.Farms[chosen].Host,
		LocalFinish: localWait + localRun, FarmFinish: finishes[chosen].Finish,
		LocalRunTime: localRun, LocalOverrun: overrun, FarmRunTime: runs[chosen], LocalWait: localWait, FarmWait: waits[chosen],
		FarmFirst: pick.FarmFirst, WaitDecided: pick.WaitDecided,
	}
	if pick.Here || p.Pinned == MachineLocal && !p.LocalBarred {
		choice.Machine = MachineLocal
	}
	return choice
}

// farmHasFreeSlots reports whether report, a peer's queue report, shows as many free slots as the run asks for.
// A hold, or a request of the run's priority or above queued ahead of it, leaves none free.
func (p Placement) farmHasFreeSlots(report farmwire.QueueReport) bool {
	if report.Hold != "" || report.Slots == 0 {
		return false
	}
	if len(p.queuedAhead(report)) > 0 {
		return false
	}
	queue := newSlotQueue(report.Slots)
	for _, holder := range report.Holders {
		// A holder past its expected end still holds its slots, so any run time marks them busy now.
		queue.take(queueSlots(holder), time.Second)
	}
	return queue.startOf(p.Slots) == 0
}

// localWait returns how long the run is expected to wait for this machine's slots, given the runs of the last day.
// other is the farm host whose runs stand in for a tier this machine has not run.
// overrun is this machine's overrun, which scales the expected run times of holders and waiters.
func (p Placement) localWait(recent RunHistory, other string, overrun float64) time.Duration {
	runTime := func(tier, gateKey string) time.Duration {
		// No record gives a run time to an entry that is no tier run.
		if tier == "" {
			return 0
		}
		if figure := recent.Expected(p.Host, other, tier, gateKey); figure > 0 {
			return scaleRunTime(figure, overrun)
		}
		if p.Retained == nil {
			return 0
		}
		// The slots are still taken, and a run time of 0 would read them as free now.
		return scaleRunTime(p.Retained(tier).Expected(p.Host, other, tier, gateKey), overrun)
	}
	queue := newSlotQueue(p.Local.Slots)
	for _, holder := range p.Local.Holders {
		// A slot above a lowered count blocks none of the slots the run may take.
		if holder.Slot < 1 || holder.Slot > p.Local.Slots {
			continue
		}
		var remaining time.Duration
		if holder.Tier != "" {
			remaining = holder.Started.Add(runTime(holder.Tier, holder.GateKey)).Sub(p.Now)
		}
		queue.take(1, max(remaining, 0))
	}
	for _, waiter := range p.Local.Waiters {
		if waiter.PID == p.PID || waiter.Priority < p.Priority {
			continue
		}
		queue.take(waiter.Slots, runTime(waiter.Tier, waiter.GateKey))
	}
	return queue.startOf(p.Slots)
}

// weighedRun is a run to a verdict on the caller's machine whose weighing expected a local run time.
type weighedRun struct {
	start time.Time
	// ratio is how many times its unscaled expected run time the run took.
	ratio float64
}

// PlacementHistory is what the weighings of one placement read of earlier runs.
// The zero value knows no run.
type PlacementHistory struct {
	runs RunHistory
	// weighed are the caller's machine's weighed runs, in start order.
	weighed []weighedRun
}

// NewPlacementHistory returns the history records give, which are in start order.
// A record that names no host is of a run on caller, the machine that keeps the records.
func NewPlacementHistory(records []RunRecord, caller string) PlacementHistory {
	history := PlacementHistory{runs: NewRunHistory(records, caller)}
	for i := range records {
		record := &records[i]
		if record.HostOr(caller) != caller || !countsTowardRunTime(record) {
			continue
		}
		if record.Placement == nil || record.Placement.Choice == nil || record.Placement.Choice.LocalRunSec <= 0 {
			continue
		}
		choice := record.Placement.Choice
		// The weighed run time carries its own weighing's overrun.
		// A ratio to it would sink to 1 under a steady load, so the ratio is to the unscaled run time.
		unscaled := choice.LocalRunSec / cmp.Or(choice.LocalOverrun, 1)
		history.weighed = append(history.weighed, weighedRun{start: record.Start, ratio: record.WallSec / unscaled})
	}
	return history
}

// localOverrun returns this machine's overrun at now, the factor its expected run times are scaled by for its load.
// It is the median of how many times its unscaled expected run time each of this machine's latest 5 weighed runs took.
// Only runs to a verdict started within an hour before now whose weighing expected a local run time count.
// Recent runs that took their expected time or less, or none at all, give 0, which scales nothing.
func (h PlacementHistory) localOverrun(now time.Time) float64 {
	since := now.Add(-overrunMaxAge)
	var ratios []float64
	for i := len(h.weighed) - 1; i >= 0 && len(ratios) < overrunRuns; i-- {
		if run := h.weighed[i]; !run.start.Before(since) {
			ratios = append(ratios, run.ratio)
		}
	}
	if len(ratios) == 0 {
		return 0
	}
	if overrun := median(ratios); overrun > 1 {
		return overrun
	}
	return 0
}

// scaleRunTime returns runTime scaled by overrun, or runTime itself for an overrun of 0.
func scaleRunTime(runTime time.Duration, overrun float64) time.Duration {
	if overrun == 0 {
		return runTime
	}
	return time.Duration(float64(runTime) * overrun)
}

// NoSlotWait is the expected wait on a farm whose report offers no slot, longer than any queue's.
const NoSlotWait = 365 * 24 * time.Hour

// queuedAhead returns the requests of report, a peer's queue report, that count as ahead of the run.
// They are those of its priority or above, its own left out.
// A request that waits to have the farm alone, and every request before that one, count too.
// They do not for a run that holds a parent lock, nor for one whose own request already stands before that one.
// For a farm-first run that already queues there, the requests behind its own in the grant order count for nothing.
func (p Placement) queuedAhead(report farmwire.QueueReport) []farmwire.QueueHolder {
	isOwn := func(queued farmwire.QueueHolder) bool { return queued.Worktree == p.Worktree && queued.Tier == p.Tier }
	own := slices.IndexFunc(report.Queued, isOwn)
	var ahead []farmwire.QueueHolder
	// barrier is the last request that waits to have the farm alone and that the run's request stands behind.
	barrier := -1
	if p.Priority < PriorityLockHolder {
		if alone := report.Alone; waitsForAnotherPeer(report) && (own < 0 || alone.Since.Before(report.Queued[own].Since)) {
			ahead = append(ahead, farmwire.QueueHolder{Tier: alone.Tier, ExpectedSeconds: alone.ExpectedSeconds, Alone: true})
		}
		for i, queued := range report.Queued {
			if i == own {
				break
			}
			if queued.Alone {
				barrier = i
			}
		}
	}
	for i, queued := range report.Queued {
		if isOwn(queued) {
			if p.FarmFirst {
				break
			}
			continue
		}
		if i <= barrier || queued.Priority >= int(p.Priority) {
			ahead = append(ahead, queued)
		}
	}
	return ahead
}

// waitsForAnotherPeer reports whether a run of another peer than the one report was sent to waits to have the farm alone.
// The report's own requests may hold a later one.
func waitsForAnotherPeer(report farmwire.QueueReport) bool {
	return report.Alone != nil && report.Alone.Waiting &&
		!slices.ContainsFunc(report.Queued, func(queued farmwire.QueueHolder) bool {
			return queued.Alone && queued.Since.Equal(report.Alone.Since) && queued.Tier == report.Alone.Tier
		})
}

// queueSlots returns the slot count entry takes in a slotQueue.
// It is 0, every slot, for a run that has the farm alone, also when the farm's pool grew since its grant.
func queueSlots(entry farmwire.QueueHolder) int {
	if entry.Alone {
		return 0
	}
	return entry.Slots
}

// farmWait returns how long the run is expected to wait for the slots of the farm whose queue report is report.
// A holder past its expected end counts as ending now.
// For a farm-first run it counts as needing as long again as it has run over,
// so the expected wait grows until the run is better off elsewhere.
func (p Placement) farmWait(report farmwire.QueueReport) time.Duration {
	// A report of no slot means other peers hold every one, and the queue below would count it as one free slot.
	if report.Slots == 0 {
		return NoSlotWait
	}
	queue := newSlotQueue(report.Slots)
	for _, holder := range report.Holders {
		remaining := holder.Since.Add(time.Duration(holder.ExpectedSeconds) * time.Second).Sub(p.Now)
		if p.FarmFirst {
			remaining = remaining.Abs()
		}
		queue.take(queueSlots(holder), max(remaining, 0))
	}
	if report.Hold != "" {
		queue.holdUntilLastEnd()
	}
	for _, queued := range p.queuedAhead(report) {
		queue.take(queueSlots(queued), time.Duration(queued.ExpectedSeconds)*time.Second)
	}
	return queue.startOf(p.Slots)
}

// hostTier names one tier, by its key such as tier0, on one host.
type hostTier struct {
	host, tier string
}

// timedRun is what a run to a verdict tells of its tier's run time.
type timedRun struct {
	gateKey string
	start   time.Time
	wallSec float64
}

// RunHistory holds the runs that reached a verdict by host and tier, each list in start order.
// The expected run time of a tier run is read from it.
// The zero value holds none.
type RunHistory struct {
	runs map[hostTier][]timedRun
	// since is the earliest start a run may have and count; the zero time counts every run.
	since time.Time
}

// RecentRunHistory returns the history a tier run's expected run time at now is read from:
// the records that reached a verdict and started within a day before now.
// It files each under the host it names, or under caller, the machine that keeps records, when it names none.
func RecentRunHistory(records []RunRecord, caller string, now time.Time) RunHistory {
	return NewRunHistory(records, caller).startedSince(now.Add(-HistoryMaxAge))
}

// TierKey returns the key of the tier the record's run ran, such as tier0, as a holder or waiter names its tier.
func (r RunRecord) TierKey() string {
	return tierKey(r.Tier)
}

// NewRunHistory returns the history of those of records, which are in start order, that reached a verdict.
// It files each under the host it names, or under caller when it names none.
func NewRunHistory(records []RunRecord, caller string) RunHistory {
	runs := map[hostTier][]timedRun{}
	for i := range records {
		record := &records[i]
		if !countsTowardRunTime(record) {
			continue
		}
		key := hostTier{host: record.HostOr(caller), tier: record.TierKey()}
		runs[key] = append(runs[key], timedRun{gateKey: record.GateKey, start: record.Start, wallSec: record.WallSec})
	}
	return RunHistory{runs: runs}
}

// startedSince returns the history of the runs of h that started at since or later.
func (h RunHistory) startedSince(since time.Time) RunHistory {
	h.since = since
	return h
}

// countsTowardRunTime reports whether record is of a tier run that ran a command to a verdict, unabandoned.
// A build step and a carried tier count as none.
func countsTowardRunTime(record *RunRecord) bool {
	return !record.Build && !record.Carried && !record.Abandoned && record.Outcome != OutcomeNoVerdict && record.Command != ""
}

// Expected returns the expected run time of tier, a key such as tier0, under gateKey on host:
// the median wall time of host's latest 20 runs of the tier and gate key.
// A host's runs of the key count when it has at least 3 of them, host's before other's.
// Failing both, it takes the runs of the tier under every key, host's before other's.
// It is 0 when neither host ran the tier.
func (h RunHistory) Expected(host, other, tier, gateKey string) time.Duration {
	hosts := []string{host, other}
	// Both hosts' runs of the key come first: a host's runs under other keys may be far shorter than a run of this one.
	for _, name := range hosts {
		if sameKey := h.latest(name, tier, gateKey, true); len(sameKey) >= historyMinRuns {
			return medianWall(sameKey)
		}
	}
	for _, name := range hosts {
		if anyKey := h.latest(name, tier, "", false); len(anyKey) > 0 {
			return medianWall(anyKey)
		}
	}
	return 0
}

// latest returns the wall seconds of host's latest historyRuns runs of tier, of gateKey alone when byKey is set.
func (h RunHistory) latest(host, tier, gateKey string, byKey bool) []float64 {
	var walls []float64
	runs := h.runs[hostTier{host: host, tier: tier}]
	for i := len(runs) - 1; i >= 0 && len(walls) < historyRuns; i-- {
		if run := runs[i]; !run.start.Before(h.since) && (!byKey || run.gateKey == gateKey) {
			walls = append(walls, run.wallSec)
		}
	}
	return walls
}

// medianWall returns the median of walls, a non-empty list of seconds.
func medianWall(walls []float64) time.Duration {
	return time.Duration(median(walls) * float64(time.Second))
}

// median returns the median of values, a non-empty list, the mean of the middle two for an even count.
func median(values []float64) float64 {
	sorted := slices.Sorted(slices.Values(values))
	middle := len(sorted) / 2
	if len(sorted)%2 == 0 {
		return (sorted[middle-1] + sorted[middle]) / 2
	}
	return sorted[middle]
}

// slotQueue simulates when each slot of one machine frees, as offsets from now.
type slotQueue struct {
	free []time.Duration
}

// newSlotQueue returns a queue of slots slots, every one free now; a count below 1 counts as 1.
func newSlotQueue(slots int) *slotQueue {
	return &slotQueue{free: make([]time.Duration, max(slots, 1))}
}

// take holds count slots from the moment that many are free together until run after it.
// A count of 0, or above the queue's slots, takes every slot.
func (q *slotQueue) take(count int, run time.Duration) {
	start := q.startOf(count)
	for i := range q.slotsFor(count) {
		q.free[i] = start + run
	}
}

// startOf returns the moment count slots are free together, the earliest-freeing ones first.
// It leaves the slots sorted by when they free.
func (q *slotQueue) startOf(count int) time.Duration {
	slices.Sort(q.free)
	return q.free[q.slotsFor(count)-1]
}

// slotsFor returns how many slots a request for count takes: every slot for 0 or a count above the queue's.
func (q *slotQueue) slotsFor(count int) int {
	if count < 1 || count > len(q.free) {
		return len(q.free)
	}
	return count
}

// holdUntilLastEnd keeps every slot until the last one held frees.
func (q *slotQueue) holdUntilLastEnd() {
	last := slices.Max(q.free)
	for i := range q.free {
		q.free[i] = last
	}
}
