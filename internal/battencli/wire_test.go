// wire_test.go proves the seams wire.go builds are lazy.
// Wiring succeeds for a slug whose managed task worktree does not exist.
// None of the four seams that resolve that Location runs here.
// The seams are the status-path resolver, the spawn directory, and both teardown halves.
// Three of them reach lymcwd.ResolveWorktree, which spawns git,
// so the suite proves laziness by inspecting the wired closures rather than invoking them.
// The suite stays untagged and Tier 1.

package battencli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWire_BuildsLazilyForANonexistentTaskWorktree asserts wire succeeds for a missing task worktree.
// Every lazy seam must be an injected closure after wire returns, not an already-evaluated value.
// The seams checked are the status-path resolver, the spawn directory, the teardown seams and the status commit seam.
// The teardown's push and level seams are checked here because the exhaustive seam test skips them as nil-legal.
// Each seam is checked separately: eager evaluation is the failure laziness exists to avoid,
// and a check on one seam alone would let the others regress silently.
// It also asserts wire passes the receiver's --resume-parked state on to the Run-Shed row.
func TestWire_BuildsLazilyForANonexistentTaskWorktree(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	c := &battenCLI{resumeParked: true}
	location := &lymcwd.Location{
		RepoName:     "example",
		HubPath:      t.TempDir(),
		WorktreeName: "hub-repo",
		AnchorRel:    ".",
	}

	if err := c.wire(location, "a-slug-with-no-worktree-anywhere"); err != nil {
		t.Fatalf("wire() error = %v; want nil", err)
	}

	if !c.env.InnerRun.ResumeParked {
		t.Error("InnerRun.ResumeParked = false after wire(); want the receiver's --resume-parked passed on")
	}

	tests := []struct {
		name    string
		present bool
	}{
		{"StatusPathResolver", c.env.InnerRun.ResolveStatus != nil},
		{"SpawnDirectory", c.env.InnerRun.Spawn != nil},
		{"TeardownShutdown", c.env.Teardown.Shutdown != nil},
		{"TeardownRemove", c.env.Teardown.Remove != nil},
		{"TeardownPush", c.env.Teardown.Push != nil},
		{"TeardownLevel", c.env.Teardown.Level != nil},
		{"ReadDecision", c.env.InnerRun.ReadDecision != nil},
		{"DriverAlive", c.env.InnerRun.DriverAlive != nil},
		{"DriverStrand", c.env.InnerRun.DriverStrand != nil},
		{"ChildRunLockHeld", c.env.InnerRun.ChildRunLockHeld != nil},
		{"ReviveStrands", c.env.InnerRun.ReviveStrands != nil},
		{"ArbiterInFlight", c.env.InnerRun.ArbiterInFlight != nil},
		{"RunShedMarkWatched", c.env.InnerRun.MarkWatched != nil},
		{"SeedChildMarkWatched", c.env.SeedChild.MarkWatched != nil},
		{"CommitStatus", c.shedPaths.CommitStatus != nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if !tt.present {
				t.Errorf("wire() left this seam nil; want an injected closure present but uncalled")
			}
		})
	}
}

// TestDriverAliveFrom covers driverAliveFrom's answers without tmux.
// An absent task worktree is false without reading status, and an absent reed session is false with no error.
// Any other status error is returned.
// Only a live driver strand is true, under its full name or its role.
func TestDriverAliveFrom(t *testing.T) {
	tiergate.Require(t, 0)
	boom := errors.New("boom")
	status := func(res reedengine.StatusResult, err error) func() (reedengine.StatusResult, error) {
		return func() (reedengine.StatusResult, error) { return res, err }
	}
	strands := func(ss ...reedengine.StrandStatus) reedengine.StatusResult {
		return reedengine.StatusResult{Strands: ss}
	}
	tests := []struct {
		name    string
		present bool
		status  func() (reedengine.StatusResult, error)
		want    bool
		wantErr error
	}{
		{"WorktreeAbsentSkipsStatus", false, func() (reedengine.StatusResult, error) {
			t.Error("status read although the task worktree is absent")
			return reedengine.StatusResult{}, nil
		}, false, nil},
		{"NoSessionIsNotLive", true, status(reedengine.StatusResult{}, fmt.Errorf("wrapped: %w", reedengine.ErrNoSession)), false, nil},
		{"OtherErrorReturned", true, status(reedengine.StatusResult{}, boom), false, boom},
		{"LiveDriver", true, status(strands(reedengine.StrandStatus{Name: loomengine.LoomDriverStrandName, Live: true}), nil), true, nil},
		{"LiveFullNameDriver", true, status(strands(reedengine.StrandStatus{Name: "ly:task:driver", Live: true}), nil), true, nil},
		{"DeadDriver", true, status(strands(reedengine.StrandStatus{Name: loomengine.LoomDriverStrandName}), nil), false, nil},
		{"OtherStrandLiveOnly", true, status(strands(reedengine.StrandStatus{Name: "other", Live: true}), nil), false, nil},
		{"NoStrands", true, status(reedengine.StatusResult{}, nil), false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := driverAliveFrom(tt.present, tt.status)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("driverAliveFrom() error = %v; want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("driverAliveFrom() = %v; want %v", got, tt.want)
			}
		})
	}
}

