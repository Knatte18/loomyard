// resolve_test.go tests resolveLym (dev/prod binary resolution) and prependPath (child-process PATH construction).
// All tests are Tier-1 pure.
// The devBinPath and lookPath seams are stubbed.
package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestResolveLym_DevBinaryExists(t *testing.T) {
	tiergate.Require(t, 0)
	devPath := filepath.Join(t.TempDir(), "lym")
	if err := os.WriteFile(devPath, []byte("fake dev lym"), 0o755); err != nil {
		t.Fatalf("write fake dev binary: %v", err)
	}

	oldDevBinPath := devBinPath
	defer func() { devBinPath = oldDevBinPath }()
	devBinPath = func() (string, error) { return devPath, nil }

	path, source, err := resolveLym()
	if err != nil {
		t.Fatalf("resolveLym() error = %v; want nil", err)
	}
	if source != sourceDev {
		t.Errorf("resolveLym() source = %q; want %q", source, sourceDev)
	}
	if path != devPath {
		t.Errorf("resolveLym() path = %q; want %q", path, devPath)
	}
}

func TestResolveLym_DevBinaryMissingFallsBackToProd(t *testing.T) {
	tiergate.Require(t, 0)
	missingDevPath := filepath.Join(t.TempDir(), "lym")
	const fakeProdPath = "/fake/prod/lym"

	oldDevBinPath := devBinPath
	defer func() { devBinPath = oldDevBinPath }()
	devBinPath = func() (string, error) { return missingDevPath, nil }

	oldLookPath := lookPath
	defer func() { lookPath = oldLookPath }()
	lookPath = func(name string) (string, error) { return fakeProdPath, nil }

	path, source, err := resolveLym()
	if err != nil {
		t.Fatalf("resolveLym() error = %v; want nil", err)
	}
	if source != sourceProd {
		t.Errorf("resolveLym() source = %q; want %q", source, sourceProd)
	}
	if path != fakeProdPath {
		t.Errorf("resolveLym() path = %q; want %q", path, fakeProdPath)
	}
}

func TestResolveLym_DevBinaryMissingAndLookPathFails(t *testing.T) {
	tiergate.Require(t, 0)
	missingDevPath := filepath.Join(t.TempDir(), "lym")
	wantErr := errors.New("exec: \"lym\": executable file not found in $PATH")

	oldDevBinPath := devBinPath
	defer func() { devBinPath = oldDevBinPath }()
	devBinPath = func() (string, error) { return missingDevPath, nil }

	oldLookPath := lookPath
	defer func() { lookPath = oldLookPath }()
	lookPath = func(name string) (string, error) { return "", wantErr }

	_, _, err := resolveLym()
	if err == nil {
		t.Fatal("resolveLym() error = nil; want non-nil")
	}
	if !errors.Is(err, wantErr) {
		t.Errorf("resolveLym() error = %v; want wrapping %v", err, wantErr)
	}
}

func TestPrependPath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	sep := string(os.PathListSeparator)
	tests := []struct {
		name    string
		dir     string
		environ []string
		want    []string
	}{
		{
			name:    "prepends to the existing PATH and keeps other entries",
			dir:     "/dev/bin",
			environ: []string{"PATH=/usr/bin:/bin", "HOME=/x"},
			want:    []string{"PATH=/dev/bin" + sep + "/usr/bin:/bin", "HOME=/x"},
		},
		{
			name:    "empty dir returns environ unchanged",
			dir:     "",
			environ: []string{"PATH=/usr/bin", "HOME=/x"},
			want:    []string{"PATH=/usr/bin", "HOME=/x"},
		},
		{
			name:    "Windows Path key edited in place",
			dir:     "C:\\dev-bin",
			environ: []string{"Path=C:\\Windows;C:\\Windows\\System32", "HOME=/x"},
			want:    []string{"Path=C:\\dev-bin" + sep + "C:\\Windows;C:\\Windows\\System32", "HOME=/x"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := prependPath(tt.dir, tt.environ)
			if !slices.Equal(got, tt.want) {
				t.Errorf("prependPath(%q, %q) = %q; want %q", tt.dir, tt.environ, got, tt.want)
			}
		})
	}
}
