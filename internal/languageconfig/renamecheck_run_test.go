// renamecheck_run_test.go verifies the rename check runners against a real shell:
// the directory, exit code, output and environment of a run.

package languageconfig_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/tentrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunRenameCheck(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	tests := []struct {
		name    string
		command string
		want    int
		// wantOutput is the output the run reports, trimmed of surrounding whitespace; "{dir}" stands for the directory.
		wantOutput string
		// vars are the entries added to the environment; nil runs with the parent's environment alone.
		vars []string
	}{
		{name: "a passing command runs from the directory", command: "pwd", wantOutput: "{dir}"},
		{name: "a failing command reports its exit code and its standard error", command: "echo no rope >&2; exit 3", want: 3, wantOutput: "no rope"},
		{name: "an added variable reaches the command", command: `echo "$RENAME_CHECK_PROBE"`, wantOutput: "added", vars: []string{"RENAME_CHECK_PROBE=added"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()

			run := languageconfig.RunRenameCheck
			if tt.vars != nil {
				outside := func() (*tentrun.Tent, error) { return nil, nil }
				run = languageconfig.RenameCheckRunnerWithEnv(outside, func() ([]string, error) { return tt.vars, nil })
			}

			code, output, err := run(tt.command, dir)

			if err != nil {
				t.Fatalf("RunRenameCheck(%q) error = %v; want nil", tt.command, err)
			}
			if code != tt.want {
				t.Errorf("RunRenameCheck(%q) code = %d; want %d", tt.command, code, tt.want)
			}
			want := strings.ReplaceAll(tt.wantOutput, "{dir}", dir)
			if got := strings.TrimSpace(output); got != want {
				t.Errorf("RunRenameCheck(%q) output = %q; want %q", tt.command, got, want)
			}
		})
	}
}
