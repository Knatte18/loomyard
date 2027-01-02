// gatetemp_integration_linux_test.go covers which temporary files a gate call keeps and removes.
// It does so beside a live call and after a killed one.

package gatecli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lock/oslock"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAGateCallKeepsWhatLiveProcessesHoldInTheTempDirectoryAndRemovesItOnceTheyEnded(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	f := newScenarioHub(t)
	note := filepath.Join(t.TempDir(), "leftover")
	f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
		// The gate's end reaches only the shell it started, so the shell replaces itself with the stand-in.
		cfg["tiers"].(map[string]any)["tier7"].(map[string]any)["command"] = `mktemp -d "$TMPDIR/go-buildXXXXXX" > '` + note + `' && exec '` + os.Args[0] + `' {targets} {args}`
	}))
	tempDir, err := gateslot.SharedTempDir(f.hub.Location.HubPath)
	if err != nil {
		t.Fatal(err)
	}
	// The three are older than every process started under the directory.
	// So only its use keeps inUse, and only the new file in it keeps refilled.
	ended, inUse, refilled := filepath.Join(tempDir, "ended"), filepath.Join(tempDir, "in-use"), filepath.Join(tempDir, "refilled")
	inner := filepath.Join(refilled, "inner")
	for _, dir := range []string{ended, inUse, inner} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	made := time.Now()
	pollkit.WaitFor(t, eventualBound, eventualInterval, "the folders to be older than every process to come", func() bool {
		return time.Since(made) > fileClockSlack+time.Second
	})
	// The first call's own clearing would remove the three, so the test holds that clearing's lock until the tier runs.
	lockDir := hubGateDirOf(f.hub.Location, true)
	if err := os.MkdirAll(lockDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lock, free, err := oslock.TryAcquireWrite(filepath.Join(lockDir, gateTempLockName))
	if err != nil || !free {
		t.Fatalf("lock the temporary directory = %v, %v; want it free", free, err)
	}

	g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "7", "./held"}, env: []string{helperHoldEnv + "=1"}})
	record := g.standIn(t)
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	sleeper := &os.Process{Pid: record.Grandchild}
	t.Cleanup(func() { _ = sleeper.Kill() })
	noted, err := os.ReadFile(note)
	if err != nil {
		t.Fatal(err)
	}
	leftover := strings.TrimSpace(string(noted))
	if filepath.Dir(leftover) != tempDir {
		t.Fatalf("the tier made %q; want it under %q", leftover, tempDir)
	}
	if err := os.WriteFile(filepath.Join(inner, "new"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// preserved stands for a copy that keeps its source's times: made now, with an older modification time.
	preserved := filepath.Join(tempDir, "preserved")
	if err := os.Mkdir(preserved, 0o755); err != nil {
		t.Fatal(err)
	}
	user := execkit.Command(os.Args[0])
	user.Dir = inUse
	user.Env = append(os.Environ(), helperEnv+"="+helperRoleSleeper)
	if err := user.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = user.Process.Kill()
		_ = user.Wait()
	})
	old, now := time.Now().Add(-time.Hour), time.Now()
	if err := os.Chtimes(preserved, old, old); err != nil {
		t.Fatal(err)
	}
	// The live processes use nothing of leftover, so only leftover's being as new as they are keeps it.
	if err := os.Chtimes(leftover, now, now); err != nil {
		t.Fatalf("set the times of the live tier's directory: %v", err)
	}

	passGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "./pkg"}})

	if _, err := os.Stat(ended); !os.IsNotExist(err) {
		t.Errorf("stat %q after a gate call beside a live one = %v; want it gone", ended, err)
	}
	for _, path := range []string{leftover, inUse, refilled, preserved} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("stat %q after a gate call beside live processes = %v; want it kept", path, err)
		}
	}
	if err := g.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	g.wait(t)
	pollkit.WaitFor(t, eventualBound, eventualInterval, "the killed gate's tier to end", func() bool { return processGone(record.PID) })
	if err := sleeper.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := user.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = user.Wait()
	pollkit.WaitFor(t, eventualBound, eventualInterval, "the sleeper to end", func() bool { return processGone(record.Grandchild) })

	passGate(t, gateRun{cwd: f.prime, args: []string{"test", "./pkg"}})

	for _, path := range []string{leftover, inUse, refilled, preserved} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("stat %q after a gate call with its process ended = %v; want it gone", path, err)
		}
	}
}
