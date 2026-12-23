// planbaseline_test.go covers the plan baseline store over directories under t.TempDir().

package runplan

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins each stored copy's bytes under its own hash and an existing copy left unrewritten by a second store; the covering run test reads no stored copy
func TestStorePlanBaseline_ContentAddressed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	planDir := t.TempDir()
	fingerprintWriteFiles(t, planDir, map[string]string{"01-a.md": "alpha", "02-b.md": "beta"})
	hashes, err := PlanFileHashes(planDir)
	if err != nil {
		t.Fatal(err)
	}
	runDir := t.TempDir()
	if err := StorePlanBaseline(runDir, planDir, hashes); err != nil {
		t.Fatalf("StorePlanBaseline() error = %v", err)
	}
	for name, want := range map[string]string{"01-a.md": "alpha", "02-b.md": "beta"} {
		got, err := os.ReadFile(PlanBaselinePath(runDir, hashes[name]))
		if err != nil || string(got) != want {
			t.Errorf("stored copy of %s = %q, %v; want %q", name, got, err, want)
		}
	}
	entries, err := os.ReadDir(filepath.Join(runDir, PlanBaselineDirName))
	if err != nil || len(entries) != len(hashes) {
		t.Fatalf("store entries = %d, %v; want one per hash (%d)", len(entries), err, len(hashes))
	}

	path := PlanBaselinePath(runDir, hashes["01-a.md"])
	past := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	if err := StorePlanBaseline(runDir, planDir, hashes); err != nil {
		t.Fatalf("second StorePlanBaseline() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(past) {
		t.Errorf("modification time = %v; want unchanged %v", info.ModTime(), past)
	}
}

// TestStorePlanBaseline_RefusesBytesNotMatchingTheirHash proves a file edited after its hash was computed is refused.
// Nothing is stored under that hash.
func TestStorePlanBaseline_RefusesBytesNotMatchingTheirHash(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	planDir := t.TempDir()
	fingerprintWriteFiles(t, planDir, map[string]string{"01-a.md": "alpha"})
	hashes, err := PlanFileHashes(planDir)
	if err != nil {
		t.Fatal(err)
	}
	fingerprintWriteFiles(t, planDir, map[string]string{"01-a.md": "edited"})
	runDir := t.TempDir()

	err = StorePlanBaseline(runDir, planDir, hashes)
	if err == nil || !strings.Contains(err.Error(), "01-a.md") {
		t.Fatalf("StorePlanBaseline() error = %v; want a refusal naming 01-a.md", err)
	}
	if _, statErr := os.Stat(PlanBaselinePath(runDir, hashes["01-a.md"])); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("stored copy stat = %v; want none stored", statErr)
	}
}
