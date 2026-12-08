// hostload_test.go covers the busy share of the host's CPU time read from two /proc/stat texts.

package gatecli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHostBusyShare(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const before = "cpu  100 10 50 800 50 5 5 0 7 0\ncpu0 50 5 25 400 25 2 2 0 3 0\nintr 1\n"
	tests := []struct {
		name   string
		before string
		after  string
		want   float64
		wantOK bool
	}{
		{
			name:   "BusyTimeOverAllTimePassed",
			before: before,
			// 180 busy ticks passed: user 120, system 40, irq 10 and softirq 10; guest is in user already.
			// 180 idle ticks passed: idle 160 and iowait 20.
			after: "cpu  220 10 90 960 70 15 15 0 99 0\ncpu0 110 5 45 480 35 7 7 0 49 0\n",
			want:  0.5, wantOK: true,
		},
		{name: "NoTimePassed", before: before, after: before},
		{name: "ACounterThatWentBack", before: before, after: "cpu  90 10 50 900 50 5 5 0 7 0\n"},
		{name: "NoSummedCPULine", before: "cpu0 100 10 50 800 50 5 5 0\n", after: before},
		{name: "TooFewFields", before: "cpu  100 10 50 800 50\n", after: before},
		{name: "AFieldThatIsNoNumber", before: "cpu  100 10 x 800 50 5 5 0 7 0\n", after: before},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			first, firstOK := parseCPUTimes(tt.before)
			second, secondOK := parseCPUTimes(tt.after)
			got, ok := 0.0, false
			if firstOK && secondOK {
				got, ok = busyShare(first, second)
			}
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("busyShare(%q, %q) = %v, %v; want %v, %v", tt.before, tt.after, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
