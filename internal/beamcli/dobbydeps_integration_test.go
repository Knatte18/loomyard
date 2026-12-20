// dobbydeps_integration_test.go pins the seams hubDobbyDeps fills over a hubforge hub.
// It covers the seams that differ between a beam's dobby and the prime's, and the seams it fills for both.

package beamcli

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hibernatecli"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/relayengine"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

func TestHubDobbyDeps_PrimeTidyShuttle(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyRegistered(t, &taskHub)
	prime := h.Location

	beamGeom, err := hubgeom.DobbyGeometry(prime, "task1")
	if err != nil {
		t.Fatalf("DobbyGeometry(task1) = %v; want nil", err)
	}
	beamDeps, err := hubDobbyDeps(prime, beamGeom)
	if err != nil {
		t.Fatalf("hubDobbyDeps(beam) = %v; want nil", err)
	}
	stopper, ok := beamDeps.PrimeTidyShuttle.(*runnerAgentShuttle)
	if !ok || stopper.worktree != prime {
		t.Errorf("beam PrimeTidyShuttle = %#v; want a *runnerAgentShuttle over the prime's location", beamDeps.PrimeTidyShuttle)
	}
	if beamDeps.BeamDescribe.Record == nil {
		t.Errorf("beam BeamDescribe.Record = nil; want the description rewrite wired")
	}
	if beamDeps.BeamDescribe.Timeout != 30*time.Minute {
		t.Errorf("beam BeamDescribe.Timeout = %v; want the landing config's describe_timeout_min, 30 minutes", beamDeps.BeamDescribe.Timeout)
	}
	wantModel, err := resolveModel(fabricengine.ConfigDirs(prime), "sonnet[medium]")
	if err != nil {
		t.Fatalf("resolveModel(sonnet[medium]) = %v; want nil", err)
	}
	if got := beamDeps.BeamDescribe.Model; got.Engine != wantModel.Engine || got.Model != wantModel.Model || got.Effort != wantModel.Effort {
		t.Errorf("beam BeamDescribe.Model = %+v; want the landing config's describe model %+v", got, wantModel)
	}
	describeShuttle, ok := beamDeps.BeamDescribe.Shuttle.(*runnerAgentShuttle)
	if !ok || describeShuttle.gate == nil {
		t.Errorf("beam BeamDescribe.Shuttle = %#v; want a *runnerAgentShuttle carrying the describe gate", beamDeps.BeamDescribe.Shuttle)
	}
	if tidyShuttle, ok := beamDeps.TidyShuttle.(*runnerAgentShuttle); !ok || tidyShuttle.gate != nil {
		t.Errorf("beam TidyShuttle = %#v; want a *runnerAgentShuttle with no gate", beamDeps.TidyShuttle)
	}

	primeGeom, err := hubgeom.DobbyGeometry(prime, prime.WorktreeName)
	if err != nil {
		t.Fatalf("DobbyGeometry(prime) = %v; want nil", err)
	}
	primeDeps, err := hubDobbyDeps(prime, primeGeom)
	if err != nil {
		t.Fatalf("hubDobbyDeps(prime) = %v; want nil", err)
	}
	if primeDeps.PrimeTidyShuttle != nil {
		t.Errorf("prime PrimeTidyShuttle = %#v; want nil", primeDeps.PrimeTidyShuttle)
	}
	if primeDeps.BeamDescribe.Record != nil {
		t.Errorf("prime BeamDescribe.Record is set; want the prime's dobby to rewrite no description")
	}

	// Only the prime's dobby runs the upkeep checks, and only under the scoper that finds the marked tests.
	if beamDeps.UpkeepCall != nil {
		t.Errorf("beam UpkeepCall is set; want nil, since the upkeep checks run on the main branch alone")
	}
	if primeDeps.UpkeepCall == nil {
		t.Fatal("prime UpkeepCall = nil; want the upkeep call's renderer")
	}
	if call, err := primeDeps.UpkeepCall(); call != "" || err != nil {
		t.Errorf("prime UpkeepCall() under the template's none scoper = %q, %v; want no call and nil", call, err)
	}
	scoper := []yamlengine.KV{{Key: "scoper", Value: "go"}}
	if _, err := configengine.Set(fabricengine.ConfigDirs(prime), gateslot.ConfigSpec(), configengine.LayerDefault, scoper); err != nil {
		t.Fatalf("set the gate scoper: %v", err)
	}
	if call, err := primeDeps.UpkeepCall(); call != "lym gate test --gate upkeep" || err != nil {
		t.Errorf("prime UpkeepCall() under the go scoper = %q, %v; want %q and nil", call, err, "lym gate test --gate upkeep")
	}

	// The watch opens only a directory that exists, and a tick creates it as a side effect.
	// So the check comes before any tick.
	if info, err := os.Stat(filepath.Dir(hibernatecli.RequestPath(prime))); err != nil || !info.IsDir() {
		t.Errorf("the request's directory after the prime's wiring: stat = %v; want an existing directory", err)
	}

	// Only the prime's dobby carries the hibernate request; with no request, its tick takes nothing up.
	if primeDeps.Tick == nil {
		t.Fatal("prime Tick = nil; want the hibernate carrier's tick")
	}
	if inFlight, err := primeDeps.Tick(t.Context(), dobbyengine.TickInput{}); inFlight || err != nil {
		t.Errorf("prime Tick() with no request = %v, %v; want false, nil", inFlight, err)
	}

	// The seam reads the host's real cgroup, so it is checked for being filled and never called.
	if beamDeps.TaskLimit == nil {
		t.Errorf("beam TaskLimit = nil; want the task-limit reader")
	}
	if primeDeps.TaskLimit == nil {
		t.Errorf("prime TaskLimit = nil; want the task-limit reader")
	}

	// Both dobbies send the run notices.
	// They use the batten recipe's quiet window and the marker in the run's records directory.
	for name, notices := range map[string]dobbyengine.RunNoticeDeps{"beam": beamDeps.RunNotices, "prime": primeDeps.RunNotices} {
		if notices.ReadChild == nil || notices.DriverAlive == nil || notices.Agents == nil || notices.NewestAgentEnd == nil || notices.Pause == nil || notices.ReviveAPIError == nil || notices.MarkerPath == nil || notices.Post == nil {
			t.Errorf("%s RunNotices = %+v; want every seam filled", name, notices)
			continue
		}
		if notices.Quiet != 30*time.Minute {
			t.Errorf("%s RunNotices.Quiet = %s; want the Run-Shed row's 30m", name, notices.Quiet)
		}
		if got, want := notices.MarkerPath("task1"), shedrun.NoticeEpisodeFile(prime, "task1"); got != want {
			t.Errorf("%s RunNotices.MarkerPath(task1) = %q; want %q", name, got, want)
		}
	}
}

