// cpushares.go has every other run yield the farm's CPUs while a landing's run is on the farm.

package farmserve

import (
	"context"
	"sync"

	"github.com/Knatte18/lymnet/netlog"
)

// cpuShares keeps the runs under way on the CPUs each may use.
// While a landing holds slots, every other run keeps to a part of the CPUs, and a landing's run uses them all.
// Otherwise every run uses them all.
// It is safe for concurrent use.
type cpuShares struct {
	// landing reports whether a landing holds slots now.
	landing func() bool

	// mu is held while the runs' threads are moved, so no two moves of a run cross.
	mu   sync.Mutex
	runs map[*cpuRun]bool
}

// cpuRun is one run under way, as the CPU shares see it.
type cpuRun struct {
	// pid is the run's runner, the ancestor of the run's every process.
	pid int
	// landing says the run is a landing's, which never yields.
	landing bool
	// yielding is set while the run is kept to part.
	yielding bool
	part     cpuPart
	// unreturned is set while giving the run its CPUs back has failed, so part is still owed.
	unreturned bool
	// withheld is the largest share of the CPUs the run has been kept off.
	withheld float64
}

// newCPUShares returns the shares of a farm where landing reports whether a landing holds slots.
func newCPUShares(landing func() bool) *cpuShares {
	return &cpuShares{landing: landing, runs: map[*cpuRun]bool{}}
}

// join adds the run whose runner is the process pid, a child of this process, and places it at once.
// landing says the run is a landing's.
// The returned function takes the run off once its runner has ended.
// It returns the largest share, from 0 to 1, of the farm's CPUs the run was kept off at any time.
func (s *cpuShares) join(pid int, landing bool) (leave func() (withheld float64)) {
	run := &cpuRun{pid: pid, landing: landing}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs[run] = true
	s.place(run, s.landing())
	return func() float64 {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.runs, run)
		return run.withheld
	}
}

// follow places every run anew each time changed signals, until ctx ends.
func (s *cpuShares) follow(ctx context.Context, changed <-chan struct{}) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
		s.mu.Lock()
		landing := s.landing()
		for run := range s.runs {
			s.place(run, landing)
		}
		s.mu.Unlock()
	}
}

// place has run yield or take its CPUs back, as landing, whether a landing holds slots, asks for.
// The caller holds mu.
func (s *cpuShares) place(run *cpuRun, landing bool) {
	yields := landing && !run.landing
	if yields == run.yielding && !run.unreturned {
		return
	}
	run.yielding = yields
	if !yields {
		netlog.Info("farmserve: a run has all the farm's CPUs again", "runner", run.pid)
		err := giveCPUsBack(run.pid, &run.part)
		if err != nil {
			netlog.Warn("farmserve: a part of a run stays on few CPUs", "runner", run.pid, "err", err)
		}
		// A run whose give-back failed still counts as yielding, so the next signal tries again.
		run.yielding, run.unreturned = err != nil, err != nil
		return
	}
	netlog.Info("farmserve: a run yields the CPUs to a landing", "runner", run.pid)
	var err error
	if run.unreturned {
		// The part is kept: read anew, a thread still on it would pass for one the run pinned there.
		run.unreturned = false
		err = narrowThreads(run.pid, run.part)
	} else {
		var withheld float64
		run.part, withheld, err = keepToCPUPart(run.pid, run.part)
		run.withheld = max(run.withheld, withheld)
	}
	if err != nil {
		netlog.Warn("farmserve: a part of a run does not yield the CPUs to a landing", "runner", run.pid, "err", err)
	}
}
