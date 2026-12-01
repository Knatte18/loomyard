// cli_refusals_test.go covers the fabric CLI's refusals that arise before any hub or git work.
// It checks the push-only path flags' gate, clone's positional arity, and merge's usage surface.
// Every case runs against a bare temporary directory and spawns nothing.

package fabriccli_test

import (
	"bytes"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCommand_RefusesBeforeAnyHubWork(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const worktreeContextRefusal = "subcommand requires a worktree context"

	tests := []struct {
		name string
		// args may hold the placeholder "<dir>", replaced with a fresh temporary directory.
		args []string
		// wantErrorContains is the substring the error envelope's message must hold.
		wantErrorContains string
		// wantErrorExact, when set, is the whole error message.
		wantErrorExact string
	}{
		{
			name:              "WeftPathWithNonPushVerb",
			args:              []string{"--weft-path", "<dir>", "status"},
			wantErrorContains: worktreeContextRefusal,
			wantErrorExact:    worktreeContextRefusal,
		},
		{
			name:              "WarpPathWithNonPushVerb",
			args:              []string{"--warp-path", "<dir>", "status"},
			wantErrorContains: worktreeContextRefusal,
			wantErrorExact:    worktreeContextRefusal,
		},
		{
			name:              "CloneWithZeroArgs",
			args:              []string{"clone"},
			wantErrorContains: "usage: lym fabric clone",
		},
		{
			name:              "CloneWithThreeArgs",
			args:              []string{"clone", "https://example.com/weft", "https://example.com/warp", "https://example.com/board"},
			wantErrorContains: "usage: lym fabric clone",
		},
		{
			name:              "CloneSingleRepoWithTwoUrls",
			args:              []string{"clone", "--single-repo", "https://example.com/code", "https://example.com/code"},
			wantErrorContains: "give --single-repo one URL, the code repository",
		},
		{
			name:              "CloneDiscardWorkWithoutReset",
			args:              []string{"clone", "--discard-work", "https://example.com/weft", "https://example.com/warp"},
			wantErrorContains: "--discard-work only widens --reset",
			wantErrorExact:    "--discard-work only widens --reset; way forward: pass --reset with it, or leave it out",
		},
		{
			name:              "MergeContinueRejectsExtraArg",
			args:              []string{"merge", "--continue", "extra-arg"},
			wantErrorContains: "usage:",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			args := make([]string, len(tt.args))
			for i, arg := range tt.args {
				if arg == "<dir>" {
					arg = dir
				}
				args[i] = arg
			}

			var out bytes.Buffer
			exitCode := clihelp.ExecuteIn(fabriccli.Command(), dir, &out, args)
			if exitCode != 1 {
				t.Fatalf("Execute(%v) = %d; want 1\noutput: %s", tt.args, exitCode, out.String())
			}
			result := envelope.RequireErr(t, out.String(), tt.wantErrorContains)
			if tt.wantErrorExact != "" && result.Error != tt.wantErrorExact {
				t.Errorf("error message = %q; want %q", result.Error, tt.wantErrorExact)
			}
		})
	}
}