// TestHubDobbyDeps_PushSummaryWaitsReadBattenAndPairRecords pins the wired push summary's read of waiting runs.
// A wait record counts only while a driver holds its run's lock, in the prime and in the pair alike.
func TestHubDobbyDeps_PushSummaryWaitsReadBattenAndPairRecords(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyRegistered(t, &taskHub)
	prime := h.Location
	seedBattenRun(t, prime, "task1")
	primeGeom, err := hubgeom.DobbyGeometry(prime, prime.WorktreeName)
	if err != nil {
		t.Fatalf("DobbyGeometry(prime) = %v; want nil", err)
	}
	deps, err := hubDobbyDeps(prime, primeGeom)
	if err != nil {
		t.Fatalf("hubDobbyDeps(prime) = %v; want nil", err)
	}
	pair, err := pairLocation(prime, "task1")
	if err != nil {
		t.Fatalf("pairLocation(task1) = %v; want nil", err)
	}

	runs := []struct {
		location *lymcwd.Location
		id       string
		producer string
	}{{prime, "task1", "Land"}, {pair, shedrun.SelfRunID, "Finalize"}}
	for _, run := range runs {
		record := shedrun.DriveWaitRecord(run.location, run.id)
		if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
			t.Fatalf("mkdir the scratch directory: %v", err)
		}
		if err := state.WriteJSON(record, record+".lock", sheddriver.DriveWait{Producer: run.producer, Class: "git-transport"}); err != nil {
			t.Fatalf("write the wait record: %v", err)
		}
		held, err := lock.AcquireWriteLock(shedrun.DriverLock(run.location, run.id))
		if err != nil {
			t.Fatalf("hold the driver lock: %v", err)
		}
		waits, err := deps.PushSummary.Waits()
		if err != nil || len(waits) != 1 || waits[0].Slug != "task1" || waits[0].WaitProducer != run.producer {
			t.Errorf("Waits() with the driver lock held at %s = %+v, %v; want task1 at %s alone", run.producer, waits, err, run.producer)
		}
		if err := held.Release(); err != nil {
			t.Fatalf("release the driver lock: %v", err)
		}
		if waits, err := deps.PushSummary.Waits(); err != nil || len(waits) != 0 {
			t.Errorf("Waits() with the driver lock free at %s = %+v, %v; want none", run.producer, waits, err)
		}
	}
}

