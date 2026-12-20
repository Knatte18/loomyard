// teardown_test.go covers the record NewWorktreeTeardown keeps of the session it abandoned.

package battenshed

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

// TestRecordAbandonedSession asserts the abandoned-session record is written when a session was abandoned.
// It also asserts that a teardown abandoning none clears the record, and that the Done path writes it.
//
//testtiming:keep pins the record's write, its clearing of a stale record and its write from the Done path, which the covering teardown tests never read
func TestRecordAbandonedSession(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	path := AbandonedSessionFile(scratchDir)

	recordAbandonedSession("Worktree-Teardown", "some-slug", "lym-some-slug", scratchDir)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read abandoned-session record: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "lym-some-slug" {
		t.Errorf("abandoned-session record = %q; want %q", got, "lym-some-slug")
	}

	recordAbandonedSession("Worktree-Teardown", "some-slug", "", scratchDir)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("os.Stat(%s) after a teardown that abandoned nothing = %v; want the stale record cleared", path, err)
	}

	// Clearing an already-absent record is a no-op, never a reported failure.
	recordAbandonedSession("Worktree-Teardown", "some-slug", "", scratchDir)

	// The producer's own Done path writes the record.
	producerScratchDir := t.TempDir()
	deps := TeardownDeps{
		Shutdown: func(ctx context.Context) (string, error) { return "lym-abandoned", nil },
		Remove:   func(ctx context.Context) error { return nil },
	}
	var released bool
	producer := NewWorktreeTeardown("Worktree-Teardown", "some-slug", deps, fakePrimeLock("/lock/free/path", true, nil, nil, &released), producerScratchDir)

	shedfake.RequireOutcome(t, producer, shedengine.Done)
	data, err = os.ReadFile(AbandonedSessionFile(producerScratchDir))
	if err != nil {
		t.Fatalf("read abandoned-session record after a Done teardown: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "lym-abandoned" {
		t.Errorf("abandoned-session record = %q; want %q", got, "lym-abandoned")
	}
}