// TestDriverStrandFrom covers driverStrandFrom's answers without tmux.
// An absent task worktree is none without reading the directory.
// A directory error is returned.
// A driver row is live, retiring or dead by its flags, under its full name or its role.
func TestDriverStrandFrom(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	boom := errors.New("boom")
	rows := func(rs ...reedengine.DirectoryRow) func() ([]reedengine.DirectoryRow, error) {
		return func() ([]reedengine.DirectoryRow, error) { return rs, nil }
	}
	tests := []struct {
		name      string
		present   bool
		directory func() ([]reedengine.DirectoryRow, error)
		want      battenshed.ChildDriverStrand
		wantErr   error
	}{
		{"WorktreeAbsentSkipsTheDirectory", false, func() ([]reedengine.DirectoryRow, error) {
			t.Error("directory read although the task worktree is absent")
			return nil, nil
		}, battenshed.ChildDriverNone, nil},
		{"DirectoryErrorReturned", true, func() ([]reedengine.DirectoryRow, error) { return nil, boom }, battenshed.ChildDriverNone, boom},
		{"NoRows", true, rows(), battenshed.ChildDriverNone, nil},
		{"NoDriverRow", true, rows(reedengine.DirectoryRow{Name: "other", Live: true}), battenshed.ChildDriverNone, nil},
		{"LiveDriver", true, rows(reedengine.DirectoryRow{Name: loomengine.LoomDriverStrandName, Live: true}), battenshed.ChildDriverLive, nil},
		{"LiveFullNameDriver", true, rows(reedengine.DirectoryRow{Name: "ly:task:driver", Live: true}), battenshed.ChildDriverLive, nil},
		{"RetiringDriver", true, rows(reedengine.DirectoryRow{Name: loomengine.LoomDriverStrandName, Live: true, Retiring: true}), battenshed.ChildDriverRetiring, nil},
		{"DeadDriver", true, rows(reedengine.DirectoryRow{Name: loomengine.LoomDriverStrandName}), battenshed.ChildDriverDead, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := driverStrandFrom(tt.present, tt.directory)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("driverStrandFrom() error = %v; want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("driverStrandFrom() = %v; want %v", got, tt.want)
			}
		})
	}
}

// TestArbiterInFlightFrom covers arbiterInFlightFrom's answers without tmux.
// An absent task worktree and an absent marker are not found without reading further.
// A marker whose strand row is live reports alive with its deadline.
// A marker whose row is dead or missing reports not alive.
// A marker with no strand yet reports alive with its deadline without reading the directory.
// A marker or directory read error is returned.
func TestArbiterInFlightFrom(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	boom := errors.New("boom")
	deadline := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	marker := func(m loomengine.ArbiterMarker, found bool, err error) func() (loomengine.ArbiterMarker, bool, error) {
		return func() (loomengine.ArbiterMarker, bool, error) { return m, found, err }
	}
	held := loomengine.ArbiterMarker{Attempt: 1, StrandGUID: "guid-1", Deadline: deadline}
	rows := func(rs ...reedengine.DirectoryRow) func() ([]reedengine.DirectoryRow, error) {
		return func() ([]reedengine.DirectoryRow, error) { return rs, nil }
	}
	noDirectory := func() ([]reedengine.DirectoryRow, error) {
		t.Error("directory read although there is no marker to check")
		return nil, nil
	}
	tacklerPath := filepath.Join(t.TempDir(), "tackler-marker.json")
	if err := sheddriver.WriteTacklerMarker(tacklerPath, sheddriver.TacklerMarker{Attempt: 1, StrandGUID: "guid-1", Deadline: deadline}); err != nil {
		t.Fatalf("WriteTacklerMarker: %v", err)
	}
	tacklerMark := func() (loomengine.ArbiterMarker, bool, error) { return readTacklerAsArbiterMarker(tacklerPath) }
	tests := []struct {
		name      string
		present   bool
		readMark  func() (loomengine.ArbiterMarker, bool, error)
		directory func() ([]reedengine.DirectoryRow, error)
		want      battenshed.ChildArbiter
		wantFound bool
		wantErr   error
	}{
		{"WorktreeAbsentReadsNothing", false, func() (loomengine.ArbiterMarker, bool, error) {
			t.Error("marker read although the task worktree is absent")
			return loomengine.ArbiterMarker{}, false, nil
		}, noDirectory, battenshed.ChildArbiter{}, false, nil},
		{"MarkerAbsent", true, marker(loomengine.ArbiterMarker{}, false, nil), noDirectory, battenshed.ChildArbiter{}, false, nil},
		{"MarkerErrorReturned", true, marker(loomengine.ArbiterMarker{}, false, boom), noDirectory, battenshed.ChildArbiter{}, false, boom},
		{"DirectoryErrorReturned", true, marker(held, true, nil), func() ([]reedengine.DirectoryRow, error) { return nil, boom }, battenshed.ChildArbiter{}, false, boom},
		{"LiveStrandRow", true, marker(held, true, nil), rows(reedengine.DirectoryRow{Name: "ly:task:arbiter", GUID: "guid-1", Live: true}), battenshed.ChildArbiter{Deadline: deadline, Alive: true}, true, nil},
		{"DeadStrandRow", true, marker(held, true, nil), rows(reedengine.DirectoryRow{Name: "ly:task:arbiter", GUID: "guid-1"}), battenshed.ChildArbiter{Deadline: deadline}, true, nil},
		{"StrandRowMissing", true, marker(held, true, nil), rows(reedengine.DirectoryRow{Name: "ly:task:arbiter", GUID: "guid-2", Live: true}), battenshed.ChildArbiter{Deadline: deadline}, true, nil},
		{"StrandlessMarkerReadsAlive", true, marker(loomengine.ArbiterMarker{Attempt: 1, Deadline: deadline}, true, nil), noDirectory, battenshed.ChildArbiter{Deadline: deadline, Alive: true}, true, nil},
		{"TacklerMarkerWithItsLiveStrandRow", true, tacklerMark, rows(reedengine.DirectoryRow{Name: "ly:task:tackler", GUID: "guid-1", Live: true}), battenshed.ChildArbiter{Deadline: deadline, Alive: true}, true, nil},
		{"TacklerMarkerWithoutItsStrandRow", true, tacklerMark, rows(), battenshed.ChildArbiter{Deadline: deadline}, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found, err := arbiterInFlightFrom(tt.present, tt.readMark, tt.directory)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("arbiterInFlightFrom() error = %v; want %v", err, tt.wantErr)
			}
			if got != tt.want || found != tt.wantFound {
				t.Errorf("arbiterInFlightFrom() = %+v, %v; want %+v, %v", got, found, tt.want, tt.wantFound)
			}
		})
	}
}

