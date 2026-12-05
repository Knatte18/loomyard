// farm_integration_linux_test.go holds the tests of starting a root-mode farm server.

package lymbin_test

import (
	"fmt"
	"io"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// skipRecorder is a testing.TB that keeps the message of the skip it ends its test with.
type skipRecorder struct {
	testing.TB
	skipMessage string
}

// Skipf records the formatted message and then skips the embedded test.
func (recorder *skipRecorder) Skipf(format string, args ...any) {
	recorder.skipMessage = fmt.Sprintf(format, args...)
	recorder.TB.Skipf(format, args...)
}

// TestStartRootFarm_SkipsUnderNoNewPrivs starts a root-mode farm from a thread under no_new_privs.
// The setuid map programs cannot write the namespace's maps there, so the start must skip its test.
// The skip message must name no_new_privs, which tells it from the skips of a host that lacks the map programs.
func TestStartRootFarm_SkipsUnderNoNewPrivs(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	var started *testing.T
	recorder := &skipRecorder{}
	t.Run("UnderNoNewPrivs", func(t *testing.T) {
		started = t
		recorder.TB = t
		// The thread keeps no_new_privs for good, so it stays locked and ends with this goroutine.
		runtime.LockOSThread()
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			t.Fatalf("set no_new_privs: %v", err)
		}
		lymbin.StartRootFarm(recorder, []string{"true"}, nil, io.Discard)
	})
	if !started.Skipped() {
		t.Errorf("StartRootFarm under no_new_privs did not skip its test; want a skip")
	}
	const want = "lymbin: a root-mode farm needs the setuid newuidmap and newgidmap, which run without privilege under no_new_privs"
	if recorder.skipMessage != want {
		t.Errorf("StartRootFarm skip message = %q; want %q", recorder.skipMessage, want)
	}
}
