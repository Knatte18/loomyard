// missingtoolchain_test.go covers which failed commands count as lacking a program and which failed on the code.

package gatecli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMissingToolchain_NamesOnlyAProgramTheRepositoryCannotHold(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	row := langtable.Row{
		Machine: &langtable.Machine{Programs: []langtable.MachineProgram{{Name: "node"}}},
		Farm:    &langtable.Farm{Programs: []string{"npm"}},
	}
	tests := []struct {
		name    string
		command string
		exit    int
		log     string
		want    string
	}{
		{name: "Dash", command: "cargo test --no-run", exit: 127, log: "sh: 1: cargo: not found\n", want: "cargo not found"},
		{name: "BashAfterAnAssignmentAndAnotherCommand", command: `A="x; y" true && exec cargo test`, exit: 127, log: "bash: line 1: cargo: command not found\r\n", want: "cargo not found"},
		{name: "Zsh", command: "cargo test", exit: 127, log: "zsh:1: command not found: cargo\n", want: "cargo not found"},
		{name: "AProgramOfTheRowThatAScriptStarts", command: "./run-tests.sh", exit: 127, log: "./run-tests.sh: 3: node: not found\n", want: "node not found"},
		{name: "AProgramOfTheFarmBlockThatAScriptStarts", command: "./run-tests.sh", exit: 127, log: "./run-tests.sh: 3: npm: not found\n", want: "npm not found"},
		{name: "ABraceGroupUnderAKeyword", command: "if true; then { cargo test; }; fi", exit: 127, log: "sh: 1: cargo: not found\n", want: "cargo not found"},
		{name: "AMissingScriptOfTheRepository", command: "./run-tests.sh", exit: 127, log: "sh: 1: ./run-tests.sh: not found\n"},
		{name: "AProgramNamedAsAnArgument", command: "npx vitest run", exit: 127, log: "sh: 1: vitest: not found\n"},
		{name: "AnotherExitCode", command: "cargo test", exit: 101, log: "sh: 1: cargo: not found\n"},
		{name: "NoShellReport", command: "cargo test", exit: 127, log: "error: test failed\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := missingToolchain(tt.command, row, tt.exit, []byte(tt.log)); got != tt.want {
				t.Errorf("missingToolchain(%q, exit %d, %q) = %q; want %q", tt.command, tt.exit, tt.log, got, tt.want)
			}
		})
	}
}