// TestSyncWatchedMarker covers syncWatchedMarker over a temp directory.
// Watched writes the given content byte for byte.
// Identical content leaves the modification time untouched.
// Unwatched removes the marker, an absent one included.
func TestSyncWatchedMarker(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	marker := filepath.Join(t.TempDir(), "batten-watched")
	content := shedrun.BattenWatchedContent(4242, "/scratch/batten/slug", "Run-Shed")

	held, err := syncWatchedMarker(marker, true, content)
	if err != nil || !held {
		t.Fatalf("syncWatchedMarker(watched) = %v, %v; want held", held, err)
	}
	if raw, err := os.ReadFile(marker); err != nil || !bytes.Equal(raw, content) {
		t.Fatalf("marker = %q, %v; want %q byte for byte", raw, err, content)
	}

	past := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(marker, past, past); err != nil {
		t.Fatal(err)
	}
	if held, err := syncWatchedMarker(marker, true, content); err != nil || !held {
		t.Fatalf("syncWatchedMarker(identical content) = %v, %v; want held", held, err)
	}
	if info, err := os.Stat(marker); err != nil || !info.ModTime().Equal(past) {
		t.Errorf("marker stat = %v, %v; want the modification time left at %v", info, err, past)
	}

	for _, step := range []string{"removes the marker", "succeeds over an absent marker"} {
		if held, err := syncWatchedMarker(marker, false, content); err != nil || held {
			t.Fatalf("syncWatchedMarker(unwatched) %s = %v, %v; want not held", step, held, err)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Errorf("marker stat after unwatched %s = %v; want it absent", step, err)
		}
	}
}

// TestStopDeadArbiterStrands covers stopDeadArbiterStrands over a fake stop.
// Every dead arbiter row, plain or numbered, is stopped by its guid.
// Live arbiter rows and driver rows are left alone, and the first stop error is returned.
func TestStopDeadArbiterStrands(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	boom := errors.New("boom")
	tests := []struct {
		name     string
		rows     []reedengine.DirectoryRow
		stopErr  error
		wantStop []string
		wantErr  error
	}{
		{"DeadArbiterStopped", []reedengine.DirectoryRow{{Name: "ly:task:arbiter", GUID: "g1"}}, nil, []string{"g1"}, nil},
		{"NumberedArbiterStopped", []reedengine.DirectoryRow{{Name: "ly:task:arbiter-2", GUID: "g2"}}, nil, []string{"g2"}, nil},
		{"LiveArbiterAndDriverUntouched", []reedengine.DirectoryRow{
			{Name: "ly:task:arbiter", GUID: "g1", Live: true},
			{Name: "ly:task:driver", GUID: "g3"},
			{Name: "ly:task:driver", GUID: "g4", Live: true},
		}, nil, nil, nil},
		{"EveryDeadArbiterStopped", []reedengine.DirectoryRow{
			{Name: "ly:task:arbiter", GUID: "g1"},
			{Name: "ly:task:arbiter-2", GUID: "g2"},
		}, nil, []string{"g1", "g2"}, nil},
		{"StopErrorReturnedAtOnce", []reedengine.DirectoryRow{
			{Name: "ly:task:arbiter", GUID: "g1"},
			{Name: "ly:task:arbiter-2", GUID: "g2"},
		}, boom, []string{"g1"}, boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stopped []string
			err := stopDeadArbiterStrands(tt.rows, func(guid string) error {
				stopped = append(stopped, guid)
				return tt.stopErr
			})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("stopDeadArbiterStrands() error = %v; want %v", err, tt.wantErr)
			}
			if !slices.Equal(stopped, tt.wantStop) {
				t.Errorf("stopped = %v; want %v", stopped, tt.wantStop)
			}
		})
	}
}

// TestRunLockHeld covers runLockHeld's answers over a real lock file.
// A path whose directory does not exist yet is free,
// and a held lock reads as held and reads as free again once released.
func TestRunLockHeld(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	lockPath := filepath.Join(t.TempDir(), "absent-dir", "run.lock")

	held, err := runLockHeld(lockPath)
	if err != nil || held {
		t.Fatalf("runLockHeld(unheld, directory absent) = (%v, %v); want (false, nil)", held, err)
	}

	owner, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireWriteLock: %v", err)
	}
	held, err = runLockHeld(lockPath)
	if err != nil || !held {
		t.Errorf("runLockHeld(held) = (%v, %v); want (true, nil)", held, err)
	}

	if err := owner.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	held, err = runLockHeld(lockPath)
	if err != nil || held {
		t.Errorf("runLockHeld(released) = (%v, %v); want (false, nil), a probe never keeping the lock", held, err)
	}
}

// TestChildDriverFrom asserts the child driver Seed-Child writes:
// a recorded child_driver wins over resolveKind; a seed recording none or no seed takes resolveKind's value;
// and a resolveKind error is returned.
func TestChildDriverFrom(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	kind := func(value string) func() (string, error) {
		return func() (string, error) { return value, nil }
	}
	resolveErr := errors.New("loom config unreadable")
	failing := func() (string, error) { return "", resolveErr }
	recordedLLM := shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo, Params: map[string]string{"child_driver": shedrun.DriverLLM}}
	recordsNone := shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}

	tests := []struct {
		name        string
		seed        shedrun.Seed
		found       bool
		resolveKind func() (string, error)
		want        string
		wantErr     error
	}{
		{"RecordedParamWinsOverKind", recordedLLM, true, kind(shedrun.DriverGo), shedrun.DriverLLM, nil},
		{"SeedRecordingNoneTakesKindGo", recordsNone, true, kind(shedrun.DriverGo), shedrun.DriverGo, nil},
		{"SeedRecordingNoneTakesKindLLM", recordsNone, true, kind(shedrun.DriverLLM), shedrun.DriverLLM, nil},
		{"NoSeedTakesKindGo", shedrun.Seed{}, false, kind(shedrun.DriverGo), shedrun.DriverGo, nil},
		{"NoSeedTakesKindLLM", shedrun.Seed{}, false, kind(shedrun.DriverLLM), shedrun.DriverLLM, nil},
		{"ResolveKindErrorIsReturned", recordsNone, true, failing, "", resolveErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := childDriverFrom(tt.seed, tt.found, tt.resolveKind)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("childDriverFrom() error = %v; want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("childDriverFrom() = %q; want %q", got, tt.want)
			}
		})
	}
}

