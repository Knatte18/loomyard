// cpushares_linux.go moves the threads of a run between all the farm's CPUs and a part of them.

package farmserve

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/lymnet/spawn"
)

const (
	// yieldDivisor is how many times fewer CPUs a run that yields keeps, of those the farm's runs may use.
	yieldDivisor = 4
	// placePasses bounds the passes over a run's threads in one move.
	placePasses = 20
)

// cpuPart is the CPUs a run that yields is kept to, with the CPUs its threads had been pinned to before.
type cpuPart struct {
	cpus unix.CPUSet
	// pins holds, by thread id, the CPUs of some threads that were pinned when the run yielded.
	// Those were pinned to more CPUs than cpus holds, or to exactly cpus.
	pins map[int]unix.CPUSet
	// given is the CPUs the run was last given back, and empty for a run given none back.
	given unix.CPUSet
}

// keepToCPUPart keeps the run of the runner pid to a part of the CPUs this process may use, and returns that part.
// It also returns the share of the CPUs the run is kept off: 0 on a single CPU, which has no smaller part.
// A thread that holds no more CPUs than the part, as one the run itself pinned, stays where it is.
// One pinned to more is narrowed too, and the part remembers its pin.
// last is the part the run was kept to before, or the zero value.
func keepToCPUPart(pid int, last cpuPart) (part cpuPart, withheld float64, err error) {
	usable, err := usableCPUs()
	if err != nil {
		return cpuPart{}, 0, err
	}
	part.cpus = lastCPUs(usable, max(usable.Count()/yieldDivisor, 1))
	if part.cpus == usable {
		return part, 0, nil
	}
	withheld = float64(usable.Count()-part.cpus.Count()) / float64(usable.Count())
	// The pins are read ahead of any move, since a thread started later takes the part from its parent.
	part.pins, err = pinnedThreads(pid, usable, last.given, part.cpus)
	if err != nil {
		return part, withheld, err
	}
	return part, withheld, narrowThreads(pid, part)
}

// narrowThreads puts each thread of the run of the runner pid that holds more CPUs than part on those of part.
func narrowThreads(pid int, part cpuPart) error {
	return moveThreads(pid, func(_ int, held unix.CPUSet) (unix.CPUSet, bool) {
		return part.cpus, held.Count() > part.cpus.Count()
	})
}

// pinnedThreads returns, by thread id, the CPUs of each thread of the run of the runner pid that was pinned:
// it holds other CPUs than usable and than given, and either more than part does or exactly those of part.
// A thread on given holds what it was given back, also once usable has grown.
func pinnedThreads(pid int, usable, given, part unix.CPUSet) (map[int]unix.CPUSet, error) {
	threads, err := spawn.ThreadsBelow(pid)
	if err != nil {
		return nil, err
	}
	pins := map[int]unix.CPUSet{}
	for _, thread := range threads {
		var held unix.CPUSet
		// A thread whose CPUs do not read is left to the move, which reports it.
		if unix.SchedGetaffinity(thread, &held) != nil || held == usable || held == given {
			continue
		}
		if held.Count() > part.Count() || held == part {
			pins[thread] = held
		}
	}
	return pins, nil
}

// giveCPUsBack lets the run of the runner pid, kept to part, use every CPU this process may use.
// A thread that was pinned gets the CPUs of its pin that this process may still use, or all when it may use none.
// A thread on other CPUs than the part, as one the run itself pinned meanwhile, stays where it is.
// part records what the run was given back.
func giveCPUsBack(pid int, part *cpuPart) error {
	usable, err := usableCPUs()
	if err != nil {
		return err
	}
	part.given = usable
	// A limit on the farm's CPUs set meanwhile may have left the run fewer of the part's.
	left := commonCPUs(part.cpus, usable)
	return moveThreads(pid, func(thread int, held unix.CPUSet) (unix.CPUSet, bool) {
		to := usable
		if pin, ok := part.pins[thread]; ok {
			if kept := commonCPUs(pin, usable); kept.Count() > 0 {
				to = kept
			}
		}
		return to, held == left && held != to
	})
}

// usableCPUs returns the CPUs this process may use now.
func usableCPUs() (unix.CPUSet, error) {
	var usable unix.CPUSet
	if err := unix.SchedGetaffinity(0, &usable); err != nil {
		return unix.CPUSet{}, fmt.Errorf("farmserve: read the CPUs this process may use: %w", err)
	}
	return usable, nil
}

// lastCPUs returns the count highest-numbered CPUs of set, which holds at least that many.
func lastCPUs(set unix.CPUSet, count int) unix.CPUSet {
	skipped := set.Count() - count
	var last unix.CPUSet
	for cpu, seen := 0, 0; seen < set.Count(); cpu++ {
		if !set.IsSet(cpu) {
			continue
		}
		if seen++; seen > skipped {
			last.Set(cpu)
		}
	}
	return last
}

// commonCPUs returns the CPUs both a and b hold.
func commonCPUs(a, b unix.CPUSet) unix.CPUSet {
	var common unix.CPUSet
	for i := range a {
		common[i] = a[i] & b[i]
	}
	return common
}

// moveThreads moves threads of the process pid, a child of this process, and of its descendants between CPUs.
// target takes a thread's id and the CPUs it has, and returns those it goes to and whether it moves at all.
// It returns an error when a move failed or threads were still moving when it gave up;
// a thread that ended meanwhile fails nothing.
func moveThreads(pid int, target func(thread int, held unix.CPUSet) (to unix.CPUSet, move bool)) error {
	var failed error
	still := 0
	// A new thread takes its parent's CPUs, so one that started ahead of its parent's move shows only in a later pass.
	// A process whose parent ends during a pass can be missed by it, so one pass that moves nothing does not end the move.
	for pass := 0; pass < placePasses && still < 2; pass++ {
		threads, err := spawn.ThreadsBelow(pid)
		if err != nil {
			return err
		}
		still++
		failed = nil
		for _, thread := range threads {
			var held unix.CPUSet
			err := unix.SchedGetaffinity(thread, &held)
			if err == nil {
				to, move := target(thread, held)
				if !move {
					continue
				}
				if err = unix.SchedSetaffinity(thread, &to); err == nil {
					still = 0
					continue
				}
			}
			if !errors.Is(err, unix.ESRCH) {
				failed = fmt.Errorf("farmserve: move the thread %d to other CPUs: %w", thread, err)
			}
		}
	}
	if failed == nil && still < 2 {
		return fmt.Errorf("farmserve: threads of the process %d still had other CPUs after %d passes", pid, placePasses)
	}
	return failed
}
