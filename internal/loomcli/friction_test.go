// friction_test.go covers ensureFrictionDirAfterSeed, the once-per-task clear-and-create split of the friction directory.
// A halt's note is covered by halt_test.go.

package loomcli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestEnsureFrictionDirAfterSeed asserts that a first seed clears the notes and recreates the directory,
// and that a re-entry over an existing seed, the crash-resume case, leaves them untouched.
func TestEnsureFrictionDirAfterSeed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		seedErr  error
		wantNote bool
	}{
		{"a first seed clears the notes then creates the directory", nil, false},
		{"an ErrSeedExists re-entry leaves the notes untouched", loomshed.ErrSeedExists, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), "friction")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
			}
			notePath := filepath.Join(dir, "some-note.md")
			if err := os.WriteFile(notePath, []byte("pre-existing note"), 0o644); err != nil {
				t.Fatalf("WriteFile(%q) = %v; want nil", notePath, err)
			}

			ensureFrictionDirAfterSeed(dir, tt.seedErr)

			if _, err := os.Stat(dir); err != nil {
				t.Fatalf("Stat(%q) = %v; want the directory to exist after ensure", dir, err)
			}
			content, err := os.ReadFile(notePath)
			if tt.wantNote && (err != nil || string(content) != "pre-existing note") {
				t.Errorf("ReadFile(%q) = %q, %v; want the pre-existing note untouched", notePath, content, err)
			}
			if !tt.wantNote && !os.IsNotExist(err) {
				t.Errorf("ReadFile(%q) = %v; want the pre-existing note to have been cleared", notePath, err)
			}
		})
	}
}