// TestWire_ChildDriverDelegatesToChildDriverOf asserts the wired SeedChild.ChildDriver closure.
// It returns the child_driver param the prime seed records, the same value childDriverOf reads over that seed.
// That keeps refuseAdoptedSeed's comparison and the value Seed-Child writes from drifting.
func TestWire_ChildDriverDelegatesToChildDriverOf(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name   string
		params map[string]string
		want   string
	}{
		{"ExplicitLLM", map[string]string{"child_driver": shedrun.DriverLLM}, shedrun.DriverLLM},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &battenCLI{}
			location := &lymcwd.Location{
				RepoName:     "example",
				HubPath:      t.TempDir(),
				WorktreeName: "hub-repo",
				AnchorRel:    ".",
			}
			if err := c.wire(location, "some-slug"); err != nil {
				t.Fatalf("wire() error = %v; want nil", err)
			}
			seed := shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo, Params: tt.params}
			if err := shedrun.WriteSeed(location, "some-slug", seed); err != nil {
				t.Fatalf("shedrun.WriteSeed = %v; want nil", err)
			}

			got, err := c.env.SeedChild.ChildDriver(shedrun.RecipeTapestry)
			if err != nil {
				t.Fatalf("ChildDriver() error = %v; want nil", err)
			}
			if got != tt.want {
				t.Errorf("ChildDriver() = %q; want %q", got, tt.want)
			}
			if want, _ := childDriverOf(seed); got != want {
				t.Errorf("ChildDriver() = %q; want it to equal childDriverOf(seed) = %q", got, want)
			}
		})
	}
}

// TestWire_WriteSeedRefusesANonLoomChildBeforeTouchingTheWorktree pins the order inside the wired WriteSeed seam.
// A registered recipe the task worktree cannot bootstrap is refused with battenshed.ErrUnsupportedChildRecipe.
// The refusal comes before the seam resolves the task worktree at all.
// The location here has no worktree, so a tapestry recipe reaches the absent-pair refusal instead.
// That refusal is an os.Stat, never the resolver, so this file stays Tier 1.
func TestWire_WriteSeedRefusesANonLoomChildBeforeTouchingTheWorktree(t *testing.T) {
	tiergate.Require(t, 0)
	c := &battenCLI{}
	location := &lymcwd.Location{
		RepoName:     "example",
		HubPath:      t.TempDir(),
		WorktreeName: "hub-repo",
		AnchorRel:    ".",
	}
	if err := c.wire(location, "a-slug-with-no-worktree-anywhere"); err != nil {
		t.Fatalf("wire() error = %v; want nil", err)
	}

	err := c.env.SeedChild.WriteSeed(context.Background(), shedrun.RecipeBatten, shedrun.DriverGo)
	if !errors.Is(err, battenshed.ErrUnsupportedChildRecipe) {
		t.Fatalf("WriteSeed(batten) error = %v; want it to wrap ErrUnsupportedChildRecipe", err)
	}
	for _, offered := range []string{shedrun.RecipeTapestry, shedrun.RecipeMotif, shedrun.RecipeDarn, shedrun.RecipePawl, shedrun.RecipeSampler} {
		if !strings.Contains(err.Error(), offered) {
			t.Errorf("WriteSeed(batten) error = %q; want it to name the offered recipe %q", err, offered)
		}
	}

	err = c.env.SeedChild.WriteSeed(context.Background(), "no-such-recipe", shedrun.DriverGo)
	if !errors.Is(err, battenshed.ErrUnknownRecipe) {
		t.Errorf("WriteSeed(unknown) error = %v; want it to wrap ErrUnknownRecipe", err)
	}

	for _, admitted := range []string{shedrun.RecipeTapestry, shedrun.RecipeMotif, shedrun.RecipeDarn, shedrun.RecipePawl, shedrun.RecipeSampler} {
		err = c.env.SeedChild.WriteSeed(context.Background(), admitted, shedrun.DriverGo)
		if errors.Is(err, battenshed.ErrUnsupportedChildRecipe) || errors.Is(err, battenshed.ErrUnknownRecipe) {
			t.Fatalf("WriteSeed(%s) error = %v; want the child admitted past the recipe checks", admitted, err)
		}
		if err == nil || !strings.Contains(err.Error(), "not present") {
			t.Errorf("WriteSeed(%s) error = %v; want the absent-pair refusal, proving the recipe check ran first", admitted, err)
		}
	}
}

// TestBoardRecipe asserts the recipe Seed-Child seeds:
// pawl for a project entry; the entry's own recipe field otherwise or board.default_recipe when it is empty;
// and boardengine's project recipe is the shedrun one.
func TestBoardRecipe(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	if boardengine.ProjectRecipe != shedrun.RecipePawl {
		t.Errorf("boardengine.ProjectRecipe = %q; want %q", boardengine.ProjectRecipe, shedrun.RecipePawl)
	}

	board := boardengine.New(boardengine.Config{DefaultRecipe: shedrun.RecipeDarn})
	tests := []struct {
		name string
		task boardengine.Task
		want string
	}{
		{"ProjectSeedsPawl", boardengine.Task{Kind: boardengine.KindProject}, shedrun.RecipePawl},
		{"ProjectIgnoresItsRecipeField", boardengine.Task{Kind: boardengine.KindProject, Recipe: shedrun.RecipeDarn}, shedrun.RecipePawl},
		{"TaskWithDarnRecipe", boardengine.Task{Kind: boardengine.KindTask, Recipe: shedrun.RecipeDarn}, shedrun.RecipeDarn},
		{"TaskWithTapestryRecipe", boardengine.Task{Kind: boardengine.KindTask, Recipe: shedrun.RecipeTapestry}, shedrun.RecipeTapestry},
		{"TaskWithNoRecipeTakesTheBoardDefault", boardengine.Task{Kind: boardengine.KindTask}, shedrun.RecipeDarn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := boardRecipe(board, tt.task); got != tt.want {
				t.Errorf("boardRecipe(%+v) = %q; want %q", tt.task, got, tt.want)
			}
		})
	}
}

// TestChildSeedFor_CarriesRecipeDriverAndParams asserts the child's seed carries the given recipe, driver and params.
//
//testtiming:keep pins the child seed's driver and params, which the end-to-end four-row run covering it never reads back
func TestChildSeedFor_CarriesRecipeDriverAndParams(t *testing.T) {
	tiergate.Require(t, 0)
	params := map[string]string{"parent": "main"}

	for _, recipe := range []string{shedrun.RecipeTapestry, shedrun.RecipeMotif} {
		got := childSeedFor(recipe, shedrun.DriverLLM, params)
		if got.Recipe != recipe || got.Driver != shedrun.DriverLLM || got.Params["parent"] != "main" {
			t.Errorf("childSeedFor(%s) = %+v; want the given recipe, driver and params", recipe, got)
		}
	}
}

