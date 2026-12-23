// start_test.go drives the pusher's start conditions over a starter built from fake reads and a fake spawn.
// It also drives the ledger pruning and the start of a pusher in a process hosting its pushers.

package runpusher

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// startFake holds what the fake reads answer and records what the starter read and spawned.
type startFake struct {
	skipped  bool
	gone     bool
	lockFree bool
	stands   bool
	// paused is a Bolt hold of the run, and runPaused a pause of the run, its own or the hub's.
	paused    bool
	runPaused bool
	marked    bool
	ahead     bool
	// review is whether the pair stands over another author's branch.
	review bool
	// failing names the read that fails: gone, lock, stands, paused, marked, ahead or spawn.
	failing string
	reads   []string
	spawned []spawnRequest
}

var errFakeRead = errors.New("fake read failed")

// starter builds the starter over the fake.
func (f *startFake) starter() starter {
	read := func(name string, answer bool) (bool, error) {
		f.reads = append(f.reads, name)
		if f.failing == name {
			return false, errFakeRead
		}
		return answer, nil
	}
	return starter{
		skipped: func() bool { return f.skipped },
		pairGone: func(Target) (bool, error) {
			if f.failing == "gone" {
				return false, errFakeRead
			}
			return f.gone, nil
		},
		neverPushed:       func(Target) (bool, error) { return f.review, nil },
		lockFree:          func(string) (bool, error) { return read("lock", f.lockFree) },
		refusedPushStands: func(Target) (bool, error) { return read("stands", f.stands) },
		pause: func(Target) (pauseState, error) {
			held, err := read("paused", f.paused)
			return pauseState{holds: held, runPaused: held || f.runPaused}, err
		},
		handedOver: func(Target) (bool, error) { return read("marked", f.marked) },
		ahead:      func(Target) (bool, error) { return read("ahead", f.ahead) },
		spawn: func(t Target) error {
			if f.failing == "spawn" {
				return errFakeRead
			}
			f.spawned = append(f.spawned, pusherRequest(t))
			return nil
		},
	}
}

// startTargets are the targets the rows of TestStart pick from, over one hub.
type startTargets struct {
	pair, prime, board, landing Target
}

func targetsOfHub(hub string) startTargets {
	prime := &lymcwd.Location{HubPath: hub, WorktreeName: "prime"}
	pair := &lymcwd.Location{HubPath: hub, WorktreeName: "pair-slug"}
	return startTargets{
		pair:    Target{Location: pair, Slug: "pair-slug", Pair: true},
		prime:   Target{Location: prime},
		board:   BoardTarget(prime),
		landing: LandingTarget(prime),
	}
}

