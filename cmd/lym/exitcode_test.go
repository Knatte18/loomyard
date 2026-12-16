// exitcode_test.go asserts the exit-code contract for the lym cobra root via the run() seam.
// It covers help (exit 0), unknown command (exit 1, JSON envelope), and handler failure (exit 1, JSON envelope).
// It also confirms that help paths never emit a JSON error envelope.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// setupBoardConfig creates a minimal board.yaml in a temp directory and changes cwd.
func setupBoardConfig(t *testing.T) {
	t.Helper()
	cwd := t.TempDir()

	lymDir := filepath.Join(cwd, lymdirs.LymDirName)
	if err := os.MkdirAll(lymDir, 0o755); err != nil {
		t.Fatalf("setupBoardConfig: MkdirAll _lym: %v", err)
	}
	configDir := configengine.ConfigDir(cwd)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("setupBoardConfig: MkdirAll _lym/config: %v", err)
	}
	configPath := configengine.ConfigFile(cwd, "board")
	boardConfig := "path: board\nreadme: Home.md\ndesign_prefix: proposal-\n"
	if err := os.WriteFile(configPath, []byte(boardConfig), 0o644); err != nil {
		t.Fatalf("setupBoardConfig: write board.yaml: %v", err)
	}
	t.Chdir(cwd)
}

// TestExitCode_HelpPaths asserts help paths exit 0 and never emit JSON error envelopes,
// and that each help listing names the modules or text it must carry.
// run() rewrites package-global flag state in newRoot, so neither the test nor its rows run in parallel.
//
//testtiming:keep exit 0 with no JSON error envelope on every help path; coverage of its blocks by other tests does not show an assertion of this
func TestExitCode_HelpPaths(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		args []string
		// wantInOutput is a substring the help output must carry; empty asserts only non-empty output.
		wantInOutput string
	}{
		{"bare lym", nil, "board"},
		{"lym board (no subcommand)", []string{"board"}, ""},
		{"lym --help", []string{"--help"}, ""},
		{"bare lym help names the modules", []string{"help"}, "board"},
		{"lym help board names a board verb", []string{"help", "board"}, "upsert"},
		{"lym config --help lists the reconcile verb", []string{"config", "--help"}, "reconcile"},
		{"lym beam start --help names the beam's start", []string{"beam", "start", "--help"}, "start"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			code := run(tt.args, &out, &out)
			if code != 0 {
				t.Errorf("run(%v) = %d; want 0. output:\n%s", tt.args, code, out.String())
			}

			got := out.String()
			if got == "" {
				t.Errorf("run(%v) printed no help output", tt.args)
			}
			if !strings.Contains(got, tt.wantInOutput) {
				t.Errorf("help output of %v does not name %q; got:\n%s", tt.args, tt.wantInOutput, got)
			}
			if strings.Contains(got, `"ok":false`) {
				t.Errorf("help path %v emitted error envelope; output:\n%s", tt.args, got)
			}
		})
	}
}

// TestExitCode_UnknownModule asserts that unknown modules, including "update", exit 1.
// So does a positional word on reed attach, which would otherwise hand the terminal to tmux.
// The JSON error field carries "unknown command".
// Each row runs outside any repository, so an attach that accepts the word still reaches no session.
// run() rewrites package-global flag state in newRoot, so neither the test nor its rows run in parallel.
//
//testtiming:keep the unknown-command error text in the JSON envelope, which stays on stdout alone; coverage of its blocks by other tests does not show an assertion of this
func TestExitCode_UnknownModule(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		args []string
	}{
		{"bare unknown module", []string{"bogus"}},
		{"unknown module with a verb", []string{"bogus", "list"}},
		{"update was folded into config reconcile", []string{"update"}},
		{"reed attach takes no positional word", []string{"reed", "attach", "--", "--help"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			var out bytes.Buffer
			code := run(tt.args, &out, &out)
			if code != 1 {
				t.Fatalf("run(%v) = %d; want 1. output:\n%s", tt.args, code, out.String())
			}

			envelope.RequireErr(t, out.String(), "unknown command")
		})
	}

	t.Run("envelope goes to stdout alone", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"bogus"}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("run([bogus]) = %d; want 1. stdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
		}

		envelope.RequireErr(t, stdout.String(), "unknown command")
		if strings.Contains(stderr.String(), `"ok":false`) {
			t.Errorf("run([bogus]) wrote the JSON error envelope to stderr; want it on stdout alone. stderr:\n%s", stderr.String())
		}
	})
}

// TestExitCode_HandlerFailure asserts handler failures exit 1 with JSON {"ok":false} envelope.
//
//testtiming:keep a handler failure's JSON envelope decoding whole; coverage of its blocks by other tests does not show an assertion of this
func TestExitCode_HandlerFailure(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv("BOARD_SKIP_GIT", "1")
	setupBoardConfig(t)

	var out bytes.Buffer
	code := run([]string{"board", "upsert"}, &out, &out)
	if code != 1 {
		t.Fatalf("run([board upsert]) = %d; want 1. output:\n%s", code, out.String())
	}

	got := out.String()
	if !strings.Contains(got, `"ok":false`) {
		t.Fatalf("expected JSON error envelope; got:\n%s", got)
	}

	envelope.Decode(t, got)
}