// TestHubDobbyDeps_PushSummaryBeamCatchUpWaitsReadLiveBeamDobbies pins the wired push summary's read of beam catch-ups.
// A beam dobby's recorded wait counts only while the dobby holds its lock.
func TestHubDobbyDeps_PushSummaryBeamCatchUpWaitsReadLiveBeamDobbies(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyRegistered(t, &beamHub)
	geom, err := hubgeom.DobbyGeometry(h.Location, "b")
	if err != nil {
		t.Fatalf("DobbyGeometry(b) = %v; want nil", err)
	}
	if err := os.MkdirAll(filepath.Dir(geom.StatePath), 0o755); err != nil {
		t.Fatalf("mkdir the beam directory: %v", err)
	}
	err = dobbyengine.UpdateState(geom.StatePath, func(s *dobbyengine.State) error {
		s.CatchUp = &dobbyengine.CatchUpWait{Reason: dobbyengine.CatchUpWaitOrigin}
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateState() = %v; want nil", err)
	}
	read := hubPushSummary(h.Location).BeamCatchUpWaits

	if waits, err := read(); err != nil || len(waits) != 0 {
		t.Errorf("BeamCatchUpWaits() with the dobby lock free = %+v, %v; want none", waits, err)
	}
	held, err := lock.AcquireWriteLock(geom.LockPath)
	if err != nil {
		t.Fatalf("hold the dobby lock: %v", err)
	}
	t.Cleanup(func() { _ = held.Release() })
	if waits, err := read(); err != nil || len(waits) != 1 || waits["b"].Reason != dobbyengine.CatchUpWaitOrigin {
		t.Errorf("BeamCatchUpWaits() with the dobby lock held = %+v, %v; want the origin wait of b", waits, err)
	}
}

// TestHubDobbyDeps_PushSummaryRefusedReadsThePrimeCodeRecord pins the wired push summary's refusal read:
// the prime's code-branch record refuses the landing target alone, until it is cleared.
func TestHubDobbyDeps_PushSummaryRefusedReadsThePrimeCodeRecord(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.Location
	refused := hubPushSummary(prime).Refused
	records := pushledger.RecordsKey(fabricengine.RecordsWorktree(prime))
	requireRefused := func(key pushledger.Key, entry pushledger.Entry, want string) {
		t.Helper()
		wayForward, stands, err := refused(key, entry)
		if err != nil || stands != (want != "") || wayForward != want {
			t.Errorf("Refused(%s) = %q, %v, %v; want %q", key, wayForward, stands, err, want)
		}
	}
	record := fabriclayout.FailedPush{
		Repo: fabriclayout.RepoCode, RepoPath: prime.WorktreePath(), Branch: gitkit.CurrentBranch(t, prime.WorktreePath()),
		Prime: true, Class: fabriclayout.PushFailureHeldBack, WayForward: "run the recorded step",
	}
	if err := fabricengine.RecordPushFailure(h.Path, record, time.Now()); err != nil {
		t.Fatalf("RecordPushFailure() = %v", err)
	}

	requireRefused(pushledger.LandingKey, pushledger.Entry{}, "run the recorded step")
	requireRefused(records, pushledger.Entry{Worktree: prime.WorktreePath()}, "")

	if err := fabricengine.ClearPrimeCodeRefusal(prime); err != nil {
		t.Fatalf("ClearPrimeCodeRefusal() = %v", err)
	}
	requireRefused(pushledger.LandingKey, pushledger.Entry{}, "")
}

// TestHubDobbyDeps_TickFlow drives the dobbies of one task hub, the prime's and task1's beam's, through their ticks.
// The steps share the hub and run in order:
// the wait reminder reads need a hub with no presence record, and the relay's start is tried before creel's daemon runs.
// It redirects the credential directory with t.Setenv, which is process-global state, so it does not run in parallel.
func TestHubDobbyDeps_TickFlow(t *testing.T) {
	tiergate.Require(t, 1)
	setConfigHome(t, t.TempDir())

	h := hubforge.CopyRegistered(t, &taskHub)
	// The run relay writes its forward files from the hub's stencils.
	stencilkit.SeedInto(t, fabriclayout.StencilsDir(h.Location.HubPath))
	prime := h.Location
	task, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("task1"))
	if err != nil {
		t.Fatalf("ResolveWorktree(task1) = %v; want nil", err)
	}
	slack, err := hubgeom.SlackGeometry(prime.HubPath)
	if err != nil {
		t.Fatalf("SlackGeometry = %v; want nil", err)
	}

	var started []runpusher.Target
	start := func(target runpusher.Target) (bool, error) {
		started = append(started, target)
		return false, nil
	}
	dobbyOf := func(t *testing.T, worktree string) (dobbyengine.Geometry, dobbyengine.Deps) {
		t.Helper()
		geom, err := hubgeom.DobbyGeometry(prime, worktree)
		if err != nil {
			t.Fatalf("DobbyGeometry(%s) = %v; want nil", worktree, err)
		}
		deps, err := hubDobbyDepsStarting(prime, geom, start)
		if err != nil {
			t.Fatalf("hubDobbyDepsStarting(%s) = %v; want nil", worktree, err)
		}
		return geom, deps
	}
	primeGeom, primeDeps := dobbyOf(t, prime.WorktreeName)
	beamGeom, beamDeps := dobbyOf(t, "task1")

	setPresence := func(t *testing.T, presence slackengine.Presence) {
		t.Helper()
		if _, err := slackengine.WritePresence(slack.PresencePath, presence, time.Now()); err != nil {
			t.Fatalf("WritePresence(%s) = %v", presence, err)
		}
	}
	setTenting := func(t *testing.T, value string) {
		t.Helper()
		set := []yamlengine.KV{{Key: shuttleengine.TentingKey, Value: value}}
		if _, err := configengine.Set(fabricengine.ConfigDirs(prime), shuttleengine.ConfigSpec(), configengine.LayerDefault, set); err != nil {
			t.Fatalf("set the tenting switch to %s: %v", value, err)
		}
	}

	t.Run("WaitReminderSeams", func(t *testing.T) {
		if beamDeps.WaitReminders.Post == nil || primeDeps.WaitReminders.Post == nil {
			t.Error("WaitReminders.Post is nil on a dobby; want it set on the prime's and a beam's")
		}
		reminders := primeDeps.WaitReminders
		if want := []string{loomshed.NamePRReview, loomshed.NameSamplerSession}; !slices.Equal(reminders.Rows, want) {
			t.Errorf("Rows = %q; want %q", reminders.Rows, want)
		}
		if interval, err := reminders.Interval(); interval != 30*time.Minute || err != nil {
			t.Errorf("Interval() = %v, %v; want the template's 30m and nil", interval, err)
		}

		if away, err := reminders.Away(); away || err != nil {
			t.Errorf("Away() with no presence record = %v, %v; want false, nil", away, err)
		}
		setPresence(t, slackengine.PresenceSlack)
		if away, err := reminders.Away(); !away || err != nil {
			t.Errorf("Away() with presence slack = %v, %v; want true, nil", away, err)
		}

		if resumed, err := reminders.LatestResume("task1"); !resumed.IsZero() || err != nil {
			t.Errorf("LatestResume() with no pause record = %v, %v; want zero, nil", resumed, err)
		}
		pause, err := hubgeom.PauseGeometry(prime)
		if err != nil {
			t.Fatalf("PauseGeometry = %v; want nil", err)
		}
		resumedAt := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
		if _, err := pauserecord.Update(pause.RecordPath, resumedAt, func(record *pauserecord.Record) error {
			record.Resumed = append(record.Resumed, pauserecord.Entry{Scope: "task1", PausedAt: resumedAt.Add(-time.Minute), ResumedAt: resumedAt})
			return nil
		}); err != nil {
			t.Fatalf("Update() = %v; want nil", err)
		}
		if resumed, err := reminders.LatestResume("task1"); !resumed.Equal(resumedAt) || err != nil {
			t.Errorf("LatestResume() = %v, %v; want %v, nil", resumed, err, resumedAt)
		}
	})

	// The prime's tick starts the Slack relay while the presence is slack and the relay is down.
	t.Run("PrimeTickEnsuresRelay", func(t *testing.T) {
		if err := slackengine.WriteCredentials(slack.TokenPath, slackengine.Credentials{BotToken: "xoxb-test", AppToken: "xapp-test", AppID: "A1"}); err != nil {
			t.Fatalf("WriteCredentials = %v", err)
		}
		if err := slackengine.WriteSetup(slack.SetupPath, slackengine.Setup{OperatorID: "U1"}); err != nil {
			t.Fatalf("WriteSetup = %v", err)
		}
		// The relay runs only while an orch's slack button is on, so one orch's button is pressed.
		if _, err := slackengine.WriteForwarding(slack.ForwardingPath, "ly:orch", true, time.Now()); err != nil {
			t.Fatalf("WriteForwarding = %v", err)
		}

		// The beam's tick runs first, since the prime's tick records a failed start that no later tick retries.
		if inFlight, err := beamDeps.Tick(t.Context(), dobbyengine.TickInput{}); inFlight || err != nil {
			t.Errorf("beam Tick() with presence slack and no relay = %v, %v; want false, nil, since no beam's dobby starts the relay", inFlight, err)
		}
		if inFlight, err := primeDeps.Tick(t.Context(), dobbyengine.TickInput{}); inFlight || !errors.Is(err, slackengine.ErrSpawnUnderTest) {
			t.Errorf("prime Tick() with presence slack and no relay = %v, %v; want false and an error matching ErrSpawnUnderTest, which shows the tick reached the spawn", inFlight, err)
		}

		// A relay that died young five starts in a row is not started again, and that is no error of the tick.
		if err := os.WriteFile(slack.RelayStatePath, []byte(`{"start_failures":5}`), 0o600); err != nil {
			t.Fatalf("WriteFile(relay state) = %v", err)
		}
		if inFlight, err := primeDeps.Tick(t.Context(), dobbyengine.TickInput{}); inFlight || err != nil {
			t.Errorf("prime Tick() with a relay that gave up = %v, %v; want false, nil", inFlight, err)
		}

		setPresence(t, slackengine.PresenceTerminal)
		if inFlight, err := primeDeps.Tick(t.Context(), dobbyengine.TickInput{}); inFlight || err != nil {
			t.Errorf("prime Tick() with presence terminal = %v, %v; want false, nil", inFlight, err)
		}

		// With tenting on or at shim and no creel daemon answering, the tick reaches the daemon's spawn.
		// On a kernel that cannot enforce tenter's grants neither value starts one.
		for _, value := range []string{"shim", "true"} {
			setTenting(t, value)
			_, err := primeDeps.Tick(t.Context(), dobbyengine.TickInput{})
			if tenting.KernelEnforces() {
				if !errors.Is(err, creelcli.ErrDaemonNotSpawnedUnderTest) {
					t.Errorf("prime Tick() with tenting %s and no creel daemon = %v; want an error matching ErrDaemonNotSpawnedUnderTest", value, err)
				}
			} else if err != nil {
				t.Errorf("prime Tick() in tenting state n/a and no creel daemon = %v; want nil, since it starts no daemon", err)
			}
		}
	})

	shortname := startPrimeOrch(t, h)
	if _, err := primeDeps.Tick(t.Context(), dobbyengine.TickInput{}); errors.Is(err, creelcli.ErrDaemonNotSpawnedUnderTest) {
		t.Errorf("prime Tick() with tenting on and a creel daemon answering = %v; want no creel error", err)
	}
	setTenting(t, "false")

	// The prime's tick asks for the pushers of the hub's own targets, and its run read for each owned pair's.
	// A beam's tick asks for none, and every dobby's tick runs its run relay, which leaves its tick record.
	t.Run("TicksStartPushersAndRunEveryModule", func(t *testing.T) {
		requireTickRecord := func(name string, geom dobbyengine.Geometry) {
			t.Helper()
			worktree, err := lymcwd.ResolveWorktree(geom.WorktreeRoot)
			if err != nil {
				t.Fatalf("%s: ResolveWorktree(%q) = %v; want nil", name, geom.WorktreeRoot, err)
			}
			if _, found, err := relayengine.ReadTick(relayengine.PathsAt(worktree.AnchorPath())); err != nil || !found {
				t.Errorf("%s: ReadTick() = found %v, %v; want the tick record the relay's tick left, nil", name, found, err)
			}
		}

		started = nil
		if _, err := primeDeps.Tick(t.Context(), dobbyengine.TickInput{}); err != nil {
			t.Fatalf("prime Tick() = %v; want nil", err)
		}
		if want := []runpusher.Target{{Location: prime}, runpusher.BoardTarget(prime), runpusher.LandingTarget(prime)}; !slices.Equal(started, want) {
			t.Errorf("pushers asked for by the prime's tick = %+v; want the hub's own, %+v", started, want)
		}
		requireTickRecord("prime", primeGeom)

		seedBattenRun(t, prime, "task1")
		started = nil
		if _, err := primeDeps.Runs(); err != nil {
			t.Fatalf("prime Runs() = %v; want nil", err)
		}
		if len(started) != 1 || started[0].Slug != "task1" || !started[0].Pair {
			t.Errorf("pushers asked for by the prime's run read = %+v; want the pair of task1 alone", started)
		}

		started = nil
		if inFlight, err := beamDeps.Tick(t.Context(), dobbyengine.TickInput{}); inFlight || err != nil {
			t.Errorf("beam Tick() = %v, %v; want false, nil", inFlight, err)
		}
		if len(started) != 0 {
			t.Errorf("pushers asked for by the beam's tick = %+v; want none", started)
		}
		requireTickRecord("beam", beamGeom)
	})

	// Each dobby's wait reminder is posted to the hub's Slack relay, signed DOBBY in the dobby's own scope.
	t.Run("WaitReminderPostReachesTheSlackRelay", func(t *testing.T) {
		primeLine, beamLine := "prime: waiting at PR-Review for 30 minutes", "task1: waiting at PR-Review for 30 minutes"
		// The daemon takes mail for a program only after it has posted or read, so the Slack relay reads once.
		relay, err := creelcli.NewProgramClient(prime, slackengine.SlackProgram)
		if err != nil {
			t.Fatalf("NewProgramClient(%s) = %v; want nil", slackengine.SlackProgram, err)
		}
		if err := relay.ReadAll(func([]creelengine.Message) error { return nil }); err != nil {
			t.Fatalf("the Slack relay's ReadAll() = %v; want nil", err)
		}
		if err := primeDeps.WaitReminders.Post(t.Context(), primeLine); err != nil {
			t.Fatalf("prime WaitReminders.Post = %v; want nil", err)
		}
		if err := beamDeps.WaitReminders.Post(t.Context(), beamLine); err != nil {
			t.Fatalf("beam WaitReminders.Post = %v; want nil", err)
		}

		reader, err := creelcli.NewProgramClient(prime, "CHECK")
		if err != nil {
			t.Fatalf("NewProgramClient(CHECK) = %v; want nil", err)
		}
		entries, err := reader.Log(creelengine.LogFilter{})
		if err != nil {
			t.Fatalf("Log() = %v; want nil", err)
		}
		type mail struct{ from, to, body string }
		relayName := shortname + ":" + slackengine.SlackProgram
		var got []mail
		for _, entry := range entries {
			if entry.Event == "posted" {
				got = append(got, mail{entry.From, entry.To, entry.Subject})
			}
		}
		want := []mail{
			{shortname + ":DOBBY", relayName, primeLine},
			{shortname + ":task1:DOBBY", relayName, beamLine},
		}
		if !slices.Equal(got, want) {
			t.Errorf("the posted mails = %q; want %q", got, want)
		}
	})

	// The dobby hands the gate-hold notice, the run notice and the watch line about a run to its run relay.
	// The relay mails the orch one mail per line, signed in the dobby's scope, at the lowest autonomy level too.
	// The run's level is read from its beam.yaml when each line is handed on.
	// The dobby tells its orch of a refused value once, before the first line the relay takes,
	// and a read that succeeds ends that episode.
	// A watch line carries its run's tag and no topic, so no mail here replaces another unread one.
	t.Run("RunLinesGoOutThroughTheRelay", func(t *testing.T) {
		tests := []struct {
			name string
			deps dobbyengine.Deps
			// autonomy is the run's beam.yaml value.
			autonomy string
			// scope is what precedes the program name in the dobby's and the relay's senders.
			scope       string
			wantRefusal bool
		}{
			{"PrimeDobbyHalts", primeDeps, "halts", shortname + ":", false},
			{"BeamDobbyRefused", beamDeps, "maybe", shortname + ":task1:", true},
		}
		postedBefore := len(postedMails(t, prime))
		var want []postedMail
		var wantNoticeLines []string
		wantWatchPosts := 0
		for _, tt := range tests {
			dobbySender, relaySender := tt.scope+"DOBBY", tt.scope+"RELAY"
			// mailOf is the relay's mail of a line of kind.
			mailOf := func(kind string) postedMail {
				return postedMail{relaySender, relayMailPrefix + kind + " task1:"}
			}

			writeAutonomy(t, task, tt.autonomy)
			if tt.wantRefusal {
				want = append(want, postedMail{dobbySender, refusalPrefix})
			}
			if err := tt.deps.GateHolds.Post(t.Context(), "task1", tt.name+": a gate slot is held"); err != nil {
				t.Fatalf("%s: GateHolds.Post = %v; want nil", tt.name, err)
			}
			want = append(want, mailOf("gate-hold"))

			line := tt.name + ": the driver died"
			if err := tt.deps.RunNotices.Post(t.Context(), "task1", line); err != nil {
				t.Fatalf("%s: RunNotices.Post = %v; want nil", tt.name, err)
			}
			want = append(want, mailOf("run-notice"))
			wantNoticeLines = append(wantNoticeLines, line)

			if posted, err := tt.deps.RunWatch.Post(t.Context(), "task1", tt.name+": the run halted"); !posted || err != nil {
				t.Fatalf("%s: RunWatch.Post = %v, %v; want true, nil", tt.name, posted, err)
			}
			want = append(want, mailOf("run-watch"))
			wantWatchPosts++

			if !tt.wantRefusal {
				continue
			}
			// These reads go through the same deps, which hold the open episode.
			// They post watch lines, since a second run notice would replace the unread one above.
			for _, later := range []struct {
				autonomy, line string
				wantRefusal    bool
			}{
				{"halts", tt.name + ": the value is fixed", false},
				{tt.autonomy, tt.name + ": the value is refused again", true},
			} {
				writeAutonomy(t, task, later.autonomy)
				if posted, err := tt.deps.RunWatch.Post(t.Context(), "task1", later.line); !posted || err != nil {
					t.Fatalf("%s: RunWatch.Post = %v, %v; want true, nil", later.line, posted, err)
				}
				wantWatchPosts++
				if later.wantRefusal {
					want = append(want, postedMail{dobbySender, refusalPrefix})
				}
				want = append(want, mailOf("run-watch"))
			}
		}

		if got := postedMails(t, prime)[postedBefore:]; !slices.Equal(got, want) {
			t.Errorf("the posted mails = %q; want %q", got, want)
		}

		var noticeFiles []string
		watchPosts := 0
		for _, post := range journaledPosts(t, prime) {
			if path, isNotice := strings.CutPrefix(post.Body, relayMailPrefix+"run-notice task1: "); isNotice {
				noticeFiles = append(noticeFiles, path)
				if want := runNoticeTags("task1"); post.Topic != want.Topic || post.Run != want.Run {
					t.Errorf("run-notice forward %q has topic %q and run %q; want the run notice's tags, %q and %q",
						post.Body, post.Topic, post.Run, want.Topic, want.Run)
				}
			}
			if strings.HasPrefix(post.Body, relayMailPrefix+"gate-hold task1: ") {
				if want := gateHoldTags("task1"); post.Topic != want.Topic || post.Run != want.Run {
					t.Errorf("gate-hold forward %q has topic %q and run %q; want the gate hold's tags, %q and %q",
						post.Body, post.Topic, post.Run, want.Topic, want.Run)
				}
			}
			if !strings.HasPrefix(post.Body, relayMailPrefix+"run-watch task1:") {
				continue
			}
			watchPosts++
			if post.Topic != "" || post.Run != "task1" {
				t.Errorf("watch mail %q has topic %q and run %q; want no topic and run task1", post.Body, post.Topic, post.Run)
			}
		}
		if watchPosts != wantWatchPosts {
			t.Errorf("the journal holds %d posted watch mails; want %d", watchPosts, wantWatchPosts)
		}

		// The forward file gives the run notice to the orch at any level, and quotes the line.
		if len(noticeFiles) != len(wantNoticeLines) {
			t.Fatalf("the journal holds %d run-notice forward files; want %d", len(noticeFiles), len(wantNoticeLines))
		}
		for i, wantLine := range wantNoticeLines {
			data, err := os.ReadFile(noticeFiles[i])
			if err != nil {
				t.Fatalf("ReadFile(%q) = %v; want nil", noticeFiles[i], err)
			}
			content := string(data)
			firstLine, _, _ := strings.Cut(content, "\n")
			if wantFirstLine := "kind: run-notice; verdict: orch"; firstLine != wantFirstLine {
				t.Errorf("the first line of %q = %q; want %q", noticeFiles[i], firstLine, wantFirstLine)
			}
			if quoted := "```\n" + wantLine + "\n```\n"; !strings.Contains(content, quoted) {
				t.Errorf("%q holds no quote of %q, in %q", noticeFiles[i], wantLine, content)
			}
		}
	})

	// Listing a run reports its refused beam.autonomy with no mail about the run to hand on.
	// A second listing and a later line handed on post no second refusal.
	t.Run("RunListingPostsARefusedAutonomy", func(t *testing.T) {
		postedBefore := len(postedMails(t, prime))
		writeAutonomy(t, task, "maybe")
		_, deps := dobbyOf(t, prime.WorktreeName)

		for range 2 {
			runs, err := deps.Runs()
			if err != nil || len(runs) != 1 || runs[0].Slug != "task1" {
				t.Fatalf("Runs() = %+v, %v; want the run task1 alone, nil", runs, err)
			}
		}
		// Checked before any line handed on, which would post the refusal itself.
		want := []postedMail{{shortname + ":DOBBY", refusalPrefix}}
		if got := postedMails(t, prime)[postedBefore:]; !slices.Equal(got, want) {
			t.Errorf("the mails posted by the listings = %q; want %q", got, want)
		}

		if posted, err := deps.RunWatch.Post(t.Context(), "task1", "the run halted"); !posted || err != nil {
			t.Fatalf("RunWatch.Post = %v, %v; want true, nil", posted, err)
		}
		want = append(want, postedMail{shortname + ":RELAY", relayMailPrefix + "run-watch task1:"})
		if got := postedMails(t, prime)[postedBefore:]; !slices.Equal(got, want) {
			t.Errorf("the mails posted after the watch line = %q; want %q", got, want)
		}
	})

	// The run settings seams keep a board reading until the next tick starts, however many runs it judges.
	// They keep a released task's parent the board decided as long.
	t.Run("RunSettingsReadTheBoardOncePerTick", func(t *testing.T) {
		// The run's own beam.yaml would override the board's settings.
		if err := os.Remove(configengine.ConfigFile(task.AnchorPath(), "beam")); err != nil {
			t.Fatalf("remove task1's beam.yaml: %v", err)
		}
		_, deps := dobbyOf(t, "task1")
		if on, err := deps.LandNotice("task1"); on || err != nil {
			t.Fatalf("LandNotice(task1) with no place setting it = %v, %v; want false, nil", on, err)
		}
		boardOf := func(memberFields string) string {
			return `{"version":1,"entries":[` +
				`{"id":0,"slug":"p","title":"p","kind":"project","labels":["bug"],"run_settings":{"beam":{"land_notice":"on","run_watch":"rows","autonomy":"full"}}},` +
				`{"id":1,"slug":"task1","title":"task1","kind":"project","labels":["bug"],"beam":true,"project":"p"},` +
				`{"id":2,"slug":"m","title":"m","kind":"task","labels":["bug"]` + memberFields + `}]}`
		}
		memberParent := func() string {
			t.Helper()
			tasks, err := deps.Tasks()
			if err != nil {
				t.Fatalf("Tasks() = %v; want nil", err)
			}
			for _, view := range tasks {
				if view.Slug == "m" {
					return view.Parent
				}
			}
			t.Fatalf("Tasks() = %+v; want the released task m", tasks)
			return ""
		}

		writeBoardFile(t, h, boardOf(""))
		if level, err := deps.RunWatch.Level("task1"); level != "stops" || err != nil {
			t.Errorf("RunWatch.Level(task1) within the tick that read the board = %q, %v; want stops, nil", level, err)
		}
		if got := memberParent(); got != prime.WorktreeName {
			t.Errorf("Tasks() parent of m with no beam above it = %q; want %q", got, prime.WorktreeName)
		}
		writeBoardFile(t, h, boardOf(`,"project":"task1"`))
		if got := memberParent(); got != prime.WorktreeName {
			t.Errorf("Tasks() parent of m moved under task1 within the tick = %q; want %q", got, prime.WorktreeName)
		}

		deps.TickStarts()

		if got := memberParent(); got != "task1" {
			t.Errorf("Tasks() parent of m moved under task1 in the next tick = %q; want task1", got)
		}
		if on, err := deps.LandNotice("task1"); !on || err != nil {
			t.Errorf("LandNotice(task1) in the next tick = %v, %v; want true, nil", on, err)
		}
		if level, err := deps.RunWatch.Level("task1"); level != "rows" || err != nil {
			t.Errorf("RunWatch.Level(task1) in the next tick = %q, %v; want rows, nil", level, err)
		}
	})
}