// TestChildStartArgs pins the child bootstrap's arguments:
// without the no-wait flag a tick would block on the child's park wait,
// and the dobby's resume pass of a parked run passes its flag on to the child's start.
func TestChildStartArgs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name         string
		resumeParked bool
		want         []string
	}{
		{"DoNotWaitForThePark", false, []string{"loom", "start", "--no-wait"}},
		{"ResumeParkedPassesItsFlagOn", true, []string{"loom", "start", "--no-wait", "--resume-parked"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := childStartArgs(tt.resumeParked); !slices.Equal(got, tt.want) {
				t.Errorf("childStartArgs(%v) = %q; want %q", tt.resumeParked, got, tt.want)
			}
		})
	}
}

// TestChildSpawnError asserts a child bootstrap's exit status is turned into a diagnosis.
// A non-zero exit carries the child's own output, and a silent child passes the run error through.
// A nil run error stays nil, and over-long output is truncated with an explicit marker.
// The truncation lands on a valid UTF-8 boundary even when a multi-byte rune straddles the cut.
// A naive byte slice at maxChildOutputInError can land mid-rune and embed an invalid tail.
// Only the start refusal of kind shedrun.StartNotParkedKind reaches InnerRun as battenshed.ErrChildNotParked.
// Only one of kind shedrun.StartDriverBusyKind reaches it as battenshed.ErrChildDriverBusy;
// wherever it sits in the output.
// Only one of kind shedrun.StartDriverStartingKind reaches it as battenshed.ErrChildDriverStarting.
// Only one of kind shedrun.StartParkedKind reaches it as battenshed.ErrChildParked.
// Only one of kind shedrun.StartPausedKind carries the refusal mark shedengine.RefusalPause.
func TestChildSpawnError(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	runErr := errors.New("exit status 1")
	longOutput := strings.Repeat("x", maxChildOutputInError+50)
	notParkedLine := `{"error":"loom: the driver has not parked yet","kind":"` + shedrun.StartNotParkedKind + `","ok":false}`
	driverBusyLine := `{"error":"loom: the input box holds a draft","kind":"` + shedrun.StartDriverBusyKind + `","ok":false}`
	shedBusyLine := `{"error":"shedengine: another run holds the run lock","kind":"` + shedengine.ShedBusyKind + `","ok":false}`

	tests := []struct {
		name          string
		runErr        error
		childOutput   string
		wantNil       bool
		wantNotParked bool
		wantBusy      bool
		wantStarting  bool
		wantParked    bool
		wantRunBusy   bool
		wantOwner     string
		wantRefusal   shedengine.RefusalKind
		wantSubstr    []string
	}{
		{
			name:        "paused_refusal_is_marked_as_a_pause_refusal",
			runErr:      runErr,
			childOutput: `{"error":"pause: a hub-wide pause has held this run","kind":"` + shedrun.StartPausedKind + `","ok":false}`,
			wantRefusal: shedengine.RefusalPause,
			wantSubstr:  []string{"exit status 1", "hub-wide pause"},
		},
		{
			name:        "owned_elsewhere_refusal_wraps_the_owner_error_naming_the_owner",
			runErr:      runErr,
			childOutput: "log noise\n" + `{"error":"loom: this run is owned by machine","kind":"` + shedrun.StartOwnedElsewhereKind + `","ok":false,"owner":"laptop"}` + "\n",
			wantOwner:   "laptop",
			wantSubstr:  []string{"exit status 1", "owned by machine"},
		},
		{
			name:        "driver_busy_refusal_wraps_its_own_sentinel_and_not_the_not_parked_one",
			runErr:      runErr,
			childOutput: driverBusyLine,
			wantBusy:    true,
			wantSubstr:  []string{"exit status 1", "holds a draft"},
		},
		{
			name:         "driver_starting_refusal_wraps_its_own_sentinel",
			runErr:       runErr,
			childOutput:  `{"error":"loom: the driver is alive but has not taken its driver lock yet","kind":"` + shedrun.StartDriverStartingKind + `","ok":false}`,
			wantStarting: true,
			wantSubstr:   []string{"exit status 1", "driver lock"},
		},
		{
			name:        "parked_refusal_wraps_its_own_sentinel",
			runErr:      runErr,
			childOutput: `{"error":"loom: the run is parked at Dependency-Await until its dependencies land","kind":"` + shedrun.StartParkedKind + `","ok":false}`,
			wantParked:  true,
			wantSubstr:  []string{"exit status 1", "parked at Dependency-Await"},
		},
		{
			name:        "shed_busy_refusal_wraps_the_run_busy_sentinel",
			runErr:      runErr,
			childOutput: shedBusyLine,
			wantRunBusy: true,
			wantSubstr:  []string{"exit status 1", "run lock"},
		},
		{
			name:        "a_busy_kind_on_a_success_envelope_wraps_neither",
			runErr:      runErr,
			childOutput: `{"kind":"` + shedrun.StartDriverBusyKind + `","ok":true}`,
			wantSubstr:  []string{"exit status 1"},
		},
		{
			name:        "nil_run_error_stays_nil",
			runErr:      nil,
			childOutput: `{"ok":true}`,
			wantNil:     true,
		},
		{
			name:        "output_is_folded_into_the_error",
			runErr:      runErr,
			childOutput: `{"error":"shedrun: refusing to overwrite with disagreeing seed","ok":false}`,
			wantSubstr:  []string{"exit status 1", "disagreeing seed"},
		},
		{
			name:          "not_parked_refusal_wraps_the_sentinel_and_the_run_error",
			runErr:        runErr,
			childOutput:   notParkedLine,
			wantNotParked: true,
			wantSubstr:    []string{"exit status 1", "not parked yet"},
		},
		{
			name:          "not_parked_refusal_after_log_noise_still_wraps_the_sentinel",
			runErr:        runErr,
			childOutput:   "log noise\n" + notParkedLine + "\n",
			wantNotParked: true,
			wantSubstr:    []string{"exit status 1"},
		},
		{
			name:        "another_refusal_is_not_the_sentinel",
			runErr:      runErr,
			childOutput: `{"error":"loom: some other refusal","ok":false}`,
			wantSubstr:  []string{"exit status 1", "some other refusal"},
		},
		{
			name:        "another_refusal_kind_is_not_the_sentinel",
			runErr:      runErr,
			childOutput: `{"error":"x","kind":"busy","ok":false}`,
			wantSubstr:  []string{"exit status 1"},
		},
		{
			name:        "non_json_output_naming_the_kind_is_not_the_sentinel",
			runErr:      runErr,
			childOutput: `not json ` + shedrun.StartNotParkedKind,
			wantSubstr:  []string{"exit status 1"},
		},
		{
			name:        "silent_child_passes_the_run_error_through",
			runErr:      runErr,
			childOutput: "   \n  ",
			wantSubstr:  []string{"exit status 1"},
		},
		{
			name:        "over_long_output_is_truncated_visibly",
			runErr:      runErr,
			childOutput: longOutput,
			wantSubstr:  []string{"exit status 1", "... (truncated)"},
		},
		{
			name:        "truncation_keeps_a_straddling_multi_byte_rune_whole",
			runErr:      runErr,
			childOutput: strings.Repeat("x", maxChildOutputInError-1) + "€ trailing text after the cut point",
			wantSubstr:  []string{"exit status 1", "... (truncated)"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := childSpawnError(tt.runErr, tt.childOutput)
			if tt.wantNil {
				if got != nil {
					t.Fatalf("childSpawnError(nil, %q) = %v; want nil", tt.childOutput, got)
				}
				return
			}
			if got == nil {
				t.Fatalf("childSpawnError(%v, ...) = nil; want an error", tt.runErr)
			}
			if !errors.Is(got, tt.runErr) {
				t.Errorf("childSpawnError(...) does not unwrap to the run error; want errors.Is to hold")
			}
			if errors.Is(got, battenshed.ErrChildNotParked) != tt.wantNotParked {
				t.Errorf("childSpawnError(...) = %v; errors.Is(ErrChildNotParked) = %v, want %v", got, !tt.wantNotParked, tt.wantNotParked)
			}
			if errors.Is(got, battenshed.ErrChildDriverBusy) != tt.wantBusy {
				t.Errorf("childSpawnError(...) = %v; errors.Is(ErrChildDriverBusy) = %v, want %v", got, !tt.wantBusy, tt.wantBusy)
			}
			if errors.Is(got, battenshed.ErrChildDriverStarting) != tt.wantStarting {
				t.Errorf("childSpawnError(...) = %v; errors.Is(ErrChildDriverStarting) = %v, want %v", got, !tt.wantStarting, tt.wantStarting)
			}
			if errors.Is(got, battenshed.ErrChildParked) != tt.wantParked {
				t.Errorf("childSpawnError(...) = %v; errors.Is(ErrChildParked) = %v, want %v", got, !tt.wantParked, tt.wantParked)
			}
			if errors.Is(got, battenshed.ErrChildRunBusy) != tt.wantRunBusy {
				t.Errorf("childSpawnError(...) = %v; errors.Is(ErrChildRunBusy) = %v, want %v", got, !tt.wantRunBusy, tt.wantRunBusy)
			}
			var owned *battenshed.ChildOwnedElsewhereError
			if gotOwned := errors.As(got, &owned); gotOwned != (tt.wantOwner != "") || (gotOwned && owned.Owner != tt.wantOwner) {
				t.Errorf("childSpawnError(...) = %v; errors.As(ChildOwnedElsewhereError) = %v with owner %v, want owner %q", got, gotOwned, owned, tt.wantOwner)
			}
			if refusal := shedengine.RefusalOf(got); refusal != tt.wantRefusal {
				t.Errorf("childSpawnError(...) = %v; RefusalOf = %q, want %q", got, refusal, tt.wantRefusal)
			}
			for _, want := range tt.wantSubstr {
				if !strings.Contains(got.Error(), want) {
					t.Errorf("childSpawnError(...) = %q; want it to contain %q", got.Error(), want)
				}
			}
			if !utf8.ValidString(got.Error()) {
				t.Errorf("childSpawnError(...) = %q; want valid UTF-8", got.Error())
			}
			if len(got.Error()) > maxChildOutputInError+200 {
				t.Errorf("childSpawnError(...) produced %d bytes; want the output capped near maxChildOutputInError", len(got.Error()))
			}
		})
	}
}

