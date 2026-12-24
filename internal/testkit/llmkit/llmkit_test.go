// llmkit_test.go tests where the kit takes Claude's path from, and when it skips instead.

package llmkit

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const testOverrideEnv = "LLMKIT_TEST_CLAUDE"

// skipRecorder stands in for a test's testing.TB and records a skip instead of skipping the test.
// A real skip whose reason says claude is not on PATH reads to a gate as a program the host lacks.
type skipRecorder struct {
	testing.TB
	// skipReason is the formatted reason of the recorded skip, empty when none was recorded.
	skipReason string
}

func (r *skipRecorder) Helper() {}

// Skipf records the reason and ends the calling goroutine, as a real skip ends its test.
func (r *skipRecorder) Skipf(format string, args ...any) {
	r.skipReason = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// claudeRecordingSkip returns Claude's path and the reason of the skip it recorded, if any.
func claudeRecordingSkip(t *testing.T) (path, skipReason string) {
	t.Helper()
	recorder := &skipRecorder{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		path = Claude(recorder, testOverrideEnv)
	}()
	<-done
	return path, recorder.skipReason
}

// TestClaude runs serially, since t.Setenv of PATH and the override variable is process-global state.
func TestClaude(t *testing.T) {
	tiergate.Require(t, 0)
	fakeDir := t.TempDir()
	name := "claude"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	fakeClaude := filepath.Join(fakeDir, name)
	if err := os.WriteFile(fakeClaude, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}

	tests := []struct {
		name     string
		override string
		path     string
		want     string
		// wantSkipReason is the reason Claude skips with, empty when it does not skip.
		wantSkipReason string
	}{
		{name: "override wins over PATH", override: "/custom/claude", path: fakeDir, want: "/custom/claude"},
		{name: "PATH lookup without override", path: fakeDir, want: fakeClaude},
		{name: "neither skips", path: t.TempDir(), wantSkipReason: "LLMKIT_TEST_CLAUDE is unset and claude is not on PATH"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(testOverrideEnv, tt.override)
			t.Setenv("PATH", tt.path)

			got, skipReason := claudeRecordingSkip(t)
			if skipReason != tt.wantSkipReason {
				t.Errorf("Claude skip reason = %q; want %q", skipReason, tt.wantSkipReason)
			}
			if got != tt.want {
				t.Errorf("Claude = %q; want %q", got, tt.want)
			}
		})
	}
}
