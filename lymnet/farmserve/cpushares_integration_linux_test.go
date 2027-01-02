// cpushares_integration_linux_test.go has busy runs of an installed farm server share a few CPUs with a landing's run.

package farmserve

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// sharedCPUs is how many CPUs the farm of the test has, and how many busy processes each of its runs starts.
const sharedCPUs = 4

// busyRun is a run that keeps sharedCPUs processes busy until the file at release exists.
type busyRun struct {
	outcome <-chan ranLease
	release string
	pids    []int
}

// startBusyRun starts a busy run named name under lease, and returns it once its processes run.
// The run writes in marks.
func startBusyRun(t *testing.T, lease *farmlisten.FarmLease, name, marks string) busyRun {
	t.Helper()
	marker, release := filepath.Join(marks, name), filepath.Join(marks, name+"-release")
	line := fmt.Sprintf(`busy="$TMPDIR/%s"; cp "$(command -v sh)" "$busy"; `+
		`for i in $(seq %d); do "$busy" -c 'while [ ! -e "%s" ]; do :; done' & done; echo "$busy" > '%s'; wait`,
		name, sharedCPUs, release, marker)
	request := farmkit.CommandRequest(lease.Answer().Tree, line)
	request.TimeoutSeconds, request.MeasuresLoad = 600, true
	outcome := make(chan ranLease, 1)
	go func() {
		result, ok, err := lease.Run(context.Background(), request, farmkit.NoTree, io.Discard)
		outcome <- ranLease{result, ok, err}
	}()
	busy := startedAs(awaitFile(t, marker))
	run := busyRun{outcome: outcome, release: release}
	waitUntil(t, "the start of the busy processes of "+name, func() bool {
		run.pids = farmkit.ProcessesWhere(t, busy)
		return len(run.pids) == sharedCPUs
	})
	return run
}

// cpuSetOf returns the set of cpus.
func cpuSetOf(cpus ...int) unix.CPUSet {
	var set unix.CPUSet
	for _, cpu := range cpus {
		set.Set(cpu)
	}
	return set
}

// holds reports whether the processes of the run may use the CPUs of want, one set each in their order.
func (r busyRun) holds(t *testing.T, want ...unix.CPUSet) bool {
	t.Helper()
	for i, pid := range r.pids {
		var held unix.CPUSet
		if err := unix.SchedGetaffinity(pid, &held); err != nil {
			t.Fatalf("read the CPUs of the busy process %d: %v", pid, err)
		}
		if held != want[i] {
			return false
		}
	}
	return true
}

// has reports whether each process of the run may use exactly count CPUs.
func (r busyRun) has(t *testing.T, count int) bool {
	t.Helper()
	for _, pid := range r.pids {
		var held unix.CPUSet
		if err := unix.SchedGetaffinity(pid, &held); err != nil {
			t.Fatalf("read the CPUs of the busy process %d: %v", pid, err)
		}
		if held.Count() != count {
			return false
		}
	}
	return true
}

// cpuTicks returns the CPU time the run's processes have used, in clock ticks.
func (r busyRun) cpuTicks(t *testing.T) int {
	t.Helper()
	total := 0
	for _, pid := range r.pids {
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			t.Fatal(err)
		}
		// The user and system times are fields 14 and 15, and the text after the name starts at field 3.
		fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
		for _, field := range fields[11:13] {
			ticks, err := strconv.Atoi(field)
			if err != nil {
				t.Fatal(err)
			}
			total += ticks
		}
	}
	return total
}

