// chooser.go picks the machine a tier run waits on for its slots, this machine's pool or the farm's.
// It estimates each machine's expected finish from the run records and that machine's queue.

package gateslot

import (
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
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
	// moveMargin is the share of the current machine's finish that the other's must undercut to move a waiting run.
	// It keeps a waiter from flapping between two queues of near-equal finish.
	moveMargin = 0.10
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
	// Records are the run records the caller's machine keeps, in start order.
	Records []RunRecord
	// Host is the caller's machine name, which a record that names no host reads as.
	Host string
	// Local is this machine's pool as it stands now.
	Local LocalQueue
	// Farm is the farm's queue as its last report gave it, nil when the farm is no candidate for the run.
	Farm *FarmQueue
	// Waiting is the machine the run already waits on, MachineNone before it waits anywhere.
	Waiting Machine
	// Pinned is the machine the caller pins the run to, MachineNone to wait where it is expected to finish first.
	Pinned Machine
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

// FarmQueue is the state of the farm's slots.
type FarmQueue struct {
	// Host is the farm's machine name, which its runs' records name.
	Host string
	// Report is the farm's last queue report.
	Report farmwire.QueueReport
}

// String returns the name a run record and a trace give m: local, farm or none.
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
type Choice struct {
	Machine     Machine
	LocalFinish time.Duration
	FarmFinish  time.Duration
	// LocalRunTime is the run's expected run time on this machine.
	LocalRunTime time.Duration
	// FarmRunTime is the run's expected run time on the farm, which its lease request sends.
	FarmRunTime time.Duration
	// LocalWait and FarmWait are the run's expected waits for slots on this machine and on the farm.
	LocalWait, FarmWait time.Duration
}

// PlacementRecord is how a tier run's machine was decided, as its run record keeps it for a later read.
type PlacementRecord struct {
	// Machine is the machine the run took its slots on, local or farm.
	Machine string `json:"machine"`
	// Cause is why the run did not go to the farm, empty when the weighing alone decided.
	Cause string `json:"cause,omitempty"`
	// Choice is the weighing that placed the run, nil for a run that weighed none.
	Choice *ChoiceRecord `json:"choice,omitempty"`
}

// ChoiceRecord is one weighing of the two machines, with the figures it compared and the queues it read.
type ChoiceRecord struct {
	// Machine is the machine the weighing picked, local or farm.
	Machine string `json:"machine"`
	// Pinned says the caller pinned the run to a machine, so the finishes did not decide.
	Pinned bool `json:"pinned,omitempty"`
	// The expected finishes, run times and waits, in seconds from the weighing.
	LocalFinishSec float64 `json:"local_finish_seconds"`
	FarmFinishSec  float64 `json:"farm_finish_seconds"`
	LocalRunSec    float64 `json:"local_run_seconds"`
	FarmRunSec     float64 `json:"farm_run_seconds"`
	LocalWaitSec   float64 `json:"local_wait_seconds"`
	FarmWaitSec    float64 `json:"farm_wait_seconds"`
	// LocalSlots is this machine's slot count, and LocalHolders and LocalWaiters are its pool's holders and queue tickets.
	LocalSlots   int          `json:"local_slots"`
	LocalHolders []QueueEntry `json:"local_holders,omitempty"`
	LocalWaiters []QueueEntry `json:"local_waiters,omitempty"`
	// FarmHost is the farm's machine name, and FarmQueue its last queue report; both are unset when no farm was a candidate.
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
		Machine: choice.Machine.String(), Pinned: p.Pinned != MachineNone,
		LocalFinishSec: choice.LocalFinish.Seconds(), FarmFinishSec: choice.FarmFinish.Seconds(),
		LocalRunSec: choice.LocalRunTime.Seconds(), FarmRunSec: choice.FarmRunTime.Seconds(),
		LocalWaitSec: choice.LocalWait.Seconds(), FarmWaitSec: choice.FarmWait.Seconds(),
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
	if p.Farm != nil {
		report := p.Farm.Report
		record.FarmHost, record.FarmQueue = p.Farm.Host, &report
	}
	return record
}

// ChooseMachine returns the machine a tier run waits on: the one with the earlier expected finish, the farm on a tie.
// A run that already waits on one machine moves only when the other's finish is earlier by at least a tenth of its own.
// A run with no farm candidate waits locally.
// A run pinned to a machine waits there whatever the finishes.
// The one exception is a run pinned to the farm while no farm is a candidate, which waits locally.
//
// A machine's expected finish is its expected wait plus the run's expected run time there.
// The run time on a host is the median wall time of its latest 20 runs of the tier and gate key.
// Only runs that reached a verdict count.
// A build step, a carried tier, an abandoned run, a run with no verdict and a run with no command count as none.
// With fewer than 3 such runs it is the median of the host's latest 20 runs of the tier under every gate key.
// Then comes the other host's figure, and with no run on either host the two are taken as equal.
//
// The expected wait simulates the machine's queue.
// Locally each held slot frees at its holder's start plus the run time of its tier and gate key,
// and a holder that is no tier run frees now.
// A waiter of the run's priority or above then takes its slots in turn, for its own tier's and gate key's run time.
// On the farm each holder frees at its start plus the run time its caller sent.
// A hold the farm reports keeps every slot until its last holder's expected end.
// Each queued request of the run's priority or above takes its slots in turn for the run time its caller sent.
// The run starts once as many slots as it asks for are free.
func ChooseMachine(p Placement) Choice {
	if p.Farm == nil {
		return Choice{Machine: MachineLocal}
	}
	history := newRunHistory(p.Records, p.Host)
	localRun := history.expected(p.Host, p.Farm.Host, p.Tier, p.GateKey)
	farmRun := history.expected(p.Farm.Host, p.Host, p.Tier, p.GateKey)
	localWait, farmWait := p.localWait(history), p.farmWait()
	choice := Choice{
		LocalFinish: localWait + localRun, FarmFinish: farmWait + farmRun,
		LocalRunTime: localRun, FarmRunTime: farmRun, LocalWait: localWait, FarmWait: farmWait,
	}
	choice.Machine = pickMachine(p.Waiting, choice.LocalFinish, choice.FarmFinish)
	if p.Pinned != MachineNone {
		choice.Machine = p.Pinned
	}
	return choice
}

// pickMachine returns the machine a run waiting on waiting goes to, given the two expected finishes.
func pickMachine(waiting Machine, local, farm time.Duration) Machine {
	switch waiting {
	case MachineLocal:
		if movesTo(farm, local) {
			return MachineFarm
		}
		return MachineLocal
	case MachineFarm:
		if movesTo(local, farm) {
			return MachineLocal
		}
		return MachineFarm
	}
	if farm <= local {
		return MachineFarm
	}
	return MachineLocal
}

// movesTo reports whether the finish other is earlier than current by at least moveMargin of current.
func movesTo(other, current time.Duration) bool {
	return other < current && float64(other) <= float64(current)*(1-moveMargin)
}

// localWait returns how long the run is expected to wait for this machine's slots.
func (p Placement) localWait(history runHistory) time.Duration {
	queue := newSlotQueue(p.Local.Slots)
	for _, holder := range p.Local.Holders {
		// A slot above a lowered count blocks none of the slots the run may take.
		if holder.Slot < 1 || holder.Slot > p.Local.Slots {
			continue
		}
		var remaining time.Duration
		if holder.Tier != "" {
			remaining = holder.Started.Add(history.expected(p.Host, p.Farm.Host, holder.Tier, holder.GateKey)).Sub(p.Now)
		}
		queue.take(1, max(remaining, 0))
	}
	for _, waiter := range p.Local.Waiters {
		if waiter.PID == p.PID || waiter.Priority < p.Priority {
			continue
		}
		queue.take(waiter.Slots, history.expected(p.Host, p.Farm.Host, waiter.Tier, waiter.GateKey))
	}
	return queue.startOf(p.Slots)
}

// farmWait returns how long the run is expected to wait for the farm's slots.
func (p Placement) farmWait() time.Duration {
	report := p.Farm.Report
	queue := newSlotQueue(report.Slots)
	for _, holder := range report.Holders {
		remaining := holder.Since.Add(time.Duration(holder.ExpectedSeconds) * time.Second).Sub(p.Now)
		queue.take(holder.Slots, max(remaining, 0))
	}
	if report.Hold != "" {
		queue.holdUntilLastEnd()
	}
	for _, queued := range report.Queued {
		own := queued.Worktree == p.Worktree && queued.Tier == p.Tier
		if own || queued.Priority < int(p.Priority) {
			continue
		}
		queue.take(queued.Slots, time.Duration(queued.ExpectedSeconds)*time.Second)
	}
	return queue.startOf(p.Slots)
}

// runHistory holds the records of runs that reached a verdict by host, each host's in start order.
type runHistory map[string][]RunRecord

// newRunHistory returns the records that reached a verdict by the host they name, caller for those that name none.
func newRunHistory(records []RunRecord, caller string) runHistory {
	history := runHistory{}
	for _, record := range records {
		if record.Build || record.Carried || record.Abandoned || record.Outcome == OutcomeNoVerdict || record.Command == "" {
			continue
		}
		host := record.HostOr(caller)
		history[host] = append(history[host], record)
	}
	return history
}

// expected returns the expected run time of tier under gateKey on host, taking other's figure when host has none.
// It is 0 when neither host ran the tier.
func (h runHistory) expected(host, other, tier, gateKey string) time.Duration {
	if figure, found := h.hostFigure(host, tier, gateKey); found {
		return figure
	}
	figure, _ := h.hostFigure(other, tier, gateKey)
	return figure
}

// hostFigure returns the expected run time of tier under gateKey from host's own records.
// It reports false when host ran no such tier.
func (h runHistory) hostFigure(host, tier, gateKey string) (time.Duration, bool) {
	if sameKey := h.latest(host, tier, gateKey, true); len(sameKey) >= historyMinRuns {
		return medianWall(sameKey), true
	}
	if anyKey := h.latest(host, tier, "", false); len(anyKey) > 0 {
		return medianWall(anyKey), true
	}
	return 0, false
}

// latest returns the wall seconds of host's latest historyRuns runs of tier, of gateKey alone when byKey is set.
func (h runHistory) latest(host, tier, gateKey string, byKey bool) []float64 {
	var walls []float64
	records := h[host]
	for i := len(records) - 1; i >= 0 && len(walls) < historyRuns; i-- {
		record := records[i]
		if tierKey(record.Tier) == tier && (!byKey || record.GateKey == gateKey) {
			walls = append(walls, record.WallSec)
		}
	}
	return walls
}

// medianWall returns the median of walls, a non-empty list of seconds, the mean of the middle two for an even count.
func medianWall(walls []float64) time.Duration {
	sorted := slices.Sorted(slices.Values(walls))
	middle := len(sorted) / 2
	median := sorted[middle]
	if len(sorted)%2 == 0 {
		median = (sorted[middle-1] + sorted[middle]) / 2
	}
	return time.Duration(median * float64(time.Second))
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
