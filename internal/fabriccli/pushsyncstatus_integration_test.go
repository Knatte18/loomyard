// pushsyncstatus_integration_test.go drives the fabric CLI's push, sync, status, unwire and add verbs over one hub.
// It also drives `SyncStatusLine`.
// It covers the idle interval the sync field shows and the failed-push records `status` prints;
// the bypass push, the prime's and a task pair's push, and the push a held teardown lock skips;
// and, with FABRIC_SKIP_PUSH set, the env-to-SyncOptions mapping, the sync pathspec and the push spawns of sync and add.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"bytes"
	"errors"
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
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCommand_PushAndSyncFlow runs the push, sync and status checks and the sync field check over one hub.
// It is serial, since three of its steps touch process-wide state.
// The bypass push step asserts where the trace sink points, and a later group sets FABRIC_SKIP_PUSH.
// The add step swaps the pair-push seam.
// Steps run in this order.
// The sync field step restores the fabric config and the ledger entry it changes,
// so the steps after it start from a hub with no owed landing and no failed-push record.
// The task pair's push and unwire alone copies a hub of its own.
// The steps with pushes skipped come last and rewrite the weft placeholder file, so each commit differs from the last.
func TestCommand_PushAndSyncFlow(t *testing.T) {
	tiergate.Require(t, 1)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	t.Cleanup(func() { logger.SetDurableSinkDir("") })
	prime := h.PrimeWorktree()
	// lockedPair is added with its push in the foreground, and later syncs with pushes skipped.
	const lockedPair = "locked-pair"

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
			if got := fabriccli.SyncStatusLine(h.Path, time.Now()); got != want {
				t.Errorf("SyncStatusLine() = %q; want %q", got, want)
			}
		}

		requireLine("sync: 0m · 42s")

		err := pushledger.Update(h.Path, pushledger.LandingKey, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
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

	// With an unpushed records commit, a --warp-path/--weft-path bypass push run from the board worktree exits 0.
	// Both bare upstreams then sit at their local checkout's HEAD, and the trace sink points at the hub's logs directory.
	// A real forked push child cannot be observed from a test binary, since it would re-exec the test binary.
	// The synchronous bypass handler that the child runs is the deterministic proof that a supplied path is pushed.
	t.Run("BypassPushAdvancesBothUpstreamsAndPointsTheTraceSinkAtItsHub", func(t *testing.T) {
		gitkit.CommitFile(t, h.PrimeRecords(), filepath.Join(lymdirs.LymDirName, "placeholder"), "bypass push test", "weft bypass push")
		// The prime pair's weft branch: a real hub's weft bare also carries the board's own "main" branch,
		// and its default HEAD may not name the prime pair's branch.
		weftBranch := gitkit.CurrentBranch(t, h.PrimeRecords())
		wantWeftSHA := gitkit.RevParse(t, h.PrimeRecords(), "HEAD")
		wantWarpSHA := gitkit.RevParse(t, prime, "HEAD")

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
		if got := gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+weftBranch); got != wantWeftSHA {
			t.Errorf("weft bare %s = %s; want %s (the unpushed commit was not pushed)", weftBranch, got, wantWeftSHA)
		}
		if got := gitkit.RevParse(t, h.CodeBare, "HEAD"); got != wantWarpSHA {
			t.Errorf("warp bare HEAD = %s; want %s", got, wantWarpSHA)
		}
		if got, want := logger.TraceDir(), fabriclayout.HubLogsDir(h.Path); got != want {
			t.Errorf("trace sink after bypass push = %q; want the test hub's %q", got, want)
		}
	})

	// With an unpushed commit on the prime's code branch, "lym fabric push" from the prime exits 0.
	// It pushes the records side and leaves the code branch on its bare unchanged, naming it in code_push_skipped.
	t.Run("PrimePushReportsItsUnpushedCodeBranchAndPushesRecords", func(t *testing.T) {
		warpBranch := gitkit.CurrentBranch(t, prime)
		warpBareBefore := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+warpBranch)

		gitkit.CommitFile(t, prime, "local-only.txt", "local\n", "local warp work")
		gitkit.CommitFile(t, h.PrimeRecords(), filepath.Join(lymdirs.LymDirName, "weft-after-skip.txt"), "weft\n", "weft after skip")
		weftBranch := gitkit.CurrentBranch(t, h.PrimeRecords())

		code, output := runFabric(t, prime, "push")
		if code != 0 {
			t.Fatalf("Execute(push) from the prime = %d; want 0\noutput: %s", code, output)
		}
		env := envelope.RequireOK(t, output)
		if skipped, _ := env.Raw["code_push_skipped"].(string); !strings.Contains(skipped, warpBranch) {
			t.Errorf("code_push_skipped = %q; want it to name branch %q", skipped, warpBranch)
		}
		if got, want := gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+weftBranch), gitkit.RevParse(t, h.PrimeRecords(), "HEAD"); got != want {
			t.Errorf("weft bare %s = %s; want %s (the records side must be pushed)", weftBranch, got, want)
		}
		if got := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+warpBranch); got != warpBareBefore {
			t.Errorf("warp bare %s = %s; want unchanged %s (the prime's code side is never pushed)", warpBranch, got, warpBareBefore)
		}
	})

	// A pair's teardown lock held exclusive, as a removal holds it, makes `push` push nothing and say why.
	// The add verb's own pair push runs in the foreground here (see testmain_test.go).
	// Origin therefore holds the pair's weft branch before the new records commit.
	// A later step syncs the pair this step adds, so a failure here ends the flow.
	if !t.Run("PushSkippedWhileTeardownLockHeld", func(t *testing.T) {
		if code, output := runFabric(t, prime, "add", lockedPair); code != 0 {
			t.Fatalf("Execute(add) = %d; want 0\noutput: %s", code, output)
		}
		weftBranch := fabriclayout.RecordsBranchName(lockedPair)
		tipBefore := gitkit.RevParse(t, h.RecordsBare, weftBranch)
		gitkit.CommitFile(t, h.PairRecordsSibling(lockedPair), "held.txt", "held\n", "records work while the lock is held")

		lockPath := fabriclayout.TeardownLockPath(h.Path, lockedPair)
		if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
			t.Fatalf("mkdir the teardown lock dir: %v", err)
		}
		held, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("hold the teardown lock exclusive: %v", err)
		}
		t.Cleanup(func() { _ = held.Release() })

		code, output := runFabric(t, h.PairCodeWorktree(lockedPair), "push")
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
	}) {
		return
	}

	// With unpushed commits on both sides of a task pair, "lym fabric push" run from the pair's code worktree exits 0.
	// Both bare upstreams sit at their local checkout's HEAD, and nothing is reported as skipped.
	// Bare "lym fabric unwire" in the pair then exits 0 with "applied":false and no mutation.
	// "unwire --apply" then reports "applied":true, and removing the unwired pair exits 0.
	// The unwire keeps git ignoring the prime's `.lym`, a real directory by then.
	// The step copies a hub of its own that already holds the pair, so the later steps never see it.
	t.Run("PushAndUnwireATaskPair", func(t *testing.T) {
		const slug = hubforge.TemplatePairSlug
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{slug}})
		pairWarp, pairWeft := h.PairCodeWorktree(slug), h.PairRecordsSibling(slug)
		gitkit.CommitFile(t, pairWarp, "warp-push.txt", "warp\n", "warp push")
		gitkit.CommitFile(t, pairWeft, filepath.Join(lymdirs.LymDirName, "weft-push.txt"), "weft\n", "weft push")

		warpBranch := gitkit.CurrentBranch(t, pairWarp)
		weftBranch := gitkit.CurrentBranch(t, pairWeft)
		wantWeftSHA := gitkit.RevParse(t, pairWeft, "HEAD")
		wantWarpSHA := gitkit.RevParse(t, pairWarp, "HEAD")

		code, output := runFabric(t, pairWarp, "push")
		if code != 0 {
			t.Fatalf("Execute(push) = %d; want 0\noutput: %s", code, output)
		}
		env := envelope.RequireOK(t, output)
		if _, skipped := env.Raw["code_push_skipped"]; skipped {
			t.Errorf("push envelope carries code_push_skipped in a task pair: %s", output)
		}
		if got := gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+weftBranch); got != wantWeftSHA {
			t.Errorf("weft bare %s = %s; want %s (the weft side was not pushed)", weftBranch, got, wantWeftSHA)
		}
		if got := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+warpBranch); got != wantWarpSHA {
			t.Errorf("warp bare %s = %s; want %s (the warp side was not pushed)", warpBranch, got, wantWarpSHA)
		}

		code, output = runFabric(t, pairWarp, "unwire")
		if code != 0 {
			t.Fatalf("Execute(unwire) = %d; want 0\noutput: %s", code, output)
		}
		env = envelope.RequireOK(t, output)
		if applied, present := env.Raw["applied"]; !present || applied != false {
			t.Errorf("bare unwire envelope applied = %v (present %v); want false\noutput: %s", applied, present, output)
		}
		if mutations, _ := env.Raw["mutations"].([]any); len(mutations) != 0 {
			t.Errorf("bare unwire envelope mutations = %v; want none\noutput: %s", mutations, output)
		}

		primeDotLym := filepath.Join(h.PrimeWorktree(), lymdirs.DotLymDirName)
		if err := fslink.Remove(primeDotLym); err != nil {
			t.Fatalf("remove link %s: %v", primeDotLym, err)
		}
		if err := os.Mkdir(primeDotLym, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", primeDotLym, err)
		}
		if err := os.WriteFile(filepath.Join(primeDotLym, "record"), []byte("record\n"), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		code, output = runFabric(t, pairWarp, "unwire", "--apply")
		if code != 0 {
			t.Fatalf("Execute(unwire --apply) = %d; want 0\noutput: %s", code, output)
		}
		if applied, _ := envelope.RequireOK(t, output).Raw["applied"].(bool); !applied {
			t.Errorf("unwire --apply envelope applied = false; want true\noutput: %s", output)
		}
		if status := strings.TrimSpace(gitkit.GitStatusPorcelain(t, h.PrimeWorktree())); status != "" {
			t.Errorf("prime git status --porcelain after the pair's unwire = %q; want empty", status)
		}

		if code, output := runFabric(t, h.PrimeWorktree(), "remove", slug); code != 0 {
			t.Fatalf("Execute(remove) of the unwired pair = %d; want 0\noutput: %s", code, output)
		}
	})

	// FABRIC_SKIP_PUSH stops the detached push child from doing any network work:
	// SpawnDetachedPush checks it before it spawns the child.
	t.Run("WithPushesSkipped", func(t *testing.T) {
		t.Setenv("FABRIC_SKIP_PUSH", "1")
		weftConfigFile := filepath.Join(h.WeftBase, lymdirs.LymDirName, "placeholder")

		// The CLI edge maps FABRIC_SKIP_PUSH to SyncOptions on the push verb.
		if !t.Run("PushPushesNothing", func(t *testing.T) {
			if err := os.WriteFile(weftConfigFile, []byte("modified"), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			weftBranch := gitkit.CurrentBranch(t, h.PrimeRecords())
			weftBareBefore := gitOutputCLI(t, h.RecordsBare, "for-each-ref", "refs/heads/"+weftBranch)
			warpBareBefore := gitkit.RevParse(t, h.CodeBare, "HEAD")

			code, output := runFabric(t, prime, "push")
			if code != 0 {
				t.Fatalf("Execute(push) = %d; want 0\noutput: %s", code, output)
			}
			envelope.RequireOK(t, output)

			if got := gitOutputCLI(t, h.RecordsBare, "for-each-ref", "refs/heads/"+weftBranch); got != weftBareBefore {
				t.Errorf("weft bare %s = %s; want %s (FABRIC_SKIP_PUSH must push nothing)", weftBranch, got, weftBareBefore)
			}
			if got := gitkit.RevParse(t, h.CodeBare, "HEAD"); got != warpBareBefore {
				t.Errorf("warp bare HEAD = %s; want %s (FABRIC_SKIP_PUSH must push nothing)", got, warpBareBefore)
			}
		}) {
			return
		}

		// The repo-wide fabric.yaml names only "_extra" as its pathspec, so "lym fabric sync" must still commit _lym content.
		// The sync pathspec is built from fabricengine.PathspecNames, which always contains "_lym".
		// It is never built from the raw Config.Dirs(), which would silently drop _lym.
		// A miss here is silent, not loud.
		// In the prime, sync hands the detached child the records side alone, so the record holds a single push_spawned entry.
		t.Run("SyncStillCommitsLym_WhenRepoWidePathspecNamesOnlyAnotherPath", func(t *testing.T) {
			hubforge.SeedFabricConfig(t, h, "branch_prefix: \"\"\npathspec: _extra\n")
			if err := os.WriteFile(weftConfigFile, []byte("modified for sync regression"), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			code, output := runFabric(t, prime, "sync")
			if code != 0 {
				t.Fatalf("Execute(sync) = %d; want 0\noutput: %s", code, output)
			}
			if got := pushSpawnedTargets(envelope.RequireOK(t, output)); len(got) != 1 {
				t.Errorf("push_spawned targets = %v; want exactly the records side\noutput: %s", got, output)
			}

			tracked := strings.TrimSpace(gitOutputCLI(t, h.PrimeRecords(), "log", "-1", "--name-only", "--pretty=format:"))
			if !strings.Contains(tracked, filepath.ToSlash(filepath.Join(lymdirs.LymDirName, "placeholder"))) {
				t.Errorf("HEAD commit on %s does not touch %s; want the sync-built pathspec to still cover _lym even though the repo-wide config names only _extra\nfiles: %s", h.PrimeRecords(), lymdirs.LymDirName, tracked)
			}
		})

		// In a task pair, sync hands the detached child both sides, one push_spawned entry each.
		t.Run("SyncInATaskPairSpawnsBothSides", func(t *testing.T) {
			pairLym := filepath.Join(h.PairRecordsSibling(lockedPair), lymdirs.LymDirName)
			if err := os.MkdirAll(pairLym, 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(filepath.Join(pairLym, "placeholder"), []byte("modified in the pair"), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			code, output := runFabric(t, h.PairCodeWorktree(lockedPair), "sync")
			if code != 0 {
				t.Fatalf("Execute(sync) = %d; want 0\noutput: %s", code, output)
			}
			if got := pushSpawnedTargets(envelope.RequireOK(t, output)); len(got) != 2 {
				t.Errorf("push_spawned targets = %v; want one entry per side (code and records)\noutput: %s", got, output)
			}
		})

		// "add" reports one push_spawned entry per side of the new pair.
		// A failed spawn is a push_error that leaves the verb ok and the pair whole.
		t.Run("AddSpawnsThePairPushAndReportsAFailedSpawnWithoutFailing", func(t *testing.T) {
			spawnErr := errors.New("spawn refused")
			tests := []struct {
				name         string
				slug         string
				spawnErr     error
				wantTargets  int
				wantPushFail bool
			}{
				{name: "SpawnSucceeds", slug: "add-spawn-ok-pair", wantTargets: 2},
				{name: "SpawnFails", slug: "add-spawn-fails-pair", spawnErr: spawnErr, wantPushFail: true},
			}
			for _, tt := range tests {
				var spawnedAt []*lymcwd.Location
				previous := fabriccli.SetPairPushForTest(func(l *lymcwd.Location) error {
					spawnedAt = append(spawnedAt, l)
					return tt.spawnErr
				})
				code, output := runFabric(t, prime, "add", tt.slug)
				fabriccli.SetPairPushForTest(previous)
				if code != 0 {
					t.Fatalf("%s: Execute(add) = %d; want 0\noutput: %s", tt.name, code, output)
				}
				result := envelope.RequireOK(t, output)

				if len(spawnedAt) != 1 || spawnedAt[0].WorktreePath() != h.PairCodeWorktree(tt.slug) {
					t.Errorf("%s: spawned pairs = %v; want exactly the new pair at %s", tt.name, spawnedAt, h.PairCodeWorktree(tt.slug))
				}
				targets := pushSpawnedTargets(result)
				if len(targets) != tt.wantTargets {
					t.Errorf("%s: push_spawned targets = %v; want %d\noutput: %s", tt.name, targets, tt.wantTargets, output)
				}
				// The record names each target relative to the hub.
				if tt.wantTargets > 0 && (!targets[filepath.Base(h.PairCodeWorktree(tt.slug))] || !targets[filepath.Base(h.PairRecordsSibling(tt.slug))]) {
					t.Errorf("%s: push_spawned targets = %v; want the code and records worktrees", tt.name, targets)
				}
				pushError, hasPushError := result.Raw["push_error"].(string)
				if hasPushError != tt.wantPushFail || (tt.wantPushFail && pushError != spawnErr.Error()) {
					t.Errorf("%s: push_error = %q (present %v); want present %v carrying %q\noutput: %s", tt.name, pushError, hasPushError, tt.wantPushFail, spawnErr.Error(), output)
				}
				if _, err := os.Stat(h.PairCodeWorktree(tt.slug)); err != nil {
					t.Errorf("%s: the pair's code worktree is gone: %v", tt.name, err)
				}
			}
		})
	})
}

// pushSpawnedTargets returns the targets of the push_spawned entries in an envelope's mutation record.
func pushSpawnedTargets(result envelope.Envelope) map[string]bool {
	targets := map[string]bool{}
	mutations, _ := result.Raw["mutations"].([]any)
	for _, raw := range mutations {
		entry, _ := raw.(map[string]any)
		if entry["kind"] == string(fabriclayout.KindPushSpawned) {
			target, _ := entry["target"].(string)
			targets[target] = true
		}
	}
	return targets
}