// TestHubDobbyDeps_ABeamWithNoOwnerOfItsOwnIsUnderARootAdopt pins the dobby of beam b.
// b records no owner, so the dobby reads the prime's owner, another machine.
// Its under-adopt seam must then read b covered by this machine's Bolt hold over root, which holds the dobby up and idle.
func TestHubDobbyDeps_ABeamWithNoOwnerOfItsOwnIsUnderARootAdopt(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const foreign = "other-machine"
	here, err := machinename.ReadIdentity()
	if err != nil {
		t.Fatalf("ReadIdentity() = %v; want nil", err)
	}
	h := hubforge.CopyRegistered(t, &beamHub)
	boardOf := func(holds string) string {
		return `{"version":1,"prime_owner":"` + foreign + `",` + holds + `"entries":[` +
			`{"id":0,"slug":"b","title":"B","kind":"project","labels":["bug"],"beam":true}]}`
	}
	writeBoardFile(t, h, boardOf(""))
	geom, err := hubgeom.DobbyGeometry(h.Location, "b")
	if err != nil {
		t.Fatalf("DobbyGeometry(b) = %v; want nil", err)
	}
	deps, err := hubDobbyDeps(h.Location, geom)
	if err != nil {
		t.Fatalf("hubDobbyDeps(b) = %v; want nil", err)
	}

	if owner, elsewhere, err := deps.Owner(); err != nil || owner != foreign || !elsewhere {
		t.Fatalf("Owner() = %q, %v, %v; want the prime's owner %q reading elsewhere", owner, elsewhere, err, foreign)
	}
	if deps.UnderAdopt() {
		t.Error("UnderAdopt() with no hold = true; want false")
	}
	writeBoardFile(t, h, boardOf(rootHoldJSON(here.Name)))
	if !deps.UnderAdopt() {
		t.Error("UnderAdopt() under this machine's hold over root = false; want true")
	}
}

