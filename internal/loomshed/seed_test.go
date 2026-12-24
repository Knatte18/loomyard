// seed_test.go covers the status file Seed writes and its refusal to replace an existing one.

package loomshed

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins the exact seeded status and product payload
func TestSeed_WritesExpectedStatus(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// lockRel is the lock file's path under the test directory;
		// a nested one has a parent directory that does not exist yet.
		lockRel string
	}{
		{"existing lock parent directory", "status.json.lock"},
		{"missing lock parent directory", filepath.Join("nested-lock-dir", "status.json.lock")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			checkSeedWritesExpectedStatus(t, tt.lockRel)
		})
	}
}

// checkSeedWritesExpectedStatus seeds a status file in a temporary directory, with its lock at lockRel under it,
// and reports an error on t where the file differs from the expected status and product payload.
func checkSeedWritesExpectedStatus(t *testing.T, lockRel string) {
	t.Helper()
	dir := t.TempDir()
	statusPath := filepath.Join(dir, "status.json")
	statusLockPath := filepath.Join(dir, lockRel)

	if err := Seed(statusPath, statusLockPath, "my-slug", "my-parent"); err != nil {
		t.Fatalf("Seed() error = %v; want nil", err)
	}

	data, err := os.ReadFile(statusPath)
	if err != nil {
		t.Fatalf("read status file: %v", err)
	}

	var got shedengine.Status
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal status file: %v", err)
	}

	if got.CurrentProducer != "" {
		t.Errorf("CurrentProducer = %q; want empty, the run's start", got.CurrentProducer)
	}
	if got.State != shedengine.StateRunning {
		t.Errorf("State = %q; want %q", got.State, shedengine.StateRunning)
	}
	if got.History == nil || len(got.History) != 0 {
		t.Errorf("History = %#v; want an empty non-nil slice", got.History)
	}
	if got.PauseRequested {
		t.Errorf("PauseRequested = true; want false")
	}

	var product loomengine.Status
	if err := json.Unmarshal(got.Product, &product); err != nil {
		t.Fatalf("unmarshal product payload: %v", err)
	}
	if product.Slug != "my-slug" {
		t.Errorf("product.Slug = %q; want %q", product.Slug, "my-slug")
	}
	if product.Parent != "my-parent" {
		t.Errorf("product.Parent = %q; want %q", product.Parent, "my-parent")
	}
	if product.StartSha != nil {
		t.Errorf("product.StartSha = %v; want nil", *product.StartSha)
	}
}

//testtiming:keep pins that a second Seed leaves the first file untouched and returns ErrSeedExists, which its covering tests do not assert
func TestSeed_RefusesExistingFile(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	statusPath := filepath.Join(dir, "status.json")
	statusLockPath := filepath.Join(dir, "status.json.lock")

	if err := Seed(statusPath, statusLockPath, "my-slug", "my-parent"); err != nil {
		t.Fatalf("first Seed() error = %v; want nil", err)
	}

	before, err := os.ReadFile(statusPath)
	if err != nil {
		t.Fatalf("read status file after first seed: %v", err)
	}

	err = Seed(statusPath, statusLockPath, "other-slug", "other-parent")
	if err == nil {
		t.Fatal("second Seed() error = nil; want a non-nil refusal error")
	}
	if !errors.Is(err, ErrSeedExists) {
		t.Errorf("second Seed() error = %v; want errors.Is(err, ErrSeedExists)", err)
	}

	after, err := os.ReadFile(statusPath)
	if err != nil {
		t.Fatalf("read status file after second seed attempt: %v", err)
	}
	if string(before) != string(after) {
		t.Errorf("status file changed after a refused second Seed():\nbefore: %s\nafter:  %s", before, after)
	}
}

func TestSeed_RefusesUndecodableFileAsExists(t *testing.T) {
	tiergate.Require(t, 0)
	// A status file that is present but cannot be decoded still exists, so it must not surface as a decode error:
	// that would stop `lym loom start` before it spawns a driver,
	// and the decode failure is for the driver's own read of the file to diagnose.
	tests := []struct {
		name    string
		content string
	}{
		{name: "malformed JSON", content: `{ "current_producer": "Discussion-Write", "state": "run`},
		{name: "not JSON at all", content: `THIS IS NOT JSON AT ALL {{{`},
		{name: "decodable file with an unknown top-level field, still refused as existing", content: `{"current_producer":"Preflight","state":"running","history":[],"__unknown__":true}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			statusPath := filepath.Join(dir, "status.json")
			statusLockPath := filepath.Join(dir, "status.json.lock")
			if err := os.WriteFile(statusPath, []byte(tt.content), 0o644); err != nil {
				t.Fatalf("write poisoned status fixture: %v", err)
			}

			err := Seed(statusPath, statusLockPath, "my-slug", "my-parent")
			if err == nil {
				t.Fatal("Seed() error = nil; want a non-nil refusal for a present-but-undecodable file")
			}
			if !errors.Is(err, ErrSeedExists) {
				t.Errorf("Seed() error = %v; want errors.Is(err, ErrSeedExists) so the bootstrap tolerates it and the driver's own read gate diagnoses the decode failure", err)
			}

			after, rerr := os.ReadFile(statusPath)
			if rerr != nil {
				t.Fatalf("read status file after refused Seed: %v", rerr)
			}
			if string(after) != tt.content {
				t.Errorf("status file changed after a refused Seed():\nbefore: %s\nafter:  %s — a corrupt file must be left untouched (it may be the only forensic record)", tt.content, after)
			}
		})
	}
}