// TestStart covers when a pusher is spawned, what the spawn carries and the ledger entry StartIfAhead keeps.
func TestStart(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	pick := func(name string) func(startTargets) Target {
		return func(targets startTargets) Target {
			return map[string]Target{"pair": targets.pair, "prime": targets.prime, "board": targets.board, "landing": targets.landing}[name]
		}
	}
	// request builds the spawn the named target of hub asks for.
	request := func(hub, name string) spawnRequest {
		args := map[string][]string{
			"pair":    {"loom", "pusher", "--worktree", filepath.Join(hub, "pair-slug"), "--slug", "pair-slug", "--round-window"},
			"prime":   {"loom", "pusher", "--worktree", filepath.Join(hub, "prime"), "--round-window"},
			"board":   {"loom", "pusher", "--worktree", filepath.Join(hub, "prime"), "--board", "--round-window"},
			"landing": {"loom", "pusher", "--worktree", filepath.Join(hub, "prime"), "--landing", "--round-window"},
		}[name]
		targets := targetsOfHub(hub)
		recordsStderr := func(target Target) string {
			return filepath.Base(fabricengine.RecordsWorktree(target.Location)) + ".stderr"
		}
		stderr := map[string]string{
			"pair":    recordsStderr(targets.pair),
			"prime":   recordsStderr(targets.prime),
			"board":   "board.stderr",
			"landing": "landing.stderr",
		}[name]
		return spawnRequest{
			Args:       args,
			Dir:        filepath.Join(hub, lymcwd.BoltDirName),
			RunProcDir: filepath.Join(hub, lymcwd.BoltDirName, ".lym", "runproc"),
			Owner:      lymcwd.BoltDirName,
			Role:       "push",
			Stderr:     filepath.Join(hub, lymcwd.BoltDirName, ".lym", "pusher", stderr),
		}
	}

	tests := []struct {
		name    string
		target  string
		ifAhead bool
		setup   func(f *startFake)
		// seeded is an entry written for the target before the start.
		seeded      *pushledger.Entry
		wantSpawn   bool
		wantErr     bool
		wantNoReads bool
		// wantEntry reports whether the target's ledger entry stands after the start.
		wantEntry bool
		// wantDeclined is why the entry records that no pusher pushes the target.
		wantDeclined string
	}{
		{name: "EveryConditionHoldsForAPair", target: "pair", wantSpawn: true},
		{name: "APrimeSpawnsWithoutASlug", target: "prime", wantSpawn: true},
		{name: "TheBoardSpawnsWithItsFlag", target: "board", wantSpawn: true},
		{name: "TheLandingTargetSpawnsWithItsFlag", target: "landing", wantSpawn: true},
		{name: "LockHeld", target: "pair", setup: func(f *startFake) { f.lockFree = false }},
		{
			name: "ALockHeldByAStalledHolderSpawnsAPusherToTakeOver", target: "board", wantSpawn: true,
			setup:     func(f *startFake) { f.lockFree = false },
			seeded:    &pushledger.Entry{FirstOwed: time.Unix(1, 0)},
			wantEntry: true,
		},
		{
			name: "AStalledHolderThatCouldNotBeEndedJustNowSpawnsNothing", target: "board",
			setup:     func(f *startFake) { f.lockFree = false },
			seeded:    &pushledger.Entry{FirstOwed: time.Unix(1, 0), Declined: reasonHolderNotEnded, TakeoverFailedAt: time.Now()},
			wantEntry: true, wantDeclined: reasonHolderNotEnded,
		},
		{name: "RefusedPushStands", target: "pair", setup: func(f *startFake) { f.stands = true }},
		{name: "ABoltHoldHoldsAPair", target: "pair", setup: func(f *startFake) { f.paused = true }},
		{name: "APauseOfTheRunAloneSpawnsItsPusher", target: "pair", wantSpawn: true, setup: func(f *startFake) { f.runPaused = true }},
		{
			name: "APauseOfTheRunHoldsAPusherItsCheckStopped", target: "pair",
			setup:     func(f *startFake) { f.runPaused = true },
			seeded:    &pushledger.Entry{FirstOwed: time.Unix(1, 0), Declined: "its pre-push check stopped it: diverged", CheckStop: true},
			wantEntry: true, wantDeclined: "its pre-push check stopped it: diverged",
		},
		{
			name: "AResumedRunStartsAPusherItsCheckStopped", target: "pair", wantSpawn: true,
			seeded:    &pushledger.Entry{FirstOwed: time.Unix(1, 0), Declined: "its pre-push check stopped it: diverged", CheckStop: true},
			wantEntry: true, wantDeclined: "its pre-push check stopped it: diverged",
		},
		{
			name: "IfAheadWithAHoldingPauseRecordsWhy", target: "pair", ifAhead: true, setup: func(f *startFake) { f.paused = true },
			wantEntry: true, wantDeclined: "a Bolt hold of its run holds the push until its hand-over pushes the run's tips or the hold lifts",
		},
		{
			name: "IfAheadWithAHandOverMarkRecordsWhy", target: "pair", ifAhead: true, setup: func(f *startFake) { f.marked = true },
			wantEntry: true, wantDeclined: "a hand-over mark names its run, so another machine pushes it",
		},
		{
			name: "ARefusedPushIsRecordedOnAnOwedEntry", target: "pair", setup: func(f *startFake) { f.stands = true },
			seeded:    &pushledger.Entry{FirstOwed: time.Unix(1, 0)},
			wantEntry: true, wantDeclined: "a refused push of its branch stands until its way forward runs",
		},
		{name: "HandOverMarkNamesAPair", target: "pair", setup: func(f *startFake) { f.marked = true }},
		{name: "PauseAndMarkDoNotApplyToThePrime", target: "prime", wantSpawn: true, setup: func(f *startFake) { f.paused, f.marked = true, true }},
		{name: "PauseAndMarkDoNotApplyToTheBoard", target: "board", wantSpawn: true, setup: func(f *startFake) { f.paused, f.marked = true, true }},
		{name: "PauseAndMarkDoNotApplyToTheLandingTarget", target: "landing", wantSpawn: true, setup: func(f *startFake) { f.paused, f.marked = true, true }},
		{name: "GitOrPushesOffReadsNothing", target: "pair", setup: func(f *startFake) { f.skipped = true }, wantNoReads: true},
		{name: "AGonePairReadsNothingElse", target: "pair", setup: func(f *startFake) { f.gone = true }, wantNoReads: true},
		{
			name: "IfAheadWithAGonePairWritesNothing", target: "pair", ifAhead: true,
			setup: func(f *startFake) { f.gone = true }, wantNoReads: true,
		},
		{
			name: "AReviewPairSpawnsNothingAndDropsItsEntry", target: "pair", setup: func(f *startFake) { f.review = true },
			seeded: &pushledger.Entry{FirstOwed: time.Unix(1, 0)}, wantNoReads: true,
		},
		{name: "AGoneReadDoesNotApplyToThePrime", target: "prime", wantSpawn: true, setup: func(f *startFake) { f.gone = true }},
		{name: "GoneReadFails", target: "pair", setup: func(f *startFake) { f.failing = "gone" }, wantErr: true},
		{name: "IfAheadWithTheWorktreeLevel", target: "pair", ifAhead: true, setup: func(f *startFake) { f.ahead = false }},
		{
			name: "IfAheadWithTheWorktreeLevelDropsItsEntry", target: "pair", ifAhead: true,
			setup:  func(f *startFake) { f.ahead = false },
			seeded: &pushledger.Entry{FirstOwed: time.Unix(1, 0)},
		},
		{name: "IfAheadWithTheWorktreeAheadWritesItsEntry", target: "pair", ifAhead: true, wantSpawn: true, wantEntry: true},
		{name: "IfAheadWithARefusedRecordsTargetWritesNothing", target: "pair", ifAhead: true, setup: func(f *startFake) { f.stands = true }},
		{name: "IfAheadWithARefusedBoardTargetWritesNothing", target: "board", ifAhead: true, setup: func(f *startFake) { f.stands = true }},
		{name: "ARefusedLandingTargetSpawnsNothing", target: "landing", setup: func(f *startFake) { f.stands = true }},
		{name: "LevelStartsWithoutTheAheadRead", target: "pair", setup: func(f *startFake) { f.ahead = false }, wantSpawn: true},
		{name: "LockReadFails", target: "pair", setup: func(f *startFake) { f.failing = "lock" }, wantErr: true},
		{name: "RefusedPushReadFails", target: "pair", setup: func(f *startFake) { f.failing = "stands" }, wantErr: true},
		{name: "PauseReadFails", target: "pair", setup: func(f *startFake) { f.failing = "paused" }, wantErr: true},
		{name: "HandOverMarkReadFails", target: "pair", setup: func(f *startFake) { f.failing = "marked" }, wantErr: true},
		{name: "AheadReadFails", target: "pair", ifAhead: true, setup: func(f *startFake) { f.failing = "ahead" }, wantErr: true},
		{name: "SpawnFails", target: "pair", setup: func(f *startFake) { f.failing = "spawn" }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			hub := t.TempDir()
			target := pick(tt.target)(targetsOfHub(hub))
			f := &startFake{lockFree: true, ahead: true}
			if tt.setup != nil {
				tt.setup(f)
			}
			if tt.seeded != nil {
				seedEntry(t, hub, ledgerKey(target), *tt.seeded)
			}

			spawned, err := f.starter().start(target, tt.ifAhead)

			if (err != nil) != tt.wantErr || (err != nil && !errors.Is(err, errFakeRead)) {
				t.Fatalf("start() error = %v; want error %v", err, tt.wantErr)
			}
			if spawned != tt.wantSpawn {
				t.Errorf("start() = %v; want %v", spawned, tt.wantSpawn)
			}
			var wantSpawned []spawnRequest
			if tt.wantSpawn {
				wantSpawned = []spawnRequest{request(hub, tt.target)}
			}
			if !reflect.DeepEqual(f.spawned, wantSpawned) {
				t.Errorf("spawns = %+v; want %+v", f.spawned, wantSpawned)
			}
			if tt.wantNoReads && len(f.reads) != 0 {
				t.Errorf("reads = %v; want none", f.reads)
			}
			entry, found, err := pushledger.Read(hub, ledgerKey(target))
			if err != nil {
				t.Fatalf("Read() = %v; want nil", err)
			}
			if found != tt.wantEntry {
				t.Fatalf("entry = %+v, found %v; want found %v", entry, found, tt.wantEntry)
			}
			if entry.Declined != tt.wantDeclined {
				t.Errorf("entry declined = %q; want %q", entry.Declined, tt.wantDeclined)
			}
			if tt.wantEntry && tt.seeded == nil {
				wantKey := pushledger.RecordsKey(fabricengine.RecordsWorktree(target.Location))
				if ledgerKey(target) != wantKey || entry.Worktree != filepath.Join(hub, "pair-slug") || entry.Slug != "pair-slug" || entry.FirstOwed.IsZero() {
					t.Errorf("entry = %+v; want the pair's code worktree and slug, owed", entry)
				}
			}
		})
	}
}

