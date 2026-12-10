package tenting_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestConfinement_Line(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		confinement tenting.Confinement
		line        string
		want        string
	}{
		{"ZeroLeavesTheLineAlone", tenting.Confinement{}, "go test ./x", "go test ./x"},
		{"RunsTheLineThroughShInsideTenter", tenting.Confinement{Tenter: "/opt/bin/tenter"}, "A=1 claude 'go'", `'/opt/bin/tenter' run -- 'sh' -c 'A=1 claude '\''go'\'''`},
		{
			"SetsTheConfigDirForTenterAlone",
			tenting.Confinement{Tenter: "/opt/bin/tenter", ConfigDir: "/srv/policy/gate"},
			"go test ./x",
			`TENTER_CONFIG_DIR='/srv/policy/gate' '/opt/bin/tenter' run -- 'sh' -c 'go test ./x'`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.confinement.Line(shell.Posix(), tt.line); got != tt.want {
				t.Errorf("Line(%q) = %q; want %q", tt.line, got, tt.want)
			}
		})
	}
}

func TestConfinement_Argv(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		confinement tenting.Confinement
		env         map[string]string
		wantProgram string
		wantArgs    []string
	}{
		{"ZeroLeavesTheProgramAlone", tenting.Confinement{}, map[string]string{"CLAUDE_CONFIG_DIR": "/a"}, "/usr/bin/claude", []string{"--continue"}},
		{"RunsTheProgramUnderTenterRun", tenting.Confinement{Tenter: "/opt/bin/tenter"}, nil, "/opt/bin/tenter", []string{"run", "--", "/usr/bin/claude", "--continue"}},
		{
			"SetsTheEnvironmentInsideTenter",
			tenting.Confinement{Tenter: "/opt/bin/tenter"},
			map[string]string{"CLAUDE_CONFIG_DIR": "/a", "X": ""},
			"/opt/bin/tenter",
			[]string{"run", "--", "env", "-u", "X", "CLAUDE_CONFIG_DIR=/a", "/usr/bin/claude", "--continue"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			program, args := tt.confinement.Argv("/usr/bin/claude", []string{"--continue"}, tt.env)
			if program != tt.wantProgram || !slices.Equal(args, tt.wantArgs) {
				t.Errorf("Argv(%v) = %q, %q; want %q, %q", tt.env, program, args, tt.wantProgram, tt.wantArgs)
			}
		})
	}
}
