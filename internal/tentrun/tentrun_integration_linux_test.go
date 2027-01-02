// tentrun_integration_linux_test.go starts real shells through a Tent whose command line stands in for tenter.

package tentrun_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/tentrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestATentCarriesTheEnvironmentInAndTellsARefusedStartFromAFailedProgram(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	env, err := exec.LookPath("env")
	if err != nil {
		t.Fatalf("LookPath(env) error = %v; want nil", err)
	}
	const opens = `echo "tenter: warning: a link leads out" >&2; exec "$@"`
	tests := []struct {
		name string
		// tenter is the shell script that stands in for `tenter run`, with the program as its arguments.
		tenter  string
		program string
		// wantOutput is what reaches the program's one output writer.
		wantOutput string
		wantExit   int
		// wantRefusal is a part of the refusal of a start whose program never ran, empty for one that ran.
		wantRefusal string
	}{
		{
			name: "TheProgramGetsItsOwnVariablesAndTheTentsHome", tenter: opens,
			program:    `printf '%s|%s|%s\n' "$QUOTED" "$HOME" "$UNNAMED"; echo second >&2; echo third`,
			wantOutput: "it's\ntwo lines|/tent|\nsecond\nthird\n",
		},
		{name: "AProgramMayEndWithTentersOwnExitCode", tenter: opens, program: "exit 125", wantExit: 125},
		{name: "AStartTenterRefusesIsNoExit", tenter: `echo "tenter: error: no camp" >&2; exit 125`, program: "true", wantRefusal: "no camp"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tent := &tentrun.Tent{
				Command: func(_ context.Context, program []string) ([]string, error) {
					return slices.Concat([]string{env, "-i", "PATH=" + os.Getenv("PATH"), "HOME=/tent", "sh", "-c", tt.tenter, "sh"}, program), nil
				},
				Dir: t.TempDir(),
			}
			var out bytes.Buffer
			cmd := exec.CommandContext(t.Context(), "sh", "-c", tt.program)
			cmd.Env = []string{"QUOTED=it's\ntwo lines", "HOME=/outside"}
			cmd.Stdout, cmd.Stderr = &out, &out

			stay, err := tent.Enter(t.Context(), cmd)
			if err != nil {
				t.Fatalf("Enter() error = %v; want nil", err)
			}
			err = stay.End(cmd.Run())

			if tentrun.IsRefusal(err) != (tt.wantRefusal != "") || err != nil && !strings.Contains(err.Error(), tt.wantRefusal) {
				t.Errorf("End() = %v; want a refusal holding %q, or none when that is empty", err, tt.wantRefusal)
			}
			var exit *exec.ExitError
			if tt.wantExit != 0 && (!errors.As(err, &exit) || exit.ExitCode() != tt.wantExit) {
				t.Errorf("End() = %v; want exit code %d", err, tt.wantExit)
			}
			if out.String() != tt.wantOutput {
				t.Errorf("output = %q; want %q", out.String(), tt.wantOutput)
			}
			if left, err := os.ReadDir(tent.Dir); err != nil || len(left) != 0 {
				t.Errorf("the tent's directory holds %v, %v; want nothing left", left, err)
			}
		})
	}

	// A start by file takes the environment from the file, which its command line names alone.
	dir := t.TempDir()
	refused := errors.New("no policy")
	var words []string
	for _, tt := range []struct {
		name    string
		refusal error
		// wantFiles is how many files the folder holds while the returned line has not run.
		wantFiles int
	}{
		{"ARefusedStartLeavesNoFile", refused, 0},
		{"AStartWhoseLineHasNotRun", nil, 1},
		{"TheNextStartRemovesWhatThatOneLeft", nil, 1},
		{"ARefusedStartRemovesItToo", refused, 0},
		{"AStartAfterThat", nil, 1},
	} {
		words, err = tentrun.StartByFile(dir, []string{"HANDED=it's here"}, []string{"sh", "-c", `printf %s "$HANDED"`},
			func(program []string) ([]string, error) { return program, tt.refusal })
		if !errors.Is(err, tt.refusal) {
			t.Fatalf("%s: StartByFile() error = %v; want %v", tt.name, err, tt.refusal)
		}
		if left, err := os.ReadDir(dir); err != nil || len(left) != tt.wantFiles {
			t.Errorf("%s: the folder holds %v, %v; want %d files", tt.name, left, err, tt.wantFiles)
		}
	}
	if slices.ContainsFunc(words, func(word string) bool { return strings.Contains(word, "it's here") }) {
		t.Errorf("the command line %q holds the value; want it in the file alone", words)
	}
	out, err := exec.CommandContext(t.Context(), words[0], words[1:]...).CombinedOutput()
	if err != nil || string(out) != "it's here" {
		t.Errorf("the program printed %q, %v; want the handed value", out, err)
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Errorf("the folder holds %v, %v; want the file removed", left, err)
	}
}
