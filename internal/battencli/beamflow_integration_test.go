// beamflow_integration_test.go tests two flows over hubs holding a beam.
// One covers the start guard, the forks of a beam's members and a beam's landing prerequisites over a dirty prime.
// The other covers a beam's parents, the batten verbs run through a beam and batten's notices.

package battencli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/desktoplauncher"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxrec"
)

func TestBeamFlow_GuardForksAndLandingPrerequisitesHoldOverADirtyPrime(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const guardedSlug = "guarded-task"
	h := copyRegistered(t, &beamTemplate)
	boardkit.InstallReplay(t)
	readme := filepath.Join(h.PrimeWorktree(), "README")
	clean, err := os.ReadFile(readme)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(readme, append(clean, "dirt\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	owners := boardengine.Owners{Prime: "here", Entries: map[string]boardengine.OwnerEntry{}}
	assertNothingWritten := func(t *testing.T, fake *fakeOwners) {
		t.Helper()
		if fake.pulls != 0 || len(fake.sets) != 0 {
			t.Errorf("owner seams saw %d pulls and writes %v; want none", fake.pulls, fake.sets)
		}
		assertNoRunWritten(t, h.Location, guardedSlug)
	}

	t.Run("DirtyTrackedFileRefusesTheRun", func(t *testing.T) {
		fake := &fakeOwners{machine: "here", owners: owners}
		c := &battenCLI{owner: fake.seams()}

		_, err := c.armAt(h.Location, guardedSlug, true, "run")

		if err == nil {
			t.Fatal("armAt(run) over a dirty source = nil; want a refusal")
		}
		for _, want := range []string{"README", "commit or revert"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("armAt(run) error = %q; want it to carry %q", err.Error(), want)
			}
		}
		assertNothingWritten(t, fake)
	})

	t.Run("RunOfTheBeamFromInsideItRefusesBeforeAnyWrite", func(t *testing.T) {
		beam := resolvePair(t, h, "b")
		primeName, err := fabricengine.PrimeName(h.Location)
		if err != nil {
			t.Fatal(err)
		}
		fake := &fakeOwners{machine: "here", owners: owners}
		c := &battenCLI{owner: fake.seams()}

		_, err = c.armAt(beam, "b", true, "run")

		if err == nil || !strings.Contains(err.Error(), `"`+primeName+`"`) {
			t.Fatalf("armAt(run) of the beam from inside it = %v; want a refusal naming the beam's parent %q", err, primeName)
		}
		if fake.pulls != 0 || len(fake.sets) != 0 {
			t.Errorf("owner seams saw %d pulls and writes %v; want none", fake.pulls, fake.sets)
		}
		assertNoRunWritten(t, h.Location, "b")
	})

	t.Run("RunOnTheDirtySourceRefusesOnTheEnvelopeWithNoSeed", func(t *testing.T) {
		var out bytes.Buffer
		clihelp.ExecuteIn(Command(), h.PrimeWorktree(), &out, []string{"run", guardedSlug})

		envelope.RequireErr(t, out.String(), "README")
		assertNoRunWritten(t, h.Location, guardedSlug)
	})

	seedBeamFlowBoard(t, h)
	cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(h.Location))
	if err != nil {
		t.Fatalf("load the fabric config: %v", err)
	}
	mustRunGit(t, h.PrimeWorktree(), "branch", cfg.BranchPrefix+"left")

	parentOf := func(t *testing.T, slug string) string {
		t.Helper()
		origin, found, err := fabricengine.ReadOriginFor(h.Location, slug)
		if err != nil || !found {
			t.Fatalf("read the origin record of %q: found=%v err=%v", slug, found, err)
		}
		return origin.ParentWorktree
	}
	heldAtFinalize := func(string) (string, bool, error) { return "running · Finalize", true, nil }
	wantHeldRefusal := func(t *testing.T, member string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("CreateWorktree(%s) = nil; want the member-hold refusal", member)
		}
		for _, want := range []string{"lym batten cancel " + member, "lym batten run " + member, "lym batten status b", "lym board upsert"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("CreateWorktree(%s) = %q; want it to carry %q", member, err.Error(), want)
			}
		}
		if _, statErr := os.Stat(fabricengine.WorktreePath(h.Location, member)); !os.IsNotExist(statErr) {
			t.Errorf("the pair of %s is still there after the refusal (stat error %v); want it removed", member, statErr)
		}
	}

	t.Run("RunArmedFromTheBeamForksTheMemberFromItWhileThePrimeIsDirty", func(t *testing.T) {
		prime, err := ResolveBattenPrime(resolvePair(t, h, "b"))
		if err != nil {
			t.Fatalf("ResolveBattenPrime(b): %v", err)
		}
		c := &battenCLI{location: prime}
		if err := c.wire(prime, "armed"); err != nil {
			t.Fatalf("wire(armed): %v", err)
		}
		if err := c.env.CreateWorktree(context.Background(), holdNothing); err != nil {
			t.Fatalf("CreateWorktree(armed): %v", err)
		}
		if got := parentOf(t, "armed"); got != "b" {
			t.Errorf("origin of armed names parent worktree %q; want b", got)
		}
	})

	t.Run("LocalBranchLeftFromARemovedPairIsRefused", func(t *testing.T) {
		c := wireForHub(t, h, "left", nil)
		err := c.env.CreateWorktree(context.Background(), holdNothing)
		var exists *fabricengine.ErrBranchExists
		if !errors.As(err, &exists) {
			t.Fatalf("CreateWorktree(left) = %v; want ErrBranchExists", err)
		}
	})

	t.Run("BeamProjectForksFromItsParentBeamUnmarked", func(t *testing.T) {
		c := wireForHub(t, h, "inner", nil)
		if err := c.env.CreateWorktree(context.Background(), holdNothing); err != nil {
			t.Fatalf("CreateWorktree(inner): %v", err)
		}
		origin, found, err := fabricengine.ReadOriginFor(h.Location, "inner")
		if err != nil || !found {
			t.Fatalf("read the origin record of inner: found=%v err=%v", found, err)
		}
		if origin.ParentWorktree != "b" || origin.Beam {
			t.Errorf("origin of inner = parent %q, beam %v; want parent b and no beam mark, since Beam-Up marks it", origin.ParentWorktree, origin.Beam)
		}
	})

	t.Run("BeamProjectWhoseParentBeamHasNoPairHereIsRefusedNamingItsCreate", func(t *testing.T) {
		c := wireForHub(t, h, "orphan", nil)
		err := c.env.CreateWorktree(context.Background(), holdNothing)
		if err == nil || !strings.Contains(err.Error(), "lym beam create far") {
			t.Fatalf("CreateWorktree(orphan) = %v; want a refusal naming `lym beam create far`", err)
		}
	})

	t.Run("MemberWhoseBeamHoldsAfterItsPairIsMadeLosesThePair", func(t *testing.T) {
		c := wireForHub(t, h, "late", nil)
		c.beamHold = heldAtFinalize
		holds := &countingHold{}
		wantHeldRefusal(t, "late", c.env.CreateWorktree(context.Background(), holds.hold))
		// One hold for Add, and one for the removal of the held member's pair.
		if holds.takes != 2 || holds.releases != 2 {
			t.Errorf("prime lock takes/releases = %d/%d; want 2/2", holds.takes, holds.releases)
		}
	})

	t.Run("TaskOfAGroupingProjectForksFromThePrime", func(t *testing.T) {
		parent, err := beamForkParent(h.Location, "grouped", func(beam string) (bool, error) {
			t.Errorf("origin probed for beam %q; want no probe for a task outside any beam", beam)
			return false, nil
		})
		if err != nil || parent != "" {
			t.Errorf("beamForkParent(grouped) = %q, %v; want the prime, \"\", and nil", parent, err)
		}
	})

	// The landing prerequisites reuse the pairs the forks made.
	// b is the beam holding members, inner is its sub-beam, and left is a task of b with no pair.
	// The sub-beam's pair is marked here, as the beam-up step marks it, so the guard judges it a resumed beam pair.
	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machine name: %v", err)
	}
	// A pair forks only from a clean source, so the prime's dirt is lifted while these pairs are made.
	dirty, err := os.ReadFile(readme)
	if err != nil {
		t.Fatal(err)
	}
	filekit.Write(t, readme, string(clean))
	for _, slug := range []string{"made", "gone", "landed", "promoted"} {
		hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true, Beam: true})
	}
	filekit.Write(t, readme, string(dirty))
	if err := os.Remove(fabricengine.OriginRecordPathFor(h.Location, "gone")); err != nil {
		t.Fatalf("lose the origin record of gone: %v", err)
	}
	if _, err := fabricengine.MarkBeam(fabricengine.NewMutations(""), h.Location, "inner"); err != nil {
		t.Fatalf("mark the beam pair of inner: %v", err)
	}
	board := openHubBoard(t, h)
	for _, slug := range []string{"made", "gone"} {
		if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": slug, "kind": "project", "labels": []string{"bug"}}); err != nil {
			t.Fatalf("seed board entry %v: %v", slug, err)
		}
	}
	if _, err := board.UpsertTask(map[string]any{"slug": "promoted", "title": "promoted", "kind": "task", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("seed board entry promoted: %v", err)
	}
	// A new task is a draft, which a fresh run refuses.
	if err := board.SetStatus("promoted", nil); err != nil {
		t.Fatalf("release board task promoted: %v", err)
	}
	beams := boardengine.OwnerRequest{Machine: machine, Slugs: []string{"made", "gone"}, Beam: true}
	if _, err := boardengine.SetOwners(h.BoardDir(), beams); err != nil {
		t.Fatalf("record the beams %v: %v", beams.Slugs, err)
	}

	for _, slug := range []string{"made", "inner"} {
		t.Run(slug+"PassesTheGuardWithThePrimeDirtyAndReachesTheSkip", func(t *testing.T) {
			if err := hubStartGuard(h.Location, slug).refuse(slug, "run", shedengine.Status{}, false, false); err != nil {
				t.Fatalf("start guard for %s = %v; want it passed", slug, err)
			}
			c := wireForHub(t, h, slug, nil)
			if err := c.env.CreateWorktree(context.Background(), holdNothing); err != nil {
				t.Fatalf("CreateWorktree(%s) = %v; want the skip over the complete pair", slug, err)
			}
		})
	}

	t.Run("BeamWhoseOriginRecordIsLostIsRefusedNamingReconcile", func(t *testing.T) {
		err := hubStartGuard(h.Location, "gone").refuse("gone", "run", shedengine.Status{}, false, false)
		if err == nil || !strings.Contains(err.Error(), "lym fabric reconcile") || strings.Contains(err.Error(), "cancel") {
			t.Fatalf("start guard for gone = %v; want a refusal naming `lym fabric reconcile` and no cancel", err)
		}
	})

	runShed := shedengine.Status{CurrentProducer: battenrecipe.NameRunShed}
	t.Run("MarkedPairTheBoardNoLongerHoldsResumes", func(t *testing.T) {
		if err := hubStartGuard(h.Location, "landed").refuse("landed", "run", runShed, true, true); err != nil {
			t.Errorf("start guard for landed = %v; want it passed", err)
		}
	})

	t.Run("MarkedPairOfATaskIsRefusedNamingTheCancel", func(t *testing.T) {
		err := hubStartGuard(h.Location, "promoted").refuse("promoted", "run", runShed, true, true)
		if err == nil || !strings.Contains(err.Error(), "carries the beam mark") || !strings.Contains(err.Error(), "lym batten cancel promoted --remove") {
			t.Errorf("start guard for promoted = %v; want the promote refusal naming the cancel", err)
		}
	})

	t.Run("MarkedPairOfATaskWhoseWorkReachedItsParentPasses", func(t *testing.T) {
		atTeardown := shedengine.Status{CurrentProducer: battenrecipe.NameWorktreeTeardown}
		if err := hubStartGuard(h.Location, "promoted").refuse("promoted", "run", atTeardown, true, true); err != nil {
			t.Errorf("start guard for promoted at Worktree-Teardown = %v; want it passed", err)
		}
	})

	t.Run("GroupingProjectWhoseRunIsOnRecordIsRefused", func(t *testing.T) {
		err := hubStartGuard(h.Location, "g").refuse("g", "run", runShed, true, true)
		if err == nil || !strings.Contains(err.Error(), "grouping project") {
			t.Errorf("start guard for g = %v; want the grouping project refusal", err)
		}
	})

	t.Run("MemberHoldsAPairOnlyThroughARegisteredWorktree", func(t *testing.T) {
		// inner is a registered worktree;
		// left gets a plain directory at its task worktree path.
		if err := os.MkdirAll(filepath.Join(fabricengine.WorktreePath(h.Location, "left"), "obj"), 0o755); err != nil {
			t.Fatalf("plant a plain directory at the task worktree path of left: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(fabricengine.WorktreePath(h.Location, "left")) })

		members, err := beamMembers(h.Location, "b")
		if err != nil {
			t.Fatalf("beamMembers(b): %v", err)
		}
		got := map[string]bool{}
		for _, member := range members {
			got[member.Slug] = member.HasPair
			if member.Beam != (member.Slug == "inner") {
				t.Errorf("member %s Beam = %v; want it set for the sub-beam inner alone", member.Slug, member.Beam)
			}
		}
		if hasPair, listed := got["inner"]; !listed || !hasPair {
			t.Errorf("member inner HasPair, listed = %v, %v; want true, true for a registered worktree", hasPair, listed)
		}
		if hasPair, listed := got["left"]; !listed || hasPair {
			t.Errorf("member left HasPair, listed = %v, %v; want false, true for a plain directory", hasPair, listed)
		}
		if hasPair, listed := got["nested"]; !listed || hasPair {
			t.Errorf("member nested HasPair, listed = %v, %v; want false, true through a grouping project", hasPair, listed)
		}
	})

	t.Run("BeamWithMembersIsRefusedNamingEachOpenEntry", func(t *testing.T) {
		err := BeamLandRefusal(h.Location, "b")
		if err == nil {
			t.Fatal("BeamLandRefusal(b) = nil; want a refusal")
		}
		for _, want := range []string{"the open entry left ", "the open entry inner ", "the open entry nested ", "the pair inner "} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("BeamLandRefusal(b) = %q; want it to carry %q", err.Error(), want)
			}
		}
	})

	// The ready flag of the beam is set last, since it refuses every later member create.
	t.Run("MemberOfABeamFlaggedReadyIsRefused", func(t *testing.T) {
		beam := resolvePair(t, h, "b")
		record := pawlengine.ReadyRecord{Slug: "b", SetAt: time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)}
		if err := pawlengine.WriteReady(loomengine.BeamReadyPath(beam), loomengine.BeamReadyLockPath(beam), record); err != nil {
			t.Fatalf("WriteReady(b): %v", err)
		}
		c := wireForHub(t, h, "left", nil)
		err := c.env.CreateWorktree(context.Background(), holdNothing)
		if err == nil || !strings.Contains(err.Error(), "lym batten cancel left --remove") {
			t.Fatalf("CreateWorktree(left) = %v; want a refusal naming `lym batten cancel left --remove`", err)
		}
	})

	// The cancel marker's refusal runs after the prime is clean again.
	t.Run("CancelMarkerRefusesTheStep", func(t *testing.T) {
		if err := os.WriteFile(readme, clean, 0o644); err != nil {
			t.Fatal(err)
		}
		held, err := takeCancelMarker(h.Location, guardedSlug, time.Second)
		if err != nil {
			t.Fatalf("takeCancelMarker: %v", err)
		}
		t.Cleanup(func() { _ = held.release() })
		fake := &fakeOwners{machine: "here", owners: owners}
		c := &battenCLI{owner: fake.seams()}

		_, err = c.armAt(h.Location, guardedSlug, true, "step")

		if err == nil || !strings.Contains(err.Error(), "a cancel of "+guardedSlug+" is under way") {
			t.Fatalf("armAt(step) with a cancel marker = %v; want the cancel refusal", err)
		}
		assertNothingWritten(t, fake)
	})
}