// TestDobbyStatus_ShowsTheIdentityRefusal pins that `lym beam status` shows the identity refusal.
// That refusal is the one of a machine whose config directory resolves from no variable.
// The refusal names the variable to set and the restart, and shows while no dobby runs.
// It sets process environment, so it does not run in parallel.
func TestDobbyStatus_ShowsTheIdentityRefusal(t *testing.T) {
	tiergate.Require(t, 1)

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	setConfigHome(t, "")
	t.Setenv("HOME", "")

	result, _ := dobbyStatus(h.Location, time.Now(), false)

	variable := "XDG_CONFIG_HOME or HOME"
	if runtime.GOOS == "windows" {
		variable = "LOCALAPPDATA"
	}
	for _, want := range []string{variable, "lym beam stop", "lym beam start"} {
		if !strings.Contains(result.MachineRefused, want) {
			t.Errorf("machine_refused = %q; want it to name %q", result.MachineRefused, want)
		}
	}
}

// A dobby's wiring reconciles a hub whose build stamp is stale before it builds its dependencies.
func TestWireDobby_StaleStampReconcilesTheHubBase(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	gitkit.CommitFile(t, h.BoardDir(), configengine.ConfigFileRel("loom"), "code_max_bounces: 2\n", "fixture: old loom key")
	geom, err := hubgeom.DobbyGeometry(h.Location, h.Location.WorktreeName)
	if err != nil {
		t.Fatalf("DobbyGeometry(prime) = %v; want nil", err)
	}

	if _, err := wireDobby(h.Location, geom); err != nil {
		t.Fatalf("wireDobby() = %v; want nil", err)
	}

	base, err := os.ReadFile(configengine.ConfigFile(h.BoardDir(), "loom"))
	if err != nil {
		t.Fatalf("read the hub base loom.yaml: %v", err)
	}
	if got := string(base); !strings.Contains(got, "max_bounces: 2") || strings.Contains(got, "code_max_bounces") {
		t.Errorf("hub base loom.yaml = %q; want the old key nested", got)
	}
}

