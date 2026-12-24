// costkit_test.go covers the measurement of a test binary's run.
// It checks git calls, kit processes, tmux servers, sleep and kernel counts.
// It spawns git.

package costkit_test

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testcost"
	"github.com/Knatte18/loomyard/internal/testkit/costkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// countDeadline bounds the wait for a count the kit reads from another goroutine to arrive.
const countDeadline = time.Minute

// awaitCost returns the kit's figures once done holds for them, and fails the test when the wait passes its deadline.
func awaitCost(t *testing.T, done func(testcost.Cost) bool) testcost.Cost {
	t.Helper()
	for deadline := time.Now().Add(countDeadline); ; time.Sleep(10 * time.Millisecond) {
		cost := costkit.Snapshot()
		if done(cost) {
			return cost
		}
		if time.Now().After(deadline) {
			t.Fatalf("the kit's figures %+v did not reach the awaited counts within %s", cost, countDeadline)
		}
	}
}

// TestMeasurement is not parallel: the counts it reads are the whole binary's, so no other test may add to them.
func TestMeasurement(t *testing.T) {
	tiergate.Require(t, 1)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found on PATH")
	}
	// A run that inherits another's trace target, such as a census, leaves the kit counting no git call.
	if target := os.Getenv("GIT_TRACE2_EVENT"); target != "" && !strings.HasPrefix(target, "af_unix:") {
		t.Skip("git's trace2 events go to an inherited target")
	}
	before := costkit.Snapshot()

	for range 2 {
		if out, err := exec.Command(git, "--version").CombinedOutput(); err != nil {
			t.Fatalf("git --version: %v\n%s", err, out)
		}
	}
	costkit.CountProcess()
	costkit.CountTmuxServer()
	got := awaitCost(t, func(cost testcost.Cost) bool { return cost.GitCalls >= before.GitCalls+2 })
	if got.GitCalls != before.GitCalls+2 || got.Processes != before.Processes+4 || got.TmuxServers != before.TmuxServers+1 {
		t.Errorf("Snapshot() git calls %d, processes %d, tmux servers %d; want %d, %d and %d: two git runs, one kit process and one tmux server",
			got.GitCalls, got.Processes, got.TmuxServers, before.GitCalls+2, before.Processes+4, before.TmuxServers+1)
	}

	// The goroutine sleeps far past the deadline, so it stays asleep for every sample the wait reads.
	go time.Sleep(time.Hour)
	awaitCost(t, func(cost testcost.Cost) bool { return cost.SleepSeconds > before.SleepSeconds })

	// The kit reaps orphans only until Report, so the kernel counts are checked before it.
	checkKernelCounts(t)

	var line bytes.Buffer
	costkit.Report(&line)
	reported, ok := testcost.Parse(line.String())
	if !ok || reported.GitCalls != got.GitCalls || reported.TmuxServers != got.TmuxServers || reported.SleepSeconds <= before.SleepSeconds {
		t.Errorf("Report() wrote %q, parsed %+v, %v; want a cost line holding the counts read before it", line.String(), reported, ok)
	}
}