// recordBeamFlowOrchStrand records a strand in the orch state of location, with no session behind it.
// The orch then reads recorded but never live.
func recordBeamFlowOrchStrand(t *testing.T, location *lymcwd.Location) {
	t.Helper()
	if err := orchengine.SaveState(orchcli.PrimePaths(location), orchengine.State{Strand: "guid-" + location.WorktreeName, Phase: orchengine.PhaseIdle}); err != nil {
		t.Fatalf("record the orch strand of %q: %v", location.WorktreeName, err)
	}
}

// startBeamFlowNoticeOrch records a prime orch strand for the hub, in both the orch state and the session state.
// It also runs the hub's mail daemon in the test process.
// No session runs behind the strand,
// so it reads not live and a posted mail waits unread in the daemon's log.
// The notice clients then connect to that daemon and spawn none of their own.
func startBeamFlowNoticeOrch(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	root, err := lymtemp.ProcessRoot()
	if err != nil {
		t.Fatalf("ProcessRoot() = %v; want nil", err)
	}
	geometry, err := hubgeom.CreelGeometry(h.Path, root.Path())
	if err != nil {
		t.Fatalf("CreelGeometry() = %v; want nil", err)
	}
	if err := hubgeom.MakeCreelSocketDir(geometry.SocketPath); err != nil {
		t.Fatalf("MakeCreelSocketDir() = %v; want nil", err)
	}
	receiver := geometry.Shortname + ":orch-held"
	if err := orchengine.SaveState(orchcli.PrimePaths(h.Location), orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1"}); err != nil {
		t.Fatalf("orchengine.SaveState() = %v; want nil", err)
	}
	reedState := &reedengine.ReedState{Strands: []reedengine.Strand{{GUID: "g1", Name: receiver}}}
	if err := reedengine.SaveState(filepath.Join(h.Location.AnchorPath(), lymdirs.DotLymDirName), reedState); err != nil {
		t.Fatalf("reedengine.SaveState() = %v; want nil", err)
	}
	reedGeometry, err := hubgeom.ReedGeometry(h.Location)
	if err != nil {
		t.Fatalf("ReedGeometry() = %v; want nil", err)
	}
	delivery := creelcli.NewHubDelivery(h.Path, tmuxrec.PlayOutside(t, "session-not-started", reedGeometry.SessionName))
	epoch := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	ready := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- creelengine.Run(ctx, creelengine.Options{
			Geometry: geometry, Delivery: delivery, Clock: creelfake.NewClock(epoch), PollClock: creelfake.NewClock(epoch),
			ParentPID: proc.ParentPID, Ready: func() { close(ready) },
		})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("the creel daemon ended before it listened: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the creel daemon did not listen")
	}
}

