// warpbinding_test.go holds the tests of the warp-binding record on disk and of the sentinel errors its refusals map to.
// It is package fabricengine, so it reaches the unexported helpers directly, carries no build tag, and spawns no git.

package fabricengine

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestResolveEffectiveWarpURLMapsRefusalsToSentinels asserts that callers get a sentinel for each core refusal.
func TestResolveEffectiveWarpURLMapsRefusalsToSentinels(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		recorded string
		found    bool
		supplied string
		want     error
	}{
		{"UnboundWeftIsErrNoWarpBinding", "", false, "", ErrNoWarpBinding},
		{"DifferentRepoIsErrWarpBindingMismatch", "https://github.com/u/r", true, "https://github.com/u/other", ErrWarpBindingMismatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			effective, writeRecord, err := resolveEffectiveWarpURL(tt.recorded, tt.found, tt.supplied)
			if !errors.Is(err, tt.want) {
				t.Errorf("resolveEffectiveWarpURL(%q, %v, %q) error = %v; want errors.Is %v", tt.recorded, tt.found, tt.supplied, err, tt.want)
			}
			if effective != "" || writeRecord {
				t.Errorf("resolveEffectiveWarpURL(%q, %v, %q) = (%q, %v, _); want (\"\", false, _) on a refusal", tt.recorded, tt.found, tt.supplied, effective, writeRecord)
			}
		})
	}
}

// TestWarpBindingReadWrite round-trips writeWarpBinding and readWarpBinding over a t.TempDir() board directory.
// It covers the absent, written and overwrite cases, and the file's exact content.
func TestWarpBindingReadWrite(t *testing.T) {
	tiergate.Require(t, 0)
	boardDir := t.TempDir()

	if url, found := readWarpBinding(boardDir); found || url != "" {
		t.Fatalf("readWarpBinding(%q) = (%q, %v); want (\"\", false) with no %s present", boardDir, url, found, fabriclayout.WarpBindingFileName)
	}

	const warpURL = "https://github.com/u/repo"
	if err := writeWarpBinding(boardDir, warpURL); err != nil {
		t.Fatalf("writeWarpBinding(%q, %q) error = %v; want nil", boardDir, warpURL, err)
	}
	if url, found := readWarpBinding(boardDir); !found || url != warpURL {
		t.Fatalf("readWarpBinding(%q) = (%q, %v); want (%q, true)", boardDir, url, found, warpURL)
	}

	path := filepath.Join(boardDir, fabriclayout.WarpBindingFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v; want nil", path, err)
	}
	if string(data) != warpURL+"\n" {
		t.Errorf("file content = %q; want %q (URL plus exactly one trailing newline)", string(data), warpURL+"\n")
	}

	// A second write over an existing file replaces its content rather than appending.
	const secondURL = "https://github.com/u/other"
	if err := writeWarpBinding(boardDir, secondURL); err != nil {
		t.Fatalf("writeWarpBinding(%q, %q) error = %v; want nil", boardDir, secondURL, err)
	}
	if url, found := readWarpBinding(boardDir); !found || url != secondURL {
		t.Fatalf("readWarpBinding(%q) after second write = (%q, %v); want (%q, true)", boardDir, url, found, secondURL)
	}
}
