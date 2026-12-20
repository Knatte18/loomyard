//go:build !windows

// deploy_integration_test.go covers RunDeploy against a real shell, which is why it sits in the integration tier.

package battencli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRunDeploy_WritesTheLogAndReportsExitCodeAndTimeout asserts RunDeploy writes the command's output to the log;
// it reports a non-zero exit code, and reports TimedOut for a command that outlives a short timeout.
// The command runs without the strand-name variable and with the rest of the environment, as a row's command does.
// The test does not run in parallel: it sets the process environment.
func TestRunDeploy_WritesTheLogAndReportsExitCodeAndTimeout(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv(agentname.StrandNameEnv, "sh:slug:implementer")
	t.Setenv("LYM_STRAND_KEPT", "kept")

	tests := []struct {
		name         string
		command      string
		timeout      time.Duration
		wantExitCode int
		wantTimedOut bool
		wantLog      string
		// asRowCommand also runs command as a row's command and wants it to exit 0.
		asRowCommand bool
	}{
		{name: "OutputGoesToTheLog", command: "echo deployed", timeout: time.Minute, wantLog: "deployed"},
		{name: "NonZeroExitIsReported", command: "echo failing; exit 3", timeout: time.Minute, wantExitCode: 3, wantLog: "failing"},
		{name: "CommandOutlivingTheTimeoutIsTimedOut", command: "sleep 30", timeout: 200 * time.Millisecond, wantTimedOut: true},
		{name: "TheStrandNameIsDroppedAndTheRestKept", command: `test -z "$LYM_STRAND_NAME" && test "$LYM_STRAND_KEPT" = kept`,
			timeout: time.Minute, asRowCommand: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			logPath := filepath.Join(dir, "deploy.log")

			result, err := RunDeploy(context.Background(), dir, tt.command, logPath, tt.timeout)
			if err != nil {
				t.Fatalf("RunDeploy() error = %v; want nil", err)
			}
			if result.ExitCode != tt.wantExitCode || result.TimedOut != tt.wantTimedOut {
				t.Errorf("RunDeploy() = %+v; want exit code %d, timed out %v", result, tt.wantExitCode, tt.wantTimedOut)
			}
			logged, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatalf("read the deploy log: %v", err)
			}
			if !strings.Contains(string(logged), tt.wantLog) {
				t.Errorf("deploy log = %q; want it to contain %q", logged, tt.wantLog)
			}
			if !tt.asRowCommand {
				return
			}
			row, err := runRowCommand(context.Background(), dir, tt.command, filepath.Join(dir, "row.log"), tt.timeout)
			if err != nil || row.ExitCode != 0 {
				t.Errorf("runRowCommand() = %+v, %v; want exit code 0", row, err)
			}
		})
	}
}
