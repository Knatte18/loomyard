// snapshot_test.go covers the snapshot a walk takes of a worktree's config files and the restore after a failed step.

package hubreconcile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeConfigFile writes content to path, creating its directory.
func writeConfigFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// assertConfigFile fails unless path holds want, or is absent when want is nil.
func assertConfigFile(t *testing.T, path string, want []byte, when string) {
	t.Helper()
	got, err := os.ReadFile(path)
	switch {
	case want == nil && !errors.Is(err, os.ErrNotExist):
		t.Errorf("%s %s = %q, %v; want it absent", when, path, got, err)
	case want != nil && (err != nil || string(got) != string(want)):
		t.Errorf("%s %s = %q, %v; want %q", when, path, got, err, want)
	}
}

func TestSnapshotConfig_RestoresTheWalksOwnWritesAndKeepsAnotherProcesss(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	anchor := t.TempDir()
	loom := configengine.ConfigFile(anchor, "loom")
	retiredLocal := configengine.LocalFile(anchor, "tapestry")
	movedToLocal := configengine.LocalFile(anchor, "arras")
	override := configengine.LocalFile(anchor, "beam")
	marker := configengine.ReinterpretedMarker(anchor, dobbyengine.AutonomyLevelsReinterpretationID)
	stray := filepath.Join(configengine.ConfigDir(anchor), "stray.yaml")
	const oldLoom, oldRetired, oldStray = "code_max_bounces: 2\n", "plan:\n  timeout_min: 30\n", "kept: 1\n"
	writeConfigFile(t, loom, oldLoom)
	writeConfigFile(t, retiredLocal, oldRetired)
	writeConfigFile(t, stray, oldStray)

	prior, err := snapshotConfig(anchor)
	if err != nil {
		t.Fatalf("snapshotConfig() = %v; want nil", err)
	}
	for _, path := range []string{loom, retiredLocal, movedToLocal, override, marker, stray} {
		if _, covered := prior[path]; !covered {
			t.Errorf("snapshotConfig() covers no %s; want every file a reconcile under the anchor may write", path)
		}
	}

	writeConfigFile(t, loom, "code:\n  max_bounces: 2\n")
	if err := os.Remove(retiredLocal); err != nil {
		t.Fatalf("Remove(%q) = %v; want nil", retiredLocal, err)
	}
	writeConfigFile(t, movedToLocal, oldRetired)
	writeConfigFile(t, override, "autonomy: on\n")
	written := map[string][]byte{}
	for _, path := range []string{loom, retiredLocal, movedToLocal, override} {
		if err := snapshotFile(written, path); err != nil {
			t.Fatalf("snapshotFile(%q) = %v; want nil", path, err)
		}
	}
	writeConfigFile(t, marker, "")
	if err := os.Remove(stray); err != nil {
		t.Fatalf("Remove(%q) = %v; want nil", stray, err)
	}
	const operatorOverride = "autonomy: off\n"
	writeConfigFile(t, override, operatorOverride)

	if err := restoreConfig(ownWrites(prior, written)); err != nil {
		t.Fatalf("restoreConfig(ownWrites()) = %v; want nil", err)
	}

	for _, tt := range []struct {
		path string
		want []byte
	}{
		{loom, []byte(oldLoom)},
		{retiredLocal, []byte(oldRetired)},
		{movedToLocal, nil},
		{override, []byte(operatorOverride)},
		{marker, []byte{}},
		{stray, nil},
	} {
		assertConfigFile(t, tt.path, tt.want, "after restoring the walk's own writes,")
	}

	if err := restoreConfig(prior); err != nil {
		t.Fatalf("restoreConfig(prior) = %v; want nil", err)
	}

	for _, tt := range []struct {
		path string
		want []byte
	}{
		{override, nil},
		{marker, nil},
		{stray, []byte(oldStray)},
	} {
		assertConfigFile(t, tt.path, tt.want, "after restoring the whole snapshot,")
	}

	// The marker of the cell names goes with a restore, unless another process wrote beam.yaml.
	worktree := t.TempDir()
	beam := configengine.ConfigFile(worktree, "beam")
	cellMarker := configengine.ReinterpretedMarker(worktree, dobbyengine.AutonomyOffOnReinterpretationID)
	const rivalBeam = "autonomy_cells: {queue-move@off: operator}\n"
	writeConfigFile(t, beam, "autonomy_cells: {}\n")
	prior, err = snapshotConfig(worktree)
	if err != nil {
		t.Fatalf("snapshotConfig() = %v; want nil", err)
	}
	for _, tt := range []struct {
		rival      string
		wantMarker []byte
	}{
		{"", nil},
		{rivalBeam, []byte{}},
	} {
		writeConfigFile(t, cellMarker, "")
		written = map[string][]byte{}
		if err := snapshotFile(written, cellMarker); err != nil {
			t.Fatalf("snapshotFile(%q) = %v; want nil", cellMarker, err)
		}
		if tt.rival != "" {
			writeConfigFile(t, beam, tt.rival)
		}
		if err := restoreConfig(ownWritesKeepingCellMarker(prior, written, worktree)); err != nil {
			t.Fatalf("restoreConfig(ownWritesKeepingCellMarker()) = %v; want nil", err)
		}
		assertConfigFile(t, cellMarker, tt.wantMarker, "after a restore with another process's beam.yaml "+tt.rival+",")
	}
	assertConfigFile(t, beam, []byte(rivalBeam), "after the restores,")
}