// TestTaskWorktree_AbsentPairIsAnAnswerAndANamedRefusal asserts an absent task worktree is reported on its own terms.
// taskWorktreePresent, the create row's idempotency probe, answers false with no error,
// so an absent worktree still reaches fabric's own create rather than short-circuiting the row.
// taskWorktreeLocation names the run and the expected path and points at the resume.
// It never suggests a fabric command that would mutate prime itself,
// and it does not fail with the resolver's generic "not a git repository" error.
//
// The present case needs a real git worktree, so an integration test covers it:
// TestTaskPair_ServesEverySeamAndRowThenTearsDownOnAResumedRun.
// This suite stays untagged and never spawns git.
//
//testtiming:keep pins the absent-pair answer and the refusal's wording, which the covering tests never assert
func TestTaskWorktree_AbsentPairIsAnAnswerAndANamedRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	prime := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "code", AnchorRel: "."}

	present, err := taskWorktreePresent(prime, "never-created")
	if err != nil {
		t.Fatalf("taskWorktreePresent(prime, \"never-created\") error = %v; want nil", err)
	}
	if present {
		t.Error("taskWorktreePresent(prime, \"never-created\") = true; want false")
	}

	_, err = taskWorktreeLocation(prime, "never-created")
	if err == nil {
		t.Fatal("taskWorktreeLocation(prime, \"never-created\") = nil error; want a named refusal")
	}
	for _, want := range []string{"never-created", "is not present at", "lym batten run never-created", "repeating the refused command"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("taskWorktreeLocation(...) = %q; want it to contain %q", err.Error(), want)
		}
	}
	if strings.Contains(err.Error(), "lym fabric checkout") {
		t.Errorf("taskWorktreeLocation(...) = %q; want it to never suggest \"lym fabric checkout\" -- run from prime, that command mutates prime's own branch rather than restoring the missing task worktree", err.Error())
	}
	if strings.Contains(err.Error(), "so a resumed run reaches a fresh create") {
		t.Errorf("taskWorktreeLocation(...) = %q; want it to never promise that deleting branches alone rewinds the run -- the resumed run re-enters its persisted row, not Worktree-Create", err.Error())
	}
	if strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("taskWorktreeLocation(...) = %q; want the absent-pair case reported on its own terms, not as a resolver failure", err.Error())
	}
}