// beamFlowPostedSubjects returns the subject of each mail the hub's mail daemon logged as posted, oldest first.
func beamFlowPostedSubjects(t *testing.T, h *hubforge.Hub) []string {
	t.Helper()
	reader, err := creelcli.NewProgramClient(h.Location, "CHECK")
	if err != nil {
		t.Fatalf("NewProgramClient() = %v; want nil", err)
	}
	entries, err := reader.Log(creelengine.LogFilter{})
	if err != nil {
		t.Fatalf("Log() = %v; want nil", err)
	}
	var subjects []string
	for _, entry := range entries {
		if entry.Event == "posted" {
			subjects = append(subjects, entry.Subject)
		}
	}
	return subjects
}

// restoreFileAtCleanup puts path back at the test's end: its present content, or no file when none stands now.
func restoreFileAtCleanup(t *testing.T, path string) {
	t.Helper()
	content, readErr := os.ReadFile(path)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("read %s: %v", path, readErr)
	}
	t.Cleanup(func() {
		var err error
		if readErr != nil {
			err = os.Remove(path)
		} else {
			err = os.WriteFile(path, content, 0o644)
		}
		if err != nil {
			t.Errorf("restore %s: %v", path, err)
		}
	})
}

// writeBeamFlowAutonomy writes beam.autonomy under anchor as value.
func writeBeamFlowAutonomy(t *testing.T, anchor, value string) {
	t.Helper()
	path := configengine.ConfigFile(anchor, "beam")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("autonomy: "+value+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

func TestBeamFlow_ParentsVerbsAndNoticesFollowTheBeam(t *testing.T) {
	tiergate.Require(t, 1)
	// It runs without t.Parallel: the strand environment variable is process-global.
	t.Setenv(agentname.StrandNameEnv, "")

	h, primeName := beamHub(t)
	boardkit.InstallReplay(t)

	t.Run("LauncherNamesTheHubsBoardDirectoryShortnameAndFullName", func(t *testing.T) {
		got := HubCatchUp(context.Background(), h.Location, func() ([]string, error) { return nil, nil }).Launcher

		if want := fabriclayout.BoardDir(h.Location.HubPath); got.BoardDir != want || got.Shortname != hubforge.TestShortname {
			t.Errorf("HubCatchUp().Launcher = %q, %q; want %q, %q", got.BoardDir, got.Shortname, want, hubforge.TestShortname)
		}
		wantHubs := []desktoplauncher.Hub{{Shortname: hubforge.TestShortname, FullName: h.Location.RepoName}}
		if hubs, err := got.Hubs(); err != nil || !slices.Equal(hubs, wantHubs) {
			t.Errorf("HubCatchUp().Launcher.Hubs() = %+v, %v; want %+v", hubs, err, wantHubs)
		}
	})

	t.Run("MemberAgentsAreToldTheParentOrchAndAHandBackClosesAnAttempt", func(t *testing.T) {
		c := &battenCLI{location: h.Location, slug: "m"}

		tackler, err := c.loadedTacklerDeps()
		if err != nil {
			t.Fatalf("loadedTacklerDeps() = _, %v; want nil error", err)
		}
		arbiter, err := c.loadedArbiterDeps()
		if err != nil {
			t.Fatalf("loadedArbiterDeps() = _, %v; want nil error", err)
		}

		if tackler.Prompt.ParentName != "tst:b:orch" || arbiter.Prompt.ParentName != "tst:b:orch" {
			t.Errorf("tackler, arbiter ParentName = %q, %q; want tst:b:orch", tackler.Prompt.ParentName, arbiter.Prompt.ParentName)
		}

		key := sheddriver.StopKey{CurrentProducer: "Run-Loom", HistoryLength: 1, State: string(shedengine.StateBlocked)}
		handedBackAt := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
		record := sheddriver.SettleRecord{StopKey: key, Settler: shedrun.SettlerParent, Action: shedrun.SettleHandBack, At: handedBackAt}
		if err := sheddriver.AppendSettleRecord(shedrun.SettleRecords(h.Location, "m"), record); err != nil {
			t.Fatalf("AppendSettleRecord() = %v; want nil", err)
		}
		// The next subtest expects a hub with no run.
		t.Cleanup(func() {
			if err := os.RemoveAll(shedrun.RunDir(h.Location, "m")); err != nil {
				t.Errorf("remove the run of m: %v", err)
			}
		})
		for spawned, want := range map[time.Time]bool{handedBackAt.Add(-time.Minute): true, handedBackAt.Add(time.Minute): false} {
			if got, err := arbiter.Closed(key, spawned); err != nil || got != want {
				t.Errorf("arbiter.Closed(key, %s) = %v, %v; want %v, nil", spawned, got, err, want)
			}
		}
	})

	t.Run("HubRunSlugsListsTheRunsUnderThePrimeAndEveryLocalBeam", func(t *testing.T) {
		got, err := HubRunSlugs(h.Location, NewDobbyParents(h.Location))
		if err != nil {
			t.Fatalf("HubRunSlugs() error = %v; want nil", err)
		}
		if len(got) != 0 {
			t.Errorf("HubRunSlugs() of a hub with no run = %q; want none", got)
		}

		// The beam template's pair "p" is forked from the prime and its member "m" from the beam "b".
		plantBattenRun(t, h, "p")
		plantBattenRun(t, h, "m")
		got, err = HubRunSlugs(h.Location, NewDobbyParents(h.Location))
		if err != nil {
			t.Fatalf("HubRunSlugs() error = %v; want nil", err)
		}
		if want := []string{"m", "p"}; !slices.Equal(got, want) {
			t.Errorf("HubRunSlugs() = %q; want %q", got, want)
		}

		// With b root-driven the prime drives m, and m's owner is read through b.
		// The cache holds both parents from before b's marker turns invalid, as a running dobby's does.
		boardFile := filepath.Join(h.BoardDir(), "board.json")
		restoreFileAtCleanup(t, boardFile)
		filekit.Write(t, boardFile, `{"version":1,"entries":[`+
			`{"id":1,"slug":"b","title":"B","kind":"project","labels":["bug"],"beam":true,"root_driven":true},`+
			`{"id":2,"slug":"m","title":"M","kind":"task","labels":["bug"],"project":"b"}]}`)
		cached := NewDobbyParents(h.Location)
		if driver, err := cached.DriverOf("m", map[string]bool{"b": true}); err != nil || driver != "" {
			t.Fatalf("DriverOf(m) = %q, %v; want the prime, nil", driver, err)
		}
		marker := filepath.Join(h.PairRecordsSibling("b"), lymcwd.AnchorFileName)
		restoreFileAtCleanup(t, marker)
		filekit.Write(t, marker, "../out\n")
		pairs, err := DobbyPairSlugs(h.Location, dobbyengine.Geometry{BoardDir: h.BoardDir()}, cached)
		if want := []string{"p"}; err != nil || !slices.Equal(pairs, want) {
			t.Errorf("DobbyPairSlugs() with an invalid marker on b = %q, %v; want %q, nil", pairs, err, want)
		}

		for _, slug := range []string{"p", "m"} {
			if err := os.RemoveAll(shedrun.RunDir(h.Location, slug)); err != nil {
				t.Fatalf("remove the planted run of %s: %v", slug, err)
			}
		}
	})

	t.Run("VerbsRunFromABeam", func(t *testing.T) {
		const runSlug = "prime-run"
		const doneSlug = "finished-task"
		seedCancelRun(t, h, runSlug, battenrecipe.NameWorktreeCreate, shedengine.StateBlocked, "running · Worktree-Create")
		writeCleanupFile(t, shedrun.StatusFile(h.Location, doneSlug), statusJSON(t, "done"))
		writeCleanupFile(t, shedrun.SeedFile(h.Location, doneSlug), []byte("{}"))
		rels := []string{shedrun.SeedRel(h.Location, doneSlug), shedrun.StatusRel(h.Location, doneSlug)}
		if _, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), h.Location, rels, "test: finished run", fabricengine.EnvSyncOptions()); err != nil || !committed {
			t.Fatalf("commit the finished run: committed=%v err=%v", committed, err)
		}
		beamCwd, memberCwd := h.PairCodeWorktree("b"), h.PairCodeWorktree("m")

		run := func(cwd string, args ...string) string {
			t.Helper()
			var out bytes.Buffer
			clihelp.ExecuteIn(Command(), cwd, &out, args)
			return out.String()
		}

		t.Run("StatusReadsTheRunSeededAtThePrime", func(t *testing.T) {
			got := envelope.RequireOK(t, run(beamCwd, "status", runSlug))
			if got.Raw["state"] != string(shedengine.StateBlocked) || got.Raw["current_producer"] != battenrecipe.NameWorktreeCreate {
				t.Errorf("status from the beam = %v; want the prime's blocked run at Worktree-Create", got.Raw)
			}
		})

		t.Run("ArmingResolvesTheReceiverToThePrime", func(t *testing.T) {
			c := &battenCLI{}
			if _, err := c.armAt(resolvePair(t, h, "b"), runSlug, true, "status"); err != nil {
				t.Fatalf("armAt(status) from the beam = %v; want it admitted", err)
			}
			if c.location.WorktreeName != primeName {
				t.Errorf("receiver location = %q; want the prime %q", c.location.WorktreeName, primeName)
			}
			wantStatus := shedrun.StatusFile(h.Location, runSlug)
			if c.shedPaths.StatusPath != wantStatus {
				t.Errorf("status path = %q; want it under the prime's anchor at %q", c.shedPaths.StatusPath, wantStatus)
			}
			if wantLock := shedrun.StatusLock(h.Location, runSlug); c.shedPaths.StatusLockPath != wantLock {
				t.Errorf("status lock path = %q; want it under the prime's anchor at %q", c.shedPaths.StatusLockPath, wantLock)
			}
		})

		t.Run("CancelOfAnUnknownSlugReachesTheCancelsOwnRefusal", func(t *testing.T) {
			envelope.RequireErr(t, run(beamCwd, "cancel", "ghost"), "nothing of ghost is left to cancel")
		})

		t.Run("CancelRemoveOfTheBeamFromInsideItNamesThePrime", func(t *testing.T) {
			envelope.RequireErr(t, run(beamCwd, "cancel", "b", "--remove"), `"`+primeName+`"`)
		})

		t.Run("CleanupListsThePrimesRuns", func(t *testing.T) {
			got := envelope.RequireOK(t, run(beamCwd, "cleanup"))
			if removed := stringsOf(t, got.Raw["removed"]); !slices.Equal(removed, []string{doneSlug}) {
				t.Errorf("cleanup from the beam removed = %v; want the prime's done run [%s]", removed, doneSlug)
			}
		})

		t.Run("TheSameVerbsFromAPairForkedFromThePrimeNameThePrime", func(t *testing.T) {
			pairCwd := h.PairCodeWorktree("p")
			for _, args := range [][]string{{"status", runSlug}, {"cancel", "ghost"}, {"cleanup"}, {"lock", "list"}} {
				envelope.RequireErr(t, run(pairCwd, args...), `"`+primeName+`"`)
			}
		})

		t.Run("TheSameVerbsFromAPairForkedFromTheBeamNameTheBeam", func(t *testing.T) {
			envelope.RequireErr(t, run(memberCwd, "status", runSlug), `"b"`)
		})
	})

	// The shortname is recorded only here: before it, the launcher names the hub's test shortname.
	if err := fabricengine.WriteShortname(h.BoardDir(), "lx"); err != nil {
		t.Fatalf("record the shortname: %v", err)
	}

	t.Run("NoticeSiteStartsAtThePairOrTheNearestPresentWorktree", func(t *testing.T) {
		pair := resolvePair(t, h, "p")
		resolverErr := errors.New("origin record unreadable")

		tests := []struct {
			name       string
			pair       func() (*lymcwd.Location, bool, error)
			parent     string
			parentErr  error
			wantSite   string
			wantIsPair bool
			wantErr    error
		}{
			{"PresentPairIsTheSite", func() (*lymcwd.Location, bool, error) { return pair, true, nil }, "", nil, "p", true, nil},
			{"AbsentPairOfAPresentBeamStartsAtTheBeam", func() (*lymcwd.Location, bool, error) { return nil, false, nil }, "b", nil, "b", false, nil},
			{"AbsentPairWhoseBeamIsAbsentHereStartsAtThePrime", func() (*lymcwd.Location, bool, error) { return nil, false, nil }, "gone-beam", nil, primeName, false, nil},
			{"TaskOfThePrimeStartsAtThePrime", func() (*lymcwd.Location, bool, error) { return nil, false, nil }, "", nil, primeName, false, nil},
			{"ResolverErrorIsReturned", func() (*lymcwd.Location, bool, error) { return nil, false, nil }, "", resolverErr, "", false, resolverErr},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				site, isPair, err := noticeSite(h.Location, "m", tt.pair, func(string) (string, error) { return tt.parent, tt.parentErr })

				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("noticeSite() error = %v; want %v", err, tt.wantErr)
				}
				if tt.wantErr != nil {
					return
				}
				if site.WorktreeName != tt.wantSite || isPair != tt.wantIsPair {
					t.Errorf("noticeSite() = (%q, %v); want (%q, %v)", site.WorktreeName, isPair, tt.wantSite, tt.wantIsPair)
				}
			})
		}
	})

	t.Run("NoticesReachTheDriversParentOnlyWhereAnOrchStrandIsRecorded", func(t *testing.T) {
		// An absent member of the beam: its code worktree is gone while its records and origin record remain.
		hubforge.AddPairWith(t, h, "gone-member", fabricengine.AddOptions{SkipPush: true, Parent: "b"})
		if err := os.RemoveAll(h.PairCodeWorktree("gone-member")); err != nil {
			t.Fatalf("remove the member's worktree: %v", err)
		}
		beam := resolvePair(t, h, "b")

		// The beam's orch records a strand with no session behind it, so it never reads live and the walk passes it.
		recordBeamFlowOrchStrand(t, beam)

		tests := []struct {
			name        string
			primeStrand bool
			slug        string
			want        bool
		}{
			{"PairForkedFromThePrimeReachesThePrimesOrch", true, "p", true},
			{"MemberOfABeamWithNoLiveOrchReachesThePrimesOrch", true, "m", true},
			{"PairForkedFromThePrimeWithNoOrchRecordedIsUnwatched", false, "p", false},
			{"MemberOfABeamWithNoOrchRecordedAnywhereIsUnwatched", false, "m", false},
			{"AbsentMemberWithItsBeamPresentFollowsTheSameWalk", true, "gone-member", true},
			{"AbsentMemberWithNoOrchRecordedIsUnwatched", false, "gone-member", false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				// The prime's state is shared, so these rows run in order.
				statePath := orchcli.PrimePaths(h.Location).StatePath
				if tt.primeStrand {
					recordBeamFlowOrchStrand(t, h.Location)
				} else if err := os.Remove(statePath); err != nil && !os.IsNotExist(err) {
					t.Fatalf("clear the prime's orch state: %v", err)
				}

				got, err := runParentRecorded(h.Location, tt.slug)
				if err != nil {
					t.Fatalf("runParentRecorded(%q) = %v", tt.slug, err)
				}
				if got != tt.want {
					t.Errorf("runParentRecorded(%q) = %v; want %v", tt.slug, got, tt.want)
				}

				if tt.slug == "gone-member" {
					return
				}
				pair := resolvePair(t, h, tt.slug)
				reached, err := noticesReachDriversParent(h.Location, pair)
				if err != nil {
					t.Fatalf("noticesReachDriversParent(%q) = %v", tt.slug, err)
				}
				if reached != tt.want {
					t.Errorf("noticesReachDriversParent(%q) = %v; want %v", tt.slug, reached, tt.want)
				}
			})
		}
	})

	t.Run("NotifyRunParentCarriesTheRunsAutonomy", func(t *testing.T) {
		// The prime's orch state the rows above left is overwritten here with the strand the daemon knows.
		startBeamFlowNoticeOrch(t, h)
		writeBeamFlowAutonomy(t, fabriclayout.BoltDir(h.Path), "on")
		writeBeamFlowAutonomy(t, resolvePair(t, h, "p").AnchorPath(), "off")

		for _, run := range []string{"p", "gone"} {
			if posted, err := notifyRunParent(h.Location, run, "notice of "+run); err != nil || !posted {
				t.Fatalf("notifyRunParent(%q) = %v, %v; want posted", run, posted, err)
			}
		}

		landed := landDeps(h.Location, "p", nil, nil).Notices
		if posted, err := landed.Notify(t.Context(), "work left by p"); err != nil || !posted {
			t.Fatalf("Land's Notify() = %v, %v; want posted", posted, err)
		}

		want := []string{"notice of p; autonomy: off", "notice of gone; autonomy: on", "work left by p; autonomy: off"}
		if got := beamFlowPostedSubjects(t, h); !slices.Equal(got, want) {
			t.Errorf("posted subjects = %q; want %q", got, want)
		}

		// The teardown of p drops the notice about the run and leaves the one of the work after its landing.
		teardown, err := creelcli.NewProgramClient(h.Location, "TEARDOWN")
		if err != nil {
			t.Fatalf("NewProgramClient() = %v; want nil", err)
		}
		dropped, err := teardown.DropRun("p")
		if err != nil || len(dropped) != 1 || dropped[0].Subject != want[0] {
			t.Errorf("DropRun(p) = %+v, %v; want only %q dropped", dropped, err, want[0])
		}
	})

	// A beam at its await is admitted and one being finalized is refused last.
	// Both cases change the beam's board entry, which the earlier steps resolve through.
	t.Run("BeamAtBeamAwaitIsAdmittedAndFromFinalizeItsLandingHoldsIt", func(t *testing.T) {
		seedBoardTask(t, h, "b", "tapestry")
		board := openHubBoard(t, h)
		if _, err := board.UpsertTask(map[string]any{"slug": "b", "kind": "project", "recipe": boardengine.ProjectRecipe}); err != nil {
			t.Fatalf("make the beam's entry a project: %v", err)
		}
		// Only the owner setter makes a project a beam.
		if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: "box", Slugs: []string{"b"}, Beam: true}); err != nil {
			t.Fatalf("make the beam's project a beam: %v", err)
		}
		awaiting := boardengine.RunStatus("running", "Beam-Await")
		if err := board.SetStatus("b", &awaiting); err != nil {
			t.Fatalf("stand the beam's run at Beam-Await: %v", err)
		}

		got, err := ResolveBattenPrime(resolvePair(t, h, "b"))
		if err != nil || got.WorktreeName != primeName {
			t.Fatalf("ResolveBattenPrime at Beam-Await = %v, %v; want the prime %q admitted", got, err, primeName)
		}

		finalizing := boardengine.RunStatus("running", "Finalize")
		if err := board.SetStatus("b", &finalizing); err != nil {
			t.Fatalf("stand the beam's run at Finalize: %v", err)
		}
		_, err = ResolveBattenPrime(resolvePair(t, h, "b"))
		if err == nil || !strings.Contains(err.Error(), "being landed") || !strings.Contains(err.Error(), finalizing) {
			t.Errorf("ResolveBattenPrime at Finalize = %v; want the landing refusal naming %q", err, finalizing)
		}
	})
}
