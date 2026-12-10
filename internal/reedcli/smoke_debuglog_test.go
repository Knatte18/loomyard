// smoke_debuglog_test.go runs the reed.debug_log opt-in against a real tmux server.
// A boot with LYM_REED_DEBUG set writes tmux's verbose server, client and protocol-output logs into the hub's logs dir.
// The boot-time prune trims older logs of each kind there to the newest 2, which keeps repeated boots bounded.
// The unit tests of the pure log-planning logic are in internal/reedengine/serverlog_test.go.

package reedcli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// debugLogPrefixes are the prefixes of the three log shapes a boot at LYM_REED_DEBUG=2 leaves in the hub's logs dir.
// At -v and above the spawn invocation is both the client and the server it starts.
// A boot therefore leaves a client log as well as a server log, and at -vv the server also writes a protocol-output log.
var debugLogPrefixes = []string{"tmux-server-", "tmux-client-", "tmux-out-"}

// TestSmokeDebugLog arms reed.debug_log through LYM_REED_DEBUG on one boot of one hub's prime worktree.
// Three fake logs of each shape sit in the logs dir before the boot.
// The boot must prune the oldest fake of each shape, keep the other two, and write a fresh log of each shape.
// That bounds every shape across repeated boots, since each boot prunes before it adds one.
// The variable is set on the child lym alone, so the scenario is parallel.
func TestSmokeDebugLog(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmuxPath := tmuxBinaryPath(t)
	lymExe := lymbin.Build(t)

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.PrimeWorktree()
	deferHubRelease(t, prime)
	stopHubPushersOnCleanup(t, h.Path)
	t.Cleanup(func() {
		var buf bytes.Buffer
		clihelp.ExecuteIn(Command(), prime, &buf, []string{"down"})
	})
	logsDir := fabriclayout.HubLogsDir(h.Location.HubPath)
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatalf("mkdir fake logs dir: %v", err)
	}

	now := time.Now()
	for _, prefix := range debugLogPrefixes {
		writeFakeLog(t, filepath.Join(logsDir, prefix+"fake-oldest.log"), now.Add(-3*time.Hour))
		writeFakeLog(t, filepath.Join(logsDir, prefix+"fake-middle.log"), now.Add(-2*time.Hour))
		writeFakeLog(t, filepath.Join(logsDir, prefix+"fake-newest.log"), now.Add(-1*time.Hour))
	}

	output, exitCode, err := lymbin.RunWithEnv(lymExe, prime, []string{"LYM_REED_DEBUG=2"}, 60*time.Second, "reed", "up")
	// Registered after the boot on purpose, because the test asserts the verbose logs reed's own server spawn writes.
	// A pre-started server never writes them.
	tmuxkit.KillOnCleanup(t, tmuxPath, reedengine.ServerName(h.Path))
	if err != nil || exitCode != 0 {
		t.Fatalf("lym reed up with LYM_REED_DEBUG=2 = %d, err %v; want 0, output: %s", exitCode, err, output)
	}

	for _, prefix := range debugLogPrefixes {
		if _, err := os.Stat(filepath.Join(logsDir, prefix+"fake-oldest.log")); !os.IsNotExist(err) {
			t.Errorf("%sfake-oldest.log survived the boot prune (stat err = %v); want removed", prefix, err)
		}
		for _, kept := range []string{"fake-middle.log", "fake-newest.log"} {
			if _, err := os.Stat(filepath.Join(logsDir, prefix+kept)); err != nil {
				t.Errorf("%s%s missing after the boot prune: %v", prefix, kept, err)
			}
		}
		// The server writes these logs asynchronously after `up` returns, so the test polls until a deadline;
		// a fixed sleep would be either flaky or slow.
		if !waitForFreshLog(logsDir, prefix) {
			t.Errorf("no fresh %s*.log appeared in %s within the deadline", prefix, logsDir)
		}
	}
}

// writeFakeLog writes a stand-in server log at path and sets its modification time to mtime.
func writeFakeLog(t *testing.T, path string, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte("fake"), 0o644); err != nil {
		t.Fatalf("write fake log %s: %v", path, err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatalf("chtimes fake log %s: %v", path, err)
	}
}

// waitForFreshLog polls logsDir until a file with the given prefix that is no fake appears.
// It reports false if none appears before the deadline.
func waitForFreshLog(logsDir, prefix string) bool {
	const timeout = 30 * time.Second
	deadline := time.Now().Add(timeout)
	for {
		entries, err := os.ReadDir(logsDir)
		if err == nil {
			for _, entry := range entries {
				name := entry.Name()
				if !entry.IsDir() && strings.HasPrefix(name, prefix) && !strings.HasPrefix(name, prefix+"fake-") {
					return true
				}
			}
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}
