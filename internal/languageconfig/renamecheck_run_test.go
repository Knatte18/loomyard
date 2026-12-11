// renamecheck_run_test.go verifies the rename check runners against a real shell:
// the directory, exit code, output and environment of a run.

package languageconfig_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/tenting"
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
		// confineErr is the error the runner's tenter reader returns; it runs with vars, and its command must not run.
		confineErr error
		// scrubbed runs the command inside a stub tenter that passes on PATH alone.
		scrubbed bool
	}{
		{name: "an added variable reaches a command inside tenter", command: `echo "$RENAME_CHECK_PROBE"`, wantOutput: "added", vars: []string{"RENAME_CHECK_PROBE=added"}, scrubbed: true},
		{name: "a passing command runs from the directory", command: "pwd", wantOutput: "{dir}"},
		{name: "a failing command reports its exit code and its standard error", command: "echo no rope >&2; exit 3", want: 3, wantOutput: "no rope"},
		{name: "an added variable reaches the command", command: `echo "$RENAME_CHECK_PROBE"`, wantOutput: "added", vars: []string{"RENAME_CHECK_PROBE=added"}},
		{name: "a tenter that cannot start the check runs nothing", command: "touch ran", want: -1, vars: []string{}, confineErr: errors.New("no lym binary runs tenter")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()

			run := languageconfig.RunRenameCheck
			if tt.vars != nil {
				var confinement tenting.Confinement
				if tt.scrubbed {
					confinement.Tenter = filepath.Join(t.TempDir(), "tenter")
					stub := "#!/bin/sh\nwhile [ \"$1\" != -- ]; do shift; done\nshift\nexec env -i PATH=\"$PATH\" \"$@\"\n"
					if err := os.WriteFile(confinement.Tenter, []byte(stub), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				run = languageconfig.RenameCheckRunnerWithEnv(
					func() ([]string, error) { return tt.vars, nil },
					func() (tenting.Confinement, error) { return confinement, tt.confineErr },
				)
			}

			code, output, err := run(tt.command, dir)

			if tt.confineErr != nil {
				if want := "resolve the tenter the check runs in: no lym binary runs tenter"; err == nil || err.Error() != want || code != tt.want {
					t.Errorf("run(%q) = %d, %v; want %d and the error %q", tt.command, code, err, tt.want, want)
				}
				if _, statErr := os.Stat(filepath.Join(dir, "ran")); !errors.Is(statErr, os.ErrNotExist) {
					t.Errorf("the command ran (stat ran: %v); want it not run", statErr)
				}
				return
			}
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