// TestCreateRefusal_LeftoverBranchRemedyNeverNamesCheckout asserts the create closure's refusals:
// a dirty source; a task branch left locally or on origin; a non-worktree directory at the task worktree's path;
// a registered worktree there that does not resolve. Each becomes a precondition error naming their way forward.
// A leftover branch is remedied by the cancel verb, never by "lym fabric checkout".
// That command, run from prime, switches prime itself.
// Every other create error, a remote leftover on another branch included, passes through unchanged.
func TestCreateRefusal_LeftoverBranchRemedyNeverNamesCheckout(t *testing.T) {
	tiergate.Require(t, 0)
	const taskBranch = "lym-some-slug"
	leftover := &fabricengine.ErrBranchExists{Branch: taskBranch}
	dirty := &fabricengine.ErrSourceDirty{Paths: []string{"a.go", "dir/b.go"}}
	remoteOnTask := &fabricengine.ErrRemoteLeftover{Slug: "some-slug", Branch: taskBranch, RemoteTip: "0123456789abcdef"}
	remoteOnRecords := &fabricengine.ErrRemoteLeftover{Slug: "some-slug", Branch: taskBranch + "-records", RemoteTip: "0123456789abcdef"}
	other := errors.New("some other create failure")
	leftoverWayForward := []string{"lym batten cancel some-slug --remove", `then "lym batten run some-slug"`}

	tests := []struct {
		name        string
		err         error
		wantContain []string
		wantSame    bool
		// taskPathStands reports whether the task worktree's path holds a registered worktree.
		taskPathStands bool
	}{
		{"LeftoverBranch", leftover, append([]string{"task branch " + taskBranch + " is left from an earlier pair of this slug"}, leftoverWayForward...), false, false},
		{"WrappedLeftoverBranch", fmt.Errorf("create: %w", leftover), leftoverWayForward, false, false},
		{"BareSourceDirty", dirty, []string{"uncommitted tracked changes: a.go, dir/b.go", "commit or revert", `"lym batten run some-slug" again`}, false, false},
		{"WrappedSourceDirty", fmt.Errorf("create: %w", dirty), []string{"a.go, dir/b.go", "commit or revert"}, false, false},
		{"RemoteLeftoverOnTheTaskBranch", remoteOnTask, append([]string{"task branch " + taskBranch + " is left on origin"}, leftoverWayForward...), false, false},
		{"TaskPathTaken", &fabricengine.ErrTaskPathTaken{Path: "/hub/some-slug"}, []string{"the directory /hub/some-slug stands where the task worktree goes and is not a worktree", "delete it", `"lym batten run some-slug" again`}, false, false},
		{"TaskPathTakenByARegisteredWorktree", &fabricengine.ErrTaskPathTaken{Path: "/hub/some-slug"}, []string{"the task worktree /hub/some-slug is registered but does not resolve as a worktree", `"lym fabric remove --force some-slug"`, "then resume this run to create it fresh"}, false, true},
		{"RemoteLeftoverOnAnotherBranch", remoteOnRecords, nil, true, false},
		{"OtherError", other, nil, true, false},
		{"NilError", nil, nil, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := createRefusal(tt.err, "some-slug", taskBranch, func() bool { return tt.taskPathStands })
			if tt.wantSame {
				if got != tt.err {
					t.Fatalf("createRefusal(%v) = %v; want the same error passed through", tt.err, got)
				}
				return
			}
			var precondition *battenshed.PreconditionError
			if !errors.As(got, &precondition) {
				t.Fatalf("createRefusal(%v) = %v; want a *battenshed.PreconditionError", tt.err, got)
			}
			if !errors.Is(got, tt.err) {
				t.Errorf("createRefusal(%v) = %v; want it to wrap its cause", tt.err, got)
			}
			for _, want := range tt.wantContain {
				if !strings.Contains(got.Error(), want) {
					t.Errorf("createRefusal(...) = %q; want it to contain %q", got.Error(), want)
				}
			}
			if strings.Contains(got.Error(), "lym fabric checkout") || strings.Contains(got.Error(), "git stash") {
				t.Errorf("createRefusal(...) = %q; want it to never name \"lym fabric checkout\" or \"git stash\"", got.Error())
			}
		})
	}
}

// TestTeardownRequest_ClearsStrayAndLandsTheRemovalRemotely asserts the batten-driven teardown request names the slug.
// It removes the remote branch and marks the entry landed.
// It clears a directory left at the task worktree's path and never forces.
func TestTeardownRequest_ClearsStrayAndLandsTheRemovalRemotely(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := teardownRequest("some-slug")

	if got.Slug != "some-slug" || got.Force {
		t.Errorf("teardownRequest Slug, Force = %q, %v; want %q, false", got.Slug, got.Force, "some-slug")
	}
	if !got.Remote || !got.Landed || !got.ClearStray {
		t.Errorf("teardownRequest Remote, Landed, ClearStray = %v, %v, %v; want true, true, true", got.Remote, got.Landed, got.ClearStray)
	}
}

