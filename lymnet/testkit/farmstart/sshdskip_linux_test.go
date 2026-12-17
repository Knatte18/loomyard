// sshdskip_linux_test.go checks the reason the sshd container's start skips a test with.

package farmstart

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// skipRecorder is a testing.TB that keeps the reason of a skip and ends the calling goroutine.
type skipRecorder struct {
	testing.TB
	reason string
}

// Skip implements testing.TB.
func (r *skipRecorder) Skip(args ...any) {
	r.reason = fmt.Sprint(args...)
	runtime.Goexit()
}

// It sets PATH, so it is not parallel.
func TestTheSSHDTestsSkipWithAReasonTheFarmReruns(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Setenv("PATH", t.TempDir())
	recorder := &skipRecorder{TB: t}

	done := make(chan struct{})
	go func() {
		defer close(done)
		StartSSHD(recorder, SSHD{})
	}()
	<-done

	if want := `exec: "newuidmap": executable file not found in $PATH`; !strings.Contains(recorder.reason, want) {
		t.Errorf("StartSSHD() skipped with %q; want it to name %q", recorder.reason, want)
	}
}
