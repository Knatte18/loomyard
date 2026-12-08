// statusline_integration_test.go runs the status line command statusline.go builds under `sh`.
// It pins when the command prints the launch's cached line and when it runs lym with the payload.

package claudeengine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestStatusLineCommand_PrintsTheCachedLineUntilItFallsDue pins the cached line a standing cache prints.
// It also pins that a due, missing or unreadable cache runs lym with the payload instead.
func TestStatusLineCommand_PrintsTheCachedLineUntilItFallsDue(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const payload = `{"session_id":"s"}` + "\n"
	const lymRan = "lym ran with claude statusline 1 --kind orch --model opus --launch L1\n" + payload
	// The shell's `date` reads the wall clock, so the due times lie an hour away from it on either side.
	now := time.Now()
	tests := []struct {
		name string
		// seed writes the cache in the machine directory dir; nil writes none.
		seed func(t *testing.T, dir string)
		want string
	}{
		{"AStandingLinePrintsWithoutLym", cacheDue("Account A [1]: [5h: 3%]", now.Add(time.Hour)), "Account A [1]: [5h: 3%]\n"},
		{"ADueLineRunsLym", cacheDue("Account A [1]: [5h: 3%]", now.Add(-time.Hour)), lymRan},
		{"NoCacheRunsLym", nil, lymRan},
		{"AnUnreadableDueTimeRunsLym", cacheText("soon\nAccount A [1]\n"), lymRan},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tt.seed != nil {
				tt.seed(t, dir)
			}
			// The stand-in for lym prints its arguments and the payload it reads on standard input.
			lym := filepath.Join(t.TempDir(), "lym")
			if err := os.WriteFile(lym, []byte("#!/bin/sh\nprintf 'lym ran with %s\\n' \"$*\"\ncat\n"), 0o755); err != nil {
				t.Fatalf("write the lym stand-in: %v", err)
			}
			command := statusLineCommand(lym, "1", dir, statusLineLaunch{kind: "orch", model: "opus", id: "L1"})
			if got, code := runHookCommand(t, command, payload, nil); code != 0 || got != tt.want {
				t.Errorf("status line command = exit %d, %q; want exit 0, %q", code, got, tt.want)
			}
		})
	}
}

// cacheDue returns a seed that caches line for the launch L1, standing until due.
func cacheDue(line string, due time.Time) func(t *testing.T, dir string) {
	return func(t *testing.T, dir string) {
		t.Helper()
		if err := writeStatusLineCache(dir, "L1", line, due); err != nil {
			t.Fatalf("write the status line cache: %v", err)
		}
	}
}

// cacheText returns a seed that writes text verbatim as the status line cache of the launch L1.
func cacheText(text string) func(t *testing.T, dir string) {
	return func(t *testing.T, dir string) {
		t.Helper()
		path := filepath.Join(dir, "statusline", "L1")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create the status line cache directory: %v", err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatalf("write the status line cache: %v", err)
		}
	}
}