// TestHostInProcess covers that a process hosting its pushers runs each start on a goroutine of its own.
// A hosted pusher's panic ends that pusher alone, and a hosted pusher holding its lock records itself as in process.
// A takeover inside the host then cancels a stalled one and takes its lock.
// It installs the process's host, so it is not parallel.
func TestHostInProcess(t *testing.T) {
	tiergate.Require(t, 0)

	targets := targetsOfHub(t.TempDir())
	type hosted struct {
		target Target
		record holderRecord
		err    error
	}
	ran := make(chan hosted, 2)
	uninstall := HostInProcess(context.Background(), func(_ context.Context, target Target) {
		if target.Kind == KindBoard {
			ran <- hosted{target: target}
			panic("a hosted pusher panics")
		}
		release, acquired, err := lockAsHolder(target)
		if err == nil && !acquired {
			err = errors.New("the pusher lock is held")
		}
		if acquired {
			release()
		}
		record, _, readErr := readHolder(target)
		ran <- hosted{target: target, record: record, err: errors.Join(err, readErr)}
	})
	t.Cleanup(uninstall)

	for _, target := range []Target{targets.board, targets.landing} {
		if err := spawnOrHost(target); err != nil {
			t.Fatalf("spawnOrHost(%v) = %v; want nil", target.Kind, err)
		}
	}

	for range 2 {
		var got hosted
		select {
		case got = <-ran:
		case <-time.After(time.Minute):
			t.Fatal("a hosted pusher never ran")
		}
		if got.target.Kind == KindBoard {
			continue
		}
		want := holderRecord{PID: os.Getpid(), InProcess: true}
		if got.err != nil || !reflect.DeepEqual(got.target, targets.landing) || got.record.PID != want.PID || !got.record.InProcess {
			t.Errorf("hosted pusher ran %+v with holder %+v, %v; want the landing target holding its lock as %+v",
				got.target, got.record, got.err, want)
		}
	}

	checkTakeoverOfStalledHostedPusher(t, targetsOfHub(t.TempDir()).board)
}

