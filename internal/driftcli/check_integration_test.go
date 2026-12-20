//go:build !windows

// check_integration_test.go drives the built `lym drift check` in a hubforge hub pair.
// It covers the current capture the verb takes and the unexpected cell and findings it prints.

package driftcli_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// checkDriftYAML is a hub drift.yaml whose capture command writes one changed value into the directory it is told.
const checkDriftYAML = `capture:
  command: |
    mkdir -p {baseline_dir} && echo "value: new" > {baseline_dir}/profile.txt
  timeout_min: 1
`

// snapshotTree returns every regular file under dir by its relative path and content.
func snapshotTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files[relative] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// entryCount returns how many entries dir holds, and zero while it does not exist.
func entryCount(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return len(entries)
}

// TestCheck_PrintsTheUnexpectedCell covers a check past Drift-Expect.
// Its current capture changes a value nothing expects.
// The verb takes a scratch capture and prints the changed cell with its case, old value and new value.
// Its findings text names the case and both values too.
// It leaves the tracked drift files unchanged.
func TestCheck_PrintsTheUnexpectedCell(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	bin := lymbin.Build(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{pairSlug}})
	testmain.KillPushersOnCleanup(t, h.Path)
	pair := h.PairCodeWorktree(pairSlug)
	loc, err := lymcwd.Resolve(pair)
	if err != nil {
		t.Fatal(err)
	}
	paths := driftengine.NewPaths(loc.AnchorPath())

	writeDriftConfig(t, h, checkDriftYAML)
	if err := shedrun.WriteSeed(loc, shedrun.SelfRunID, shedrun.Seed{Recipe: shedrun.RecipeDarn, Driver: shedrun.DriverGo}); err != nil {
		t.Fatal(err)
	}
	if err := driftengine.WriteCapture(paths, driftengine.CaptureRecord{State: driftengine.CapturePassed, Head: "baseline-head"}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.BaselineDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.BaselineDir, "profile.txt"), []byte("value: old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeRunStatus(t, loc, "Drift-Verify", shedengine.StateRunning)
	err = driftengine.UpdateScope(paths, func(cur driftengine.ScopeRecord, _ bool) (driftengine.ScopeRecord, error) {
		cur.Scope, cur.Diff, cur.AwaitedAt = driftengine.ScopeFull, driftengine.DiffLines, time.Now().UTC().Format(time.RFC3339)
		return cur, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	captures := entryCount(t, paths.CurrentDir)
	before := snapshotTree(t, filepath.Dir(paths.Scope))

	env := lymRun(t, bin, pair, "check")
	if !env.OK {
		t.Fatalf("lym drift check: %s", env.Error)
	}

	if after := snapshotTree(t, filepath.Dir(paths.Scope)); !reflect.DeepEqual(after, before) {
		t.Errorf("tracked drift files after the check = %v; want them unchanged from %v", after, before)
	}
	body, _ := env.Raw["check"].(map[string]any)
	unexpected, _ := body["unexpected"].([]any)
	if len(unexpected) != 1 {
		t.Fatalf("unexpected = %v; want the one changed cell", body["unexpected"])
	}
	cell, _ := unexpected[0].(map[string]any)
	if cell["kind"] != "changed" || cell["case"] != "profile.txt" || cell["old"] != "value: old" || cell["new"] != "value: new" {
		t.Errorf("unexpected cell = %v; want a changed cell of profile.txt from %q to %q", cell, "value: old", "value: new")
	}
	findings, _ := body["findings"].(string)
	for _, want := range []string{`"profile.txt"`, `old "value: old"`, `new "value: new"`} {
		if !strings.Contains(findings, want) {
			t.Errorf("findings = %q; want it to name %s", findings, want)
		}
	}
	if entryCount(t, paths.CurrentDir) == captures {
		t.Errorf("current capture directory holds %d entries after the check; want a scratch capture added", captures)
	}
}
