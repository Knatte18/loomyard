// integration_driverbootstrap_test.go checks end to end that an llm driver launch returns before the session finishes.
// A launch that waits, which no unit test here can catch, deadlocks every parent run that spawns an llm-driven child.
// The provider is a stub and must never be a real `claude`, which would spawn a live, billed Claude session.

package loomcli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// integrationWriteStubDriverScript writes a POSIX shell script standing in for the claude binary, and returns its path.
// The launch must pass the prompt.md pointer as an argument, as it does for a driver spec that names no skill.
// At start the script records a session start and prints an idle input box,
// which is the ready marker the launch waits for; nothing is typed into the driver session.
// The script holds the session open until releasePath exists,
// then writes a one-line report to the drive report path quoted in the prompt file, and exits.
func integrationWriteStubDriverScript(t *testing.T, releasePath string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stub-claude.sh")
	script := fmt.Sprintf(`#!/bin/sh
%s
prompt_file=
while [ $# -gt 0 ]; do
  case $1 in *prompt.md*) prompt_file=$(printf '%%s' "$1" | grep -o '[^ "]*prompt\.md' | head -1) ;; esac
  shift
done
box() { printf '%%s\n' '%s'; }
box
report=$(grep -o '"[^"]*drive-report[^"]*"' "$prompt_file" | head -1 | tr -d '"')
while [ ! -e '%s' ]; do sleep 0.1; done
if [ -n "$report" ]; then
  mkdir -p "$(dirname "$report")"
  printf 'stub driver report\n' > "$report"
fi
exit 0
`, stubRecordSessionStart, claudeengine.IdleInputBoxFixture, releasePath)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write stub driver script: %v", err)
	}
	return path
}

// waitForDriveReport waits for dir to hold a single "drive-report-*.md" file and returns its path.
// It fails the test once timeout elapses.
func waitForDriveReport(t *testing.T, dir string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		matches, err := filepath.Glob(filepath.Join(dir, "drive-report-*.md"))
		if err == nil && len(matches) == 1 {
			return matches[0]
		}
		if time.Now().After(deadline) {
			t.Fatalf("no single drive-report-*.md file appeared under %s within %s (matches=%v err=%v)", dir, timeout, matches, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestIntegrationDriverBootstrap_ReturnsWithoutWaitingOnTheDriver(t *testing.T) {
	// Not parallel: the launch runs in this process and reads the account from HOME and XDG_STATE_HOME,
	// which this test sets.
	tiergate.Require(t, 2)
	for _, entry := range loggedInAccountEnv(t) {
		name, value, _ := strings.Cut(entry, "=")
		t.Setenv(name, value)
	}
	releasePath := filepath.Join(t.TempDir(), "release-driver")
	stubPath := integrationWriteStubDriverScript(t, releasePath)

	t.Setenv(verbsStubClaudeEnv, stubPath)

	h := copyHubTemplate(t, verbsDriverStrandRegistration)
	worktree := h.PairCodeWorktree(verbsDriverStrandSlug)
	tmuxkit.KillOnCleanup(t, tmuxBinaryPath(t), reedengine.ServerName(h.Path))

	loc, err := lymcwd.Resolve(worktree)
	if err != nil {
		t.Fatalf("lymcwd.Resolve(%s): %v", worktree, err)
	}

	// shedrun's sole-writer contract requires the run's seed to be written through it.
	// This test drives the launch machinery below the CLI's bootstrap verb,
	// so it needs no committed origin record and no "parent" param to agree with.
	if err := shedrun.WriteSeed(loc, shedrun.SelfRunID, shedrun.Seed{Recipe: shedrun.RecipeTapestry, Driver: shedrun.DriverLLM}); err != nil {
		t.Fatalf("seed the llm driver: %v", err)
	}

	// wire() is the production wiring `loom start` uses, and it spawns no process and resolves no cwd.
	// Never run the full command here: on a go-driven run it spawns the status watcher pane via os.Executable(),
	// which under go test is the test binary and would re-run the whole suite inside the pane.
	c := &loomCLI{runID: shedrun.SelfRunID}
	if err := c.wire(loc, worktree); err != nil {
		t.Fatalf("wire: %v", err)
	}
	// The driver prompt is rendered from the shipped stencils, which a fixture hub does not seed.
	seedStencilCopies(t, c.runDeps.Geom.StencilsDir)
	t.Cleanup(func() { _, _ = c.reed.Down() })
	if _, err := c.reed.Up(); err != nil {
		t.Fatalf("reed.Up: %v", err)
	}

	// launchResult holds what one driver launch returned.
	type launchResult struct {
		run driverHandle
		err error
	}
	launched := make(chan launchResult, 1)
	go func() {
		run, err := c.startLLMDriverArm(driverStrandNone, "", c.runID)
		launched <- launchResult{run: run, err: err}
	}()
	// The stub's session cannot finish before the release file exists,
	// so a launch that waits on the whole session never returns before this deadline.
	const launchDeadline = 60 * time.Second
	var launch launchResult
	select {
	case launch = <-launched:
	case <-time.After(launchDeadline):
		t.Fatalf("startLLMDriverArm did not return within %s while the stub held its driver session open -- Start must return once the provider is ready, not wait on the whole driver session", launchDeadline)
	}
	if launch.err != nil {
		t.Fatalf("startLLMDriverArm: %v", launch.err)
	}
	if err := os.WriteFile(releasePath, nil, 0o644); err != nil {
		t.Fatalf("release the stub driver: %v", err)
	}

	runStatePath := filepath.Join(launch.run.RunDir(), "run.json")
	if _, err := os.Stat(runStatePath); err != nil {
		t.Errorf("run state file %s: %v; want it persisted under the run directory the handle reports", runStatePath, err)
	}

	reportsDir := shedrun.DriveReportsDir(loc, c.runID)
	reportPath := waitForDriveReport(t, reportsDir, 10*time.Second)
	if !strings.HasPrefix(reportPath, reportsDir+string(filepath.Separator)) {
		t.Errorf("drive report path = %q; want it under the run's durable drive-reports directory %q, not its ephemeral scratch one", reportPath, reportsDir)
	}
}
