// cpuload_test.go covers the busy share of the time of some CPUs, read from two /proc/stat texts.

package cpuload

import (
	"testing"

	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestHostBusyShare(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	const before = "cpu  100 10 50 800 50 5 5 0 7 0\ncpu0 50 5 25 400 25 2 2 0 3 0\ncpu1 50 5 25 400 25 3 3 0 4 0\nintr 1\n"
	both := []int{0, 1}
	tests := []struct {
		name   string
		before string
		after  string
		cpus   []int
		want   float64
		wantOK bool
	}{
		{
			name:   "BusyTimeOverAllTimePassed",
			before: before,
			// 180 busy ticks passed: user 120, system 40, irq 10 and softirq 10; guest is in user already.
			// 180 idle ticks passed: idle 160 and iowait 20.
			after: "cpu  220 10 90 960 70 15 15 0 99 0\ncpu0 110 5 45 480 35 7 7 0 49 0\ncpu1 110 5 45 480 35 8 8 0 50 0\n",
			cpus:  both, want: 0.5, wantOK: true,
		},
		{
			name:   "TheCPUsTheProcessMayUseAloneCount",
			before: before,
			// CPU 0 idled for 160 ticks, while CPU 1 was busy for 80 and idle for 80.
			after: "cpu  180 10 50 1040 50 5 5 0 7 0\ncpu0 50 5 25 560 25 2 2 0 3 0\ncpu1 130 5 25 480 25 3 3 0 4 0\n",
			cpus:  []int{1}, want: 0.5, wantOK: true,
		},
		{name: "NoTimePassed", before: before, after: before, cpus: both},
		{
			name: "ACounterThatWentBack", before: before, cpus: both,
			after: "cpu  90 10 50 900 50 5 5 0 7 0\ncpu0 40 5 25 450 25 2 2 0 3 0\ncpu1 50 5 25 450 25 3 3 0 4 0\n",
		},
		{name: "ACPUWithNoLine", before: before, after: "cpu  100 10 50 800 50 5 5 0 7 0\ncpu0 50 5 25 400 25 2 2 0 3 0\n", cpus: both},
		{name: "TooFewFields", before: "cpu  100 10 50 800 50\ncpu0 50 5 25 400 25\ncpu1 50 5 25 400 25\n", after: before, cpus: both},
		{
			name: "AFieldThatIsNoNumber", after: before, cpus: both,
			before: "cpu  100 10 x 800 50 5 5 0 7 0\ncpu0 50 5 x 400 25 2 2 0 3 0\ncpu1 50 5 25 400 25 3 3 0 4 0\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			first, firstOK := parseTimes(tt.before, tt.cpus)
			second, secondOK := parseTimes(tt.after, tt.cpus)
			got, ok := 0.0, false
			if firstOK && secondOK {
				got, ok = busyShare(first, second)
			}
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("busyShare(%q, %q) over CPUs %v = %v, %v; want %v, %v", tt.before, tt.after, tt.cpus, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
