// renamecheck_test.go verifies CheckRenameTools's order, stop and refusal text over a scripted runner.
// It spawns no process.

package languageconfig_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// scriptedRun is one scripted answer of a rename check runner.
type scriptedRun struct {
	code   int
	output string
	err    error
}

func TestCheckRenameTools(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	errTimeout := errors.New("context deadline exceeded")
	tests := []struct {
		name   string
		checks []string
		// answers maps a command to its scripted answer; a command it lacks exits 0 with no output.
		answers map[string]scriptedRun
		// wantRan lists the commands run, in order.
		wantRan []string
		// wantText lists what the error names; nil wants no error.
		wantText []string
		// wantCause is a cause the error must wrap besides ErrRenameToolUnrunnable; nil for none.
		wantCause error
	}{
		{
			name: "no checks runs nothing",
		},
		{
			name:    "every check passing runs each in order",
			checks:  []string{"check a", "check b"},
			wantRan: []string{"check a", "check b"},
		},
		{
			name:     "a check exiting non-zero refuses, quoting its output, and stops the rest",
			checks:   []string{"check a", "import rope", "check c"},
			answers:  map[string]scriptedRun{"import rope": {code: 1, output: "\nModuleNotFoundError: No module named 'rope'\n"}},
			wantRan:  []string{"check a", "import rope"},
			wantText: []string{"language.rename_checks command `import rope` from /worktree exited 1: ModuleNotFoundError: No module named 'rope'"},
		},
		{
			name:     "a check exiting non-zero with no output says so",
			checks:   []string{"check a"},
			answers:  map[string]scriptedRun{"check a": {code: 127}},
			wantRan:  []string{"check a"},
			wantText: []string{"exited 127: no output"},
		},
		{
			name:     "a long output is quoted by its tail",
			checks:   []string{"check a"},
			answers:  map[string]scriptedRun{"check a": {code: 2, output: "head " + strings.Repeat("x", 2000) + " tail"}},
			wantRan:  []string{"check a"},
			wantText: []string{"exited 2: …" + strings.Repeat("x", 195) + " tail"},
		},
		{
			name:     "a check killed by a signal says so, quoting its output",
			checks:   []string{"check a"},
			answers:  map[string]scriptedRun{"check a": {code: -1, output: "fetching rope"}},
			wantRan:  []string{"check a"},
			wantText: []string{"command `check a` from /worktree was killed by a signal: fetching rope"},
		},
		{
			name:      "a check that cannot run to an exit refuses naming the cause",
			checks:    []string{"check a"},
			answers:   map[string]scriptedRun{"check a": {code: -1, err: errTimeout}},
			wantRan:   []string{"check a"},
			wantText:  []string{"command `check a` from /worktree did not run to an exit: context deadline exceeded"},
			wantCause: errTimeout,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var ran []string
			run := func(command, dir string) (int, string, error) {
				if dir != "/worktree" {
					t.Errorf("runner dir = %q; want /worktree", dir)
				}
				ran = append(ran, command)
				answer := tt.answers[command]
				return answer.code, answer.output, answer.err
			}

			err := languageconfig.CheckRenameTools(tt.checks, "/worktree", run)

			if !slices.Equal(ran, tt.wantRan) {
				t.Errorf("commands run = %q; want %q", ran, tt.wantRan)
			}
			if tt.wantText == nil {
				if err != nil {
					t.Errorf("CheckRenameTools() = %v; want nil", err)
				}
				return
			}
			if !errors.Is(err, languageconfig.ErrRenameToolUnrunnable) {
				t.Fatalf("CheckRenameTools() = %v; want ErrRenameToolUnrunnable", err)
			}
			if tt.wantCause != nil && !errors.Is(err, tt.wantCause) {
				t.Errorf("CheckRenameTools() = %v; want it to wrap %v", err, tt.wantCause)
			}
			for _, want := range tt.wantText {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("CheckRenameTools() = %q; want it to contain %q", err, want)
				}
			}
			if strings.Contains(err.Error(), "head ") {
				t.Errorf("CheckRenameTools() = %q; want the output's head cut", err)
			}
		})
	}
}
