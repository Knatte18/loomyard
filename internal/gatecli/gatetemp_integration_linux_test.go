// gatetemp_integration_linux_test.go covers which temporary files of a killed gate call a later call keeps and removes.

package gatecli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "7", "./held"}, env: []string{helperHoldEnv + "=1"}})
	record := g.standIn(t)
	sleeper := &os.Process{Pid: record.Grandchild}
	t.Cleanup(func() { _ = sleeper.Kill() })
	if err := g.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	g.wait(t)
	pollkit.WaitFor(t, eventualBound, eventualInterval, "the killed gate's tier to end", func() bool { return processGone(record.PID) })
	noted, err := os.ReadFile(note)
	if err != nil {
		t.Fatal(err)
	}
	leftover := strings.TrimSpace(string(noted))
	// inUse is older than every process started under the directory, so only its use keeps it.
	inUse := filepath.Join(filepath.Dir(leftover), "in-use")
	if err := os.Mkdir(inUse, 0o755); err != nil {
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
	if err := os.Chtimes(inUse, old, old); err != nil {
		t.Fatal(err)
	}
	// The sleeper uses nothing of leftover, so only leftover's being as new as the sleeper keeps it.
	if err := os.Chtimes(leftover, now, now); err != nil {
		t.Fatalf("set the times of the killed tier's leftover: %v", err)
	}

	passGate(t, gateRun{cwd: f.prime, args: []string{"test", "./pkg"}})

	for _, path := range []string{leftover, inUse} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("stat %q after a gate call beside live processes = %v; want it kept", path, err)
		}
	}
	if err := sleeper.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := user.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = user.Wait()
	pollkit.WaitFor(t, eventualBound, eventualInterval, "the sleeper to end", func() bool { return processGone(record.Grandchild) })

	passGate(t, gateRun{cwd: f.prime, args: []string{"test", "./pkg"}})

	for _, path := range []string{leftover, inUse} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("stat %q after a gate call with its process ended = %v; want it gone", path, err)
		}
	}
}