func TestALandingsRunGetsTheCPUsFirstAndTheOtherRunFinishes(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	usable, err := usableCPUs()
	if err != nil {
		t.Fatal(err)
	}
	if usable.Count() < sharedCPUs {
		t.Skipf("needs %d CPUs to hold the farm to; this test may use %d", sharedCPUs, usable.Count())
	}
	var farmCPUs []string
	var farmNumbers []int
	for cpu := 0; len(farmCPUs) < sharedCPUs; cpu++ {
		if usable.IsSet(cpu) {
			farmCPUs, farmNumbers = append(farmCPUs, strconv.Itoa(cpu)), append(farmNumbers, cpu)
		}
	}
	marks := newMarksDir(t)
	farm := farmkit.ConnectFarm(t, farmstart.Install(t), 2, func(tb testing.TB, argv []string, stderr io.Writer) *exec.Cmd {
		held := append([]string{"taskset", "-c", strings.Join(farmCPUs, ",")}, argv...)
		return farmstart.StartFarm(tb, append(held, "-test-writable", marks), stderr)
	}, serverAt)

	other := startBusyRun(t, farmkit.LeaseThrough(t, farm.Paths), "other", marks)
	if !other.has(t, sharedCPUs) {
		t.Errorf("a run on a farm with no landing lacks some of its %d CPUs; want them all", sharedCPUs)
	}
	// The run pins one process to more CPUs than it keeps in a yield, and one to exactly the CPU it keeps.
	all := cpuSetOf(farmNumbers...)
	pins := []unix.CPUSet{cpuSetOf(farmNumbers[:2]...), cpuSetOf(farmNumbers[sharedCPUs-1]), all, all}
	for i, pin := range pins[:2] {
		mustDo(t, unix.SchedSetaffinity(other.pids[i], &pin))
	}

	ctx, cancel := context.WithTimeout(context.Background(), sessionDeadline)
	defer cancel()
	landingLease, err := farmlisten.RequestFarmLease(ctx, farm.Paths.Socket,
		farmwire.LeaseRequest{Slots: 1, Tier: "tier1", Priority: farmwire.LockHolderPriority})
	if err != nil {
		t.Fatalf("RequestFarmLease() of a landing error = %v", err)
	}
	t.Cleanup(func() { _ = landingLease.Release() })
	landing := startBusyRun(t, landingLease, "landing", marks)
	waitUntil(t, "the yield of the run that started before the landing", func() bool { return other.has(t, 1) })
	if !landing.has(t, sharedCPUs) {
		t.Errorf("the landing's run lacks some of its %d CPUs; want them all", sharedCPUs)
	}

	// Measured by CPU time used, so a machine busy with other work only makes the wait longer.
	const measuredTicks = 200
	otherBefore, landingBefore := other.cpuTicks(t), landing.cpuTicks(t)
	var otherUsed, landingUsed int
	waitUntil(t, "two seconds of CPU time of the landing's run", func() bool {
		otherUsed, landingUsed = other.cpuTicks(t)-otherBefore, landing.cpuTicks(t)-landingBefore
		return landingUsed >= measuredTicks
	})
	t.Logf("CPU ticks while both were busy: the landing's run %d, the other run %d", landingUsed, otherUsed)
	// Equal shares give half, and an idle machine gives the landing's run three quarters or more.
	if share := float64(landingUsed) / float64(landingUsed+otherUsed); share < 0.55 {
		t.Errorf("the landing's run got %.0f %% of the CPU time of both; want most of it", share*100)
	}

	mustDo(t, os.WriteFile(landing.release, nil, 0o644))
	if got := farmkit.OutcomeOf(t, landing.outcome); got.err != nil || !got.ok || got.result.ExitCode != 0 || got.result.BusyShare != 0 {
		t.Errorf("the landing's Run() = %+v; want exit 0 and no share of the CPUs taken from it", got)
	}
	mustDo(t, landingLease.Release())
	waitUntil(t, "the return of the other run's CPUs and pins", func() bool { return other.holds(t, pins...) })

	mustDo(t, os.WriteFile(other.release, nil, 0o644))
	if got := farmkit.OutcomeOf(t, other.outcome); got.err != nil || !got.ok || got.result.ExitCode != 0 || got.result.BusyShare != 0.75 {
		t.Errorf("the other Run() = %+v; want exit 0 and the 3 of 4 CPUs it yielded as its busy share, 0.75", got)
	}
}
