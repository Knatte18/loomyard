// pushers.go kills the detached `lym loom pusher` processes that a test's lym commands leave in a directory it owns.

package testmain

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
)

const (
	// pusherPatience is how long a pusher cleanup waits for the pushers it killed to exit.
	pusherPatience = 10 * time.Second
	// pusherPoll is the interval at which a pusher cleanup rescans /proc.
	pusherPoll = 20 * time.Millisecond
)

// KillPushersOnCleanup registers a cleanup that kills every `lym loom pusher` whose working directory is under dir.
// A lym command that commits to a hub's board starts the board's detached pusher.
// The pusher can run on after the test's last command.
// Left running, it writes into the hub while the test's temp-dir removal deletes it,
// and it outlives the test binary, whose end fails on any process left running.
// The kill takes the pusher's process group, so a git process the pusher started ends with it.
// Registered after the hub under dir is made, the cleanup runs before the hub's removal.
// It fails the test when a pusher still runs ten seconds after its kill.
// It finds pushers through /proc, so where /proc does not exist it finds none.
func KillPushersOnCleanup(t *testing.T, dir string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("testmain: resolve %s: %v", dir, err)
	}
	t.Cleanup(func() {
		deadline := time.Now().Add(pusherPatience)
		for {
			running := killPushersUnder(root)
			if len(running) == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Errorf("testmain: lym pushers %v under %s still run %s after their kill", running, dir, pusherPatience)
				return
			}
			time.Sleep(pusherPoll)
		}
	})
}

// killPushersUnder kills every pusher whose working directory is under root, with its process group.
// It returns the pids it killed.
func killPushersUnder(root string) []int {
	var killed []int
	for _, pid := range Pids() {
		cwd, ok := ProcCwd(pid)
		if !ok || !strings.HasPrefix(cwd, root+string(filepath.Separator)) {
			continue
		}
		if argv, ok := ProcArgv(pid); !ok || !isPusher(argv) {
			continue
		}
		// A pusher detaches into a session of its own, so its group also holds every git process it started.
		_ = proc.SignalGroup(pid, true)
		_ = proc.KillPID(pid)
		killed = append(killed, pid)
	}
	return killed
}

// isPusher reports whether argv is a `lym loom pusher`: the words `loom` and `pusher` right after the binary.
func isPusher(argv []string) bool {
	return len(argv) > 2 && argv[1] == "loom" && argv[2] == "pusher"
}