// checkTakeoverOfStalledHostedPusher fails t unless a takeover in the host cancels a stalled pusher of target.
// The takeover must gain the lock, keep the pusher's goroutine stacks and leave its push owed with no failure recorded.
// It installs the process's host, so its test is not parallel.
func checkTakeoverOfStalledHostedPusher(t *testing.T, target Target) {
	t.Helper()
	seams := Deps{
		Lock:         func() (func(), bool, error) { return lockAsHolder(target) },
		EndHolder:    func(now time.Time) (bool, string, error) { return endHolder(target, now) },
		Holder:       func() (HolderState, error) { return readHolderState(target) },
		Ahead:        func() (bool, error) { return true, nil },
		Conditions:   func() (string, error) { return "", nil },
		WorktreeGone: func() (bool, error) { return false, nil },
		Owed:         func(error) bool { return true },
		HubPath:      target.Location.HubPath,
		Key:          ledgerKey(target),
		Now:          time.Now,
	}
	pushing := make(chan struct{})
	ended := make(chan error, 1)
	uninstall := HostInProcess(t.Context(), func(ctx context.Context, target Target) {
		deps := seams
		deps.Push = func() error {
			close(pushing)
			<-ctx.Done()
			return ctx.Err()
		}
		_, err := Run(ctx, target, deps)
		ended <- err
	})
	t.Cleanup(uninstall)
	if err := spawnOrHost(target); err != nil {
		t.Fatalf("spawnOrHost() = %v; want nil", err)
	}
	select {
	case <-pushing:
	case err := <-ended:
		t.Fatalf("the hosted pusher ended with %v; want it blocked in its push", err)
	case <-time.After(time.Minute):
		t.Fatal("the hosted pusher never pushed")
	}

	takeover := seams
	// Two hours on, the holder record and the owed entry are past the grace.
	takeover.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	release, acquired, err := lockOrTakeOver(takeover)

	if err != nil || !acquired {
		t.Fatalf("lockOrTakeOver() = _, %v, %v; want the lock taken over", acquired, err)
	}
	release()
	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("the hosted pusher ended with %v; want context.Canceled", err)
		}
	case <-time.After(time.Minute):
		t.Error("the hosted pusher still runs after the takeover")
	}
	stacks, err := os.ReadFile(stalledStderrPath(target))
	if err != nil || !strings.Contains(string(stacks), "runpusher.attemptPush(") {
		t.Errorf("kept stacks = %q, %v; want the hosted pusher blocked in its attempt", stacks, err)
	}
	entry, _, err := pushledger.Read(seams.HubPath, seams.Key)
	if err != nil || !entry.Owed() || entry.LastFailure != "" || !entry.TakeoverFailedAt.IsZero() {
		t.Errorf("ledger entry = %+v, %v; want it owed with no failure recorded", entry, err)
	}
}

