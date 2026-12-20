// lockwait_test.go tables the choice of a starting dobby's lock wait.

package dobbyengine

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLockWait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name              string
		reexec            bool
		fresh, reexecWait time.Duration
		want              time.Duration
	}{
		{"FreshUnset", false, 0, time.Minute, lock.ProbeGrace},
		{"FreshSet", false, time.Second, time.Minute, time.Second},
		{"ReexecUnset", true, time.Minute, 0, 10 * time.Second},
		{"ReexecSet", true, time.Minute, time.Second, time.Second},
	}
	for _, tt := range tests {
		if got := lockWait(tt.reexec, tt.fresh, tt.reexecWait); got != tt.want {
			t.Errorf("%s: lockWait(%t, %v, %v) = %v; want %v", tt.name, tt.reexec, tt.fresh, tt.reexecWait, got, tt.want)
		}
	}
}
