// serve_startup_linux_integration_test.go starts a built lym as the board server where it cannot start,
// and reads what the server log then holds.

package boardcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestServerStartupFailureReachesTheLog starts the server outside any repository,
// where it refuses before it serves, and waits for that refusal in the log.
func TestServerStartupFailureReachesTheLog(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	bin := lymbin.Build(t)
	logPath := filepath.Join(t.TempDir(), "server.log")
	if err := startServerProcess(bin, t.TempDir(), logPath); err != nil {
		t.Fatalf("startServerProcess: %v", err)
	}

	deadline := time.After(time.Minute)
	for {
		logged, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("read the server log: %v", err)
		}
		if strings.Contains(string(logged), `"ok":false`) {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("the server log = %q; want the startup refusal", logged)
		case <-time.After(10 * time.Millisecond):
		}
	}
}