// TestStartMilestone covers that a start through the milestone seam marks a milestone and asks the target to push now,
// and that a process with pushes off marks nothing.
// It sets the environment, so it is not parallel.
func TestStartMilestone(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name       string
		skipPush   string
		wantMarked bool
	}{
		{name: "MarksAMilestoneAndAsksTheTargetToPush", wantMarked: true},
		{name: "MarksNothingWithPushesOff", skipPush: "1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("FABRIC_SKIP_GIT", "")
			t.Setenv("FABRIC_SKIP_PUSH", tt.skipPush)
			hub := t.TempDir()
			target := BoardTarget(&lymcwd.Location{HubPath: hub, WorktreeName: "prime"})
			before := time.Now()

			// The pusher never spawns under go test, so the start's own result is no part of the check.
			_, _ = StartMilestone(target)

			milestone, err := pushledger.LastMilestone(hub)
			if err != nil {
				t.Fatalf("LastMilestone() = %v; want nil", err)
			}
			if marked := !milestone.IsZero() && !milestone.Before(before); marked != tt.wantMarked {
				t.Errorf("LastMilestone() = %v, marked %v; want marked %v", milestone, marked, tt.wantMarked)
			}
			entry, found, err := pushledger.Read(hub, pushledger.BoardKey)
			if err != nil {
				t.Fatalf("Read() = %v; want nil", err)
			}
			if found != tt.wantMarked || entry.PushNow != tt.wantMarked {
				t.Errorf("entry = %+v, found %v; want PushNow %v", entry, found, tt.wantMarked)
			}
		})
	}
}

// seedEntry writes entry as the ledger's entry of key.
func seedEntry(t *testing.T, hub string, key pushledger.Key, entry pushledger.Entry) {
	t.Helper()
	err := pushledger.Update(hub, key, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
		return entry, true, nil
	})
	if err != nil {
		t.Fatalf("Update(%s) = %v; want nil", key, err)
	}
}

// TestPruneLedger covers which entries the pruning drops: only that of a worktree no longer standing that owes no work.
// A landing, a hand-over, a dropped landing and held records each keep the entry of a gone worktree.
// An entry whose worktree cannot be read is kept and its failure returned.
func TestPruneLedger(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hub := t.TempDir()
	standing := filepath.Join(hub, "standing")
	if err := os.Mkdir(standing, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(standing, ".git"), []byte("gitdir: elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	leftover := filepath.Join(hub, "leftover")
	if err := os.Mkdir(leftover, 0o755); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(hub, "gone")
	// A name past the file system's length limit fails the read for every user, root included.
	unreadable := filepath.Join(hub, strings.Repeat("u", 300))
	entries := map[pushledger.Key]pushledger.Entry{
		"unreadable":                  {Worktree: unreadable, Slug: "unreadable"},
		"standing":                    {Worktree: standing, Slug: "standing"},
		"gone":                        {Worktree: gone, Slug: "gone"},
		"leftover":                    {Worktree: leftover, Slug: "leftover"},
		"gone-with-a-landing":         {Worktree: gone, Slug: "landed", Landings: []pushledger.Landing{{Run: "landed"}}},
		"gone-with-a-hand-over":       {Worktree: gone, Slug: "parent", HandOvers: map[string]string{"run": "oslo"}},
		"gone-with-a-dropped-landing": {Worktree: gone, Slug: "parent", Dropped: map[string]string{"run": "abc123"}},
		"gone-with-held-records":      {Worktree: gone, Slug: "held", HeldRecords: "def456"},
		pushledger.BoardKey:           {},
		pushledger.LandingKey:         {},
	}
	for key, entry := range entries {
		seedEntry(t, hub, key, entry)
	}

	if err := PruneLedger(hub); err == nil || !strings.Contains(err.Error(), unreadable) {
		t.Fatalf("PruneLedger() = %v; want the failed read of %s", err, unreadable)
	}

	left, err := pushledger.List(hub)
	if err != nil {
		t.Fatalf("List() = %v; want nil", err)
	}
	for key := range entries {
		_, found := left[key]
		if want := key != "gone" && key != "leftover"; found != want {
			t.Errorf("entry %s found = %v; want %v", key, found, want)
		}
	}
}