func TestDobbyGateHolders(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	declared := []yamlengine.KV{
		{Key: "slots", Value: "3"},
		{Key: "tiers.tier1", Value: `{command: "true", all_targets: ./pkg, timeout_min: 35, counter: go-json}`},
	}
	if _, err := configengine.Set(fabricengine.ConfigDirs(h.Location), gateslot.ConfigSpec(), configengine.LayerDefault, declared); err != nil {
		t.Fatalf("declare the gate tier: %v", err)
	}
	acquired := []gateslot.Holder{
		{Worktree: "wt-tier", Site: "site-tier", Tier: "tier1", Marker: "LYM_GATE_TEST_PID=1"},
		{Worktree: "wt-plain", Site: "site-plain"},
		{Worktree: "wt-undeclared", Site: "site-undeclared", Tier: "tier9", Marker: "LYM_GATE_TEST_PID=9"},
	}
	pool := hubgeom.GateSlots(h.Location)
	for _, holder := range acquired {
		lease, err := pool.Acquire(t.Context(), holder)
		if err != nil {
			t.Fatalf("Acquire(%q) = %v; want nil", holder.Site, err)
		}
		t.Cleanup(func() { _ = lease.Release() })
	}
	// The pool picks each slot and its start time, so those two are read from its records.
	records, err := pool.Holders()
	if err != nil {
		t.Fatalf("Holders() = %v; want nil", err)
	}

	holders, err := dobbyGateHolders(h.Location)()
	if err != nil {
		t.Fatalf("dobbyGateHolders() = %v; want nil", err)
	}
	if len(holders) != len(acquired) {
		t.Fatalf("dobbyGateHolders() = %+v; want %d holders", holders, len(acquired))
	}
	timeouts := map[string]time.Duration{"tier1": 35 * time.Minute}
	for _, want := range acquired {
		recorded := slices.IndexFunc(records, func(r gateslot.Holder) bool { return r.Site == want.Site })
		mapped := slices.IndexFunc(holders, func(m dobbyengine.GateHolder) bool { return m.Site == want.Site })
		if recorded < 0 || mapped < 0 {
			t.Fatalf("no holder at site %q in records %+v and holders %+v", want.Site, records, holders)
		}
		got := holders[mapped]
		if got.Started.IsZero() || !got.Started.Equal(records[recorded].Started) {
			t.Errorf("holder at %q Started = %v; want %v", want.Site, got.Started, records[recorded].Started)
		}
		got.Started = time.Time{}
		expected := dobbyengine.GateHolder{
			Slot: records[recorded].Slot, Worktree: want.Worktree, Site: want.Site, Tier: want.Tier, Marker: want.Marker,
			PID: os.Getpid(), TierTimeout: timeouts[want.Tier],
		}
		if got != expected {
			t.Errorf("holder at %q = %+v; want %+v", want.Site, got, expected)
		}
	}

	if err := os.Remove(configengine.ConfigFile(h.BoardDir(), "gate")); err != nil {
		t.Fatalf("remove the gate config: %v", err)
	}
	if _, err := dobbyGateHolders(h.Location)(); err == nil || !strings.Contains(err.Error(), "load the gate config") {
		t.Errorf("dobbyGateHolders() with no gate config = %v; want an error naming the gate config load", err)
	}
}
