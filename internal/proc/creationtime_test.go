// creationtime_test.go covers CreationTime, which has the same signature on both platforms.
// The file therefore carries no platform constraint.

package proc

import (
	"os"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCreationTime(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	created, ok := CreationTime(os.Getpid())
	if !ok {
		t.Fatalf("CreationTime(self) = %v, false; want the creation time found", created)
	}
	// The slack covers the rounding of the two clocks the time is computed from.
	const slack = time.Second
	if created.After(time.Now().Add(slack)) {
		t.Errorf("CreationTime(self) = %v; is after now", created)
	}
	parent, ok := CreationTime(os.Getppid())
	if !ok || parent.After(created.Add(slack)) {
		t.Errorf("CreationTime(parent) = %v, %v; want a time no later than this process's %v", parent, ok, created)
	}
	const unusedPID = 999999999
	if got, ok := CreationTime(unusedPID); ok {
		t.Errorf("CreationTime(unused pid) = %v, true; want false", got)
	}
}
