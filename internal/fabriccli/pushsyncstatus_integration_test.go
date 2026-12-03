// pushsyncstatus_integration_test.go drives the fabric CLI's push, status and sync-status verbs over one hub.
// It covers the idle interval `sync-status` prints and the failed-push records `status` prints.
// It also covers the bypass push, and the push a held teardown lock skips.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCommand_PushStatusAndSyncStatusFlow runs the push, status and sync-status checks over one hub.
// It is serial: the bypass push step asserts where the process-wide trace sink points,
// and a parallel test's verb would repoint the sink between the push and the read.
// Steps run in this order.
// The sync-status step restores the fabric config and the ledger entry it changes,
// so the steps after it start from a hub with no owed landing and no failed-push record.
// The last step adds a pair, which no earlier step needs.
func TestCommand_PushStatusAndSyncStatusFlow(t *testing.T) {
	tiergate.Require(t, 1)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	t.Cleanup(func() { logger.SetDurableSinkDir("") })
	prime := h.PrimeWorktree()

	// The field takes its idle interval from the hub's config, and an unreadable ledger prints a placeholder.
	t.Run("SyncStatusTakesItsIntervalFromTheConfig", func(t *testing.T) {
		configPath := configengine.ConfigFile(h.BoardDir(), "fabric")
		original, readErr := os.ReadFile(configPath)
		t.Cleanup(func() {
			if readErr == nil {
				_ = os.WriteFile(configPath, original, 0o644)
			} else {
				_ = os.Remove(configPath)
			}
		})
		entry := filepath.Clean(pushledger.EntryPath(h.Path, pushledger.LandingKey))
		t.Cleanup(func() { _ = os.Remove(entry) })

		config := strings.Replace(fabricengine.ConfigTemplate(), "push_interval_s: 60", "push_interval_s: 42", 1)
		if err := os.WriteFile(configPath, []byte(config), 0o644); err != nil {
			t.Fatalf("write the fabric config: %v", err)
		}
		requireLine := func(want string) {
			t.Helper()
			code, out := runFabric(t, prime, "sync-status", "--hub", h.Path)
			if code != 0 || out != want+"\n" {
				t.Errorf("sync-status = %d, %q; want 0 and %q", code, out, want+"\n")
			}
		}

		requireLine("sync: 0m · 42s")

		err := pushledger.Update(h.Path, pushledger.LandingKey, time.Now(), func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
			return pushledger.Entry{FirstOwed: time.Now(), IntervalS: 120}, true, nil
		})
		if err != nil {
			t.Fatalf("pushledger.Update() = %v", err)
		}
		requireLine("sync: 0m · 120s")

		if err := os.WriteFile(entry, []byte("not json"), 0o644); err != nil {
			t.Fatalf("corrupt the ledger entry: %v", err)
		}
		requireLine("sync: ?")
	})

	t.Run("StatusPrintsOutstandingFailedPushes", func(t *testing.T) {
		code, out := runFabric(t, prime, "status")
		if code != 0 {
			t.Fatalf("status = %d; want 0\noutput: %s", code, out)
		}
		none := envelope.RequireOK(t, out)
		if rows, isArray := none.Raw["failed_pushes"].([]any); !isArray || len(rows) != 0 {
			t.Errorf("failed_pushes with no record = %v; want an empty array", none.Raw["failed_pushes"])
		}

		record := fabriclayout.FailedPush{
			Repo:     "code",
			RepoPath: prime,
			Branch:   "feature/x",
			Class:    fabriclayout.PushFailureAuth,
			Error:    "permission denied",
		}
		if err := fabricengine.RecordPushFailure(h.Location.HubPath, record, time.Now()); err != nil {
			t.Fatalf("RecordPushFailure: %v", err)
		}

		code, out = runFabric(t, prime, "status")
		if code != 0 {
			t.Fatalf("status = %d; want 0\noutput: %s", code, out)
		}
		withRecord := envelope.RequireOK(t, out)
		rows, _ := withRecord.Raw["failed_pushes"].([]any)
		if len(rows) != 1 {
			t.Fatalf("failed_pushes = %v; want the one record", withRecord.Raw["failed_pushes"])
		}
		row, _ := rows[0].(map[string]any)
		for key, want := range map[string]any{"repo": "code", "branch": "feature/x", "class": "auth", "error": "permission denied", "count": float64(1)} {
			if row[key] != want {
				t.Errorf("failed_pushes row %s = %v; want %v", key, row[key], want)
			}
		}
		if wayForward, _ := row["way_forward"].(string); !strings.Contains(wayForward, "permission to push feature/x") || !strings.Contains(wayForward, "lym fabric push") {
			t.Errorf("failed_pushes way_forward = %q; want the auth way forward naming the branch and the push step", wayForward)
		}
	})

	// A bypass push run from the board worktree points the trace sink at the hub's logs directory.
	t.Run("BypassPushPointsTheTraceSinkAtItsHub", func(t *testing.T) {
		var out bytes.Buffer
		exitCode := clihelp.ExecuteIn(fabriccli.Command(), h.BoardDir(), &out, []string{
			"--warp-path", prime,
			"--weft-path", h.PrimeRecords(),
			"push",
		})
		if exitCode != 0 {
			t.Fatalf("Execute bypass push = %d; want 0\noutput: %s", exitCode, out.String())
		}

		envelope.RequireOK(t, out.String())
		if got, want := logger.TraceDir(), fabriclayout.HubLogsDir(h.Path); got != want {
			t.Errorf("trace sink after bypass push = %q; want the test hub's %q", got, want)
		}
	})

	// A pair's teardown lock held exclusive, as a removal holds it, makes `push` push nothing and say why.
	// The add verb's own pair push runs in the foreground here (see testmain_test.go).
	// Origin therefore holds the pair's weft branch before the new records commit.
	t.Run("PushSkippedWhileTeardownLockHeld", func(t *testing.T) {
		const slug = "push-skipped-pair"
		if code, output := runFabric(t, prime, "add", slug); code != 0 {
			t.Fatalf("Execute(add) = %d; want 0\noutput: %s", code, output)
		}
		weftBranch := fabriclayout.RecordsBranchName(slug)
		tipBefore := gitkit.RevParse(t, h.RecordsBare, weftBranch)
		gitkit.CommitFile(t, h.PairRecordsSibling(slug), "held.txt", "held\n", "records work while the lock is held")

		lockPath := fabriclayout.TeardownLockPath(h.Path, slug)
		if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
			t.Fatalf("mkdir the teardown lock dir: %v", err)
		}
		held, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("hold the teardown lock exclusive: %v", err)
		}
		t.Cleanup(func() { _ = held.Release() })

		code, output := runFabric(t, h.PairCodeWorktree(slug), "push")
		if code != 0 {
			t.Fatalf("Execute(push) = %d; want 0\noutput: %s", code, output)
		}
		result := envelope.RequireOK(t, output)
		if skipped, _ := result.Raw["push_skipped"].(string); skipped == "" {
			t.Errorf("push_skipped = %v; want the reason text\noutput: %s", result.Raw["push_skipped"], output)
		}
		if got := gitkit.RevParse(t, h.RecordsBare, weftBranch); got != tipBefore {
			t.Errorf("origin weft tip = %s; want unchanged %s", got, tipBefore)
		}
	})
}