// TestTeardownRefusal_RecordsRemedyNamesCommitRecordsNeverForce asserts the sibling-dirt refusal's wording.
// The refusal names batten's own recovery:
// inspect the sibling's out-of-pathspec content, commit or remove it by hand, then resume.
// It never names --force.
// A failed archive and a still-running push of the pair each name the resume.
// A directory kept at the task worktree's path also names the resume.
// Every other teardown error passes through unchanged.
func TestTeardownRefusal_RecordsRemedyNamesCommitRecordsNeverForce(t *testing.T) {
	tiergate.Require(t, 0)
	dirty := fmt.Errorf("remove: %w", fabricengine.ErrPairSiblingDirty)

	got := teardownRefusal(dirty, "some-slug")
	if got == nil {
		t.Fatal("teardownRefusal(sibling dirty) = nil; want a reworded refusal")
	}
	if !errors.Is(got, fabricengine.ErrPairSiblingDirty) {
		t.Errorf("teardownRefusal(sibling dirty) = %v; want it to still wrap ErrPairSiblingDirty", got)
	}
	for _, want := range []string{"some-slug", "sibling worktree under the hub", "outside the run record paths", "commit or remove that content by hand", "lym batten run some-slug"} {
		if !strings.Contains(got.Error(), want) {
			t.Errorf("teardownRefusal(sibling dirty) = %q; want it to contain %q", got.Error(), want)
		}
	}
	if strings.Contains(got.Error(), "--force") {
		t.Errorf("teardownRefusal(sibling dirty) = %q; want it to never name --force", got.Error())
	}

	archiveFailed := fmt.Errorf("%w: push refused", fabricengine.ErrArchiveFailed)
	got = teardownRefusal(archiveFailed, "some-slug")
	if !errors.Is(got, fabricengine.ErrArchiveFailed) {
		t.Errorf("teardownRefusal(archive failed) = %v; want it to still wrap ErrArchiveFailed", got)
	}
	for _, want := range []string{"left in place", "push refused", "fix the failure named here", "lym batten run some-slug"} {
		if !strings.Contains(got.Error(), want) {
			t.Errorf("teardownRefusal(archive failed) = %q; want it to contain %q", got.Error(), want)
		}
	}
	if strings.Contains(got.Error(), "--force") {
		t.Errorf("teardownRefusal(archive failed) = %q; want it to never name --force", got.Error())
	}

	pushRunning := fmt.Errorf("remove: %w", fabricengine.ErrPairPushRunning)
	got = teardownRefusal(pushRunning, "some-slug")
	if !errors.Is(got, fabricengine.ErrPairPushRunning) {
		t.Errorf("teardownRefusal(push running) = %v; want it to still wrap ErrPairPushRunning", got)
	}
	for _, want := range []string{"left in place", "a push of it is still running", "lym batten run some-slug"} {
		if !strings.Contains(got.Error(), want) {
			t.Errorf("teardownRefusal(push running) = %q; want it to contain %q", got.Error(), want)
		}
	}
	if strings.Contains(got.Error(), "--force") {
		t.Errorf("teardownRefusal(push running) = %q; want it to never name --force", got.Error())
	}

	strayKept := fmt.Errorf("%w: delete failed", fabricengine.ErrStrayPathKept)
	got = teardownRefusal(strayKept, "some-slug")
	if !errors.Is(got, fabricengine.ErrStrayPathKept) {
		t.Errorf("teardownRefusal(stray kept) = %v; want it to still wrap ErrStrayPathKept", got)
	}
	for _, want := range []string{"was removed", "delete failed", "once it is deleted", "lym batten run some-slug"} {
		if !strings.Contains(got.Error(), want) {
			t.Errorf("teardownRefusal(stray kept) = %q; want it to contain %q", got.Error(), want)
		}
	}

	other := errors.New("the task worktree has uncommitted changes")
	if got := teardownRefusal(other, "some-slug"); got != other {
		t.Errorf("teardownRefusal(other) = %v; want the same error passed through", got)
	}
}

// TestFinishRemoval asserts that a removal finding nothing of the pair reports done.
// That is the state a process killed right after Remove succeeded leaves.
// shedengine persists the transition only after the producer returns, so teardown must not strand the run.
// A finished half-removed pair reports done.
// A remote branch left behind halts the row resumable.
// No verdict names a sibling-remnant refusal or the fabric prune remedy.
// The real half-removed state is driven at the integration tier.
//
//testtiming:keep pins that no removal verdict names the retired fabric prune remedy, which the integration steps never assert
func TestFinishRemoval(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slug = "half-torn"

	tests := []struct {
		name       string
		result     fabriclayout.RemoveResult
		removeErr  error
		wantErr    bool
		wantSubstr []string
	}{
		{
			name:      "NotFoundIsDone",
			removeErr: fmt.Errorf("remove: %w: nothing of %q remains", fabricengine.ErrPairNotFound, slug),
		},
		{name: "FinishedHalfRemovedPairIsDone", result: fabriclayout.RemoveResult{Finished: true}},
		{
			name:       "RemoteBranchErrorHaltsResumable",
			result:     fabriclayout.RemoveResult{RemoteBranchError: "push refused"},
			wantErr:    true,
			wantSubstr: []string{slug, "push refused", "re-run lym batten run " + slug + " to retry the deletion"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := finishRemoval(tt.result, tt.removeErr, slug)
			if !tt.wantErr {
				if err != nil {
					t.Errorf("finishRemoval(%s) = %v; want nil", tt.name, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("finishRemoval(%s) = nil; want the row to halt resumable", tt.name)
			}
			for _, want := range tt.wantSubstr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("finishRemoval(%s) = %q; want it to contain %q", tt.name, err.Error(), want)
				}
			}
			if strings.Contains(err.Error(), "lym fabric prune") {
				t.Errorf("finishRemoval(%s) = %q; want it to never name lym fabric prune", tt.name, err.Error())
			}
		})
	}
}

// TestOwnerVerdictOf asserts that a run-scope report maps onto the owner verdict.
// An owned-elsewhere entry of the slug names its owner.
// An active entry, and a report without the slug, read as owned here.
// An unreachable report reads as unreachable.
func TestOwnerVerdictOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		report fabriclayout.OriginReport
		want   battenshed.OwnerVerdict
	}{
		{
			name:   "owned_elsewhere_entry_names_its_owner_and_adopt_subject",
			report: fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: "other", State: fabriclayout.EntryActive}, {Slug: "task", State: fabriclayout.EntryOwnedElsewhere, Owner: "laptop", AdoptSubject: "beam"}}},
			want:   battenshed.OwnerVerdict{Owner: "laptop", AdoptSubject: "beam", Elsewhere: true},
		},
		{
			name:   "active_entry_is_owned_here",
			report: fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: "task", State: fabriclayout.EntryActive}}},
		},
		{
			name:   "unreachable_report_is_unreachable",
			report: fabriclayout.OriginReport{Unreachable: true},
			want:   battenshed.OwnerVerdict{Unreachable: true},
		},
		{
			name:   "report_without_the_slug_is_owned_here",
			report: fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: "other", State: fabriclayout.EntryOwnedElsewhere, Owner: "laptop"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := ownerVerdictOf(tt.report, "task"); got != tt.want {
				t.Errorf("ownerVerdictOf(%s) = %+v; want %+v", tt.name, got, tt.want)
			}
		})
	}
}
