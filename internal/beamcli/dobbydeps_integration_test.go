// dobbydeps_integration_test.go pins the seams hubDobbyDeps fills over a hubforge hub.
// It covers the seams that differ between a beam's dobby and the prime's, and the seams it fills for both.

package beamcli

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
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
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

func TestHubDobbyDeps_PrimeTidyShuttle(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "task1")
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

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "task1")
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

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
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

// TestHubDobbyDeps_TicksStartThePrimesPushersAndRunEveryModule pins what a dobby's tick does.
// The prime's tick asks for the pushers of the hub's own targets, and its run read asks for each owned pair's.
// A beam's tick asks for no pusher.
// Each dobby's tick runs its autonomy module, which leaves its tick record under the dobby's worktree.
func TestHubDobbyDeps_TicksStartThePrimesPushersAndRunEveryModule(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "task1")
	startPrimeOrch(t, h)
	prime := h.Location
	var started []runpusher.Target
	start := func(target runpusher.Target) (bool, error) {
		started = append(started, target)
		return false, nil
	}
	requireTickRecord := func(name string, geom dobbyengine.Geometry) {
		t.Helper()
		worktree, err := lymcwd.ResolveWorktree(geom.WorktreeRoot)
		if err != nil {
			t.Fatalf("%s: ResolveWorktree(%q) = %v; want nil", name, geom.WorktreeRoot, err)
		}
		if _, found, err := autonomyengine.ReadTick(autonomyengine.PathsAt(worktree.AnchorPath())); err != nil || !found {
			t.Errorf("%s: ReadTick() = found %v, %v; want the tick record the module's tick left, nil", name, found, err)
		}
	}

	primeGeom, err := hubgeom.DobbyGeometry(prime, prime.WorktreeName)
	if err != nil {
		t.Fatalf("DobbyGeometry(prime) = %v; want nil", err)
	}
	primeDeps, err := hubDobbyDepsStarting(prime, primeGeom, start)
	if err != nil {
		t.Fatalf("hubDobbyDepsStarting(prime) = %v; want nil", err)
	}
	if _, err := primeDeps.Tick(t.Context(), dobbyengine.TickInput{}); err != nil {
		t.Fatalf("prime Tick() = %v; want nil", err)
	}
	if want := []runpusher.Target{{Location: prime}, runpusher.BoardTarget(prime), runpusher.LandingTarget(prime)}; !slices.Equal(started, want) {
		t.Errorf("pushers asked for by the prime's tick = %+v; want the hub's own, %+v", started, want)
	}
	requireTickRecord("prime", primeGeom)

	// The run read asks for the pusher of each owned pair that stands here.
	seedBattenRun(t, prime, "task1")
	started = nil
	if _, err := primeDeps.Runs(); err != nil {
		t.Fatalf("prime Runs() = %v; want nil", err)
	}
	if len(started) != 1 || started[0].Slug != "task1" || !started[0].Pair {
		t.Errorf("pushers asked for by the prime's run read = %+v; want the pair of task1 alone", started)
	}

	beamGeom, err := hubgeom.DobbyGeometry(prime, "task1")
	if err != nil {
		t.Fatalf("DobbyGeometry(task1) = %v; want nil", err)
	}
	beamDeps, err := hubDobbyDepsStarting(prime, beamGeom, start)
	if err != nil {
		t.Fatalf("hubDobbyDepsStarting(beam) = %v; want nil", err)
	}
	started = nil
	if inFlight, err := beamDeps.Tick(t.Context(), dobbyengine.TickInput{}); inFlight || err != nil {
		t.Errorf("beam Tick() = %v, %v; want false, nil", inFlight, err)
	}
	if len(started) != 0 {
		t.Errorf("pushers asked for by the beam's tick = %+v; want none", started)
	}
	requireTickRecord("beam", beamGeom)
}

// TestHubDobbyDeps_PrimeTickEnsuresRelay pins that the prime's tick starts the Slack relay.
// It does so while the presence is slack and the relay is down.
// It starts nothing in the states `lym slack stop` and a gave-up relay leave.
// It also pins that the tick starts creel's daemon only while tenting is on or at shim.
// The switch alone does not turn tenting on where the kernel cannot enforce tenter's grants.
// It redirects the credential directory with t.Setenv, which is process-global state, so it does not run in parallel.
func TestHubDobbyDeps_PrimeTickEnsuresRelay(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "task1")
	prime := h.Location
	geom, err := hubgeom.SlackGeometry(prime.HubPath)
	if err != nil {
		t.Fatalf("SlackGeometry = %v; want nil", err)
	}
	if err := slackengine.WriteCredentials(geom.TokenPath, slackengine.Credentials{BotToken: "xoxb-test", AppToken: "xapp-test", AppID: "A1"}); err != nil {
		t.Fatalf("WriteCredentials = %v", err)
	}
	if err := slackengine.WriteSetup(geom.SetupPath, slackengine.Setup{OperatorID: "U1"}); err != nil {
		t.Fatalf("WriteSetup = %v", err)
	}
	// The relay runs only while an orch's slack button is on, so one orch's button is pressed.
	if _, err := slackengine.WriteForwarding(geom.ForwardingPath, "ly:orch", true, time.Now()); err != nil {
		t.Fatalf("WriteForwarding = %v", err)
	}
	setPresence := func(presence slackengine.Presence) {
		t.Helper()
		if _, err := slackengine.WritePresence(geom.PresencePath, presence, time.Now()); err != nil {
			t.Fatalf("WritePresence(%s) = %v", presence, err)
		}
	}

	primeGeom, err := hubgeom.DobbyGeometry(prime, prime.WorktreeName)
	if err != nil {
		t.Fatalf("DobbyGeometry(prime) = %v; want nil", err)
	}
	primeDeps, err := hubDobbyDeps(prime, primeGeom)
	if err != nil {
		t.Fatalf("hubDobbyDeps(prime) = %v; want nil", err)
	}

	// A beam's tick runs its autonomy module and reaches no spawn of the relay.
	// It runs first, since the prime's tick below records a failed start that a later tick of any dobby would not retry.
	beamGeom, err := hubgeom.DobbyGeometry(prime, "task1")
	if err != nil {
		t.Fatalf("DobbyGeometry(task1) = %v; want nil", err)
	}
	beamDeps, err := hubDobbyDeps(prime, beamGeom)
	if err != nil {
		t.Fatalf("hubDobbyDeps(beam) = %v; want nil", err)
	}
	setPresence(slackengine.PresenceSlack)
	if inFlight, err := beamDeps.Tick(t.Context(), dobbyengine.TickInput{}); inFlight || err != nil {
		t.Errorf("beam Tick() with presence slack and no relay = %v, %v; want false, nil, since no beam's dobby starts the relay", inFlight, err)
	}

	if inFlight, err := primeDeps.Tick(t.Context(), dobbyengine.TickInput{}); inFlight || !errors.Is(err, slackengine.ErrSpawnUnderTest) {
		t.Errorf("prime Tick() with presence slack and no relay = %v, %v; want false and an error matching ErrSpawnUnderTest, which shows the tick reached the spawn", inFlight, err)
	}

	// A relay that died young five starts in a row is not started again, and that is no error of the tick.
	if err := os.WriteFile(geom.RelayStatePath, []byte(`{"start_failures":5}`), 0o600); err != nil {
		t.Fatalf("WriteFile(relay state) = %v", err)
	}
	if inFlight, err := primeDeps.Tick(t.Context(), dobbyengine.TickInput{}); inFlight || err != nil {
		t.Errorf("prime Tick() with a relay that gave up = %v, %v; want false, nil", inFlight, err)
	}

	setPresence(slackengine.PresenceTerminal)
	if inFlight, err := primeDeps.Tick(t.Context(), dobbyengine.TickInput{}); inFlight || err != nil {
		t.Errorf("prime Tick() with presence terminal = %v, %v; want false, nil", inFlight, err)
	}

	// With tenting on or at shim and no creel daemon answering, the tick reaches the daemon's spawn.
	// With the switch off it starts none, and with a daemon answering it returns no creel error.
	// On a kernel that cannot enforce tenter's grants the switch turned on or to shim starts none either.
	for _, value := range []string{"shim", "true"} {
		set := []yamlengine.KV{{Key: shuttleengine.TentingKey, Value: value}}
		if _, err := configengine.Set(fabricengine.ConfigDirs(prime), shuttleengine.ConfigSpec(), configengine.LayerDefault, set); err != nil {
			t.Fatalf("set the tenting switch to %s: %v", value, err)
		}
		_, err = primeDeps.Tick(t.Context(), dobbyengine.TickInput{})
		if tenting.KernelEnforces() {
			if !errors.Is(err, creelcli.ErrDaemonNotSpawnedUnderTest) {
				t.Errorf("prime Tick() with tenting %s and no creel daemon = %v; want an error matching ErrDaemonNotSpawnedUnderTest", value, err)
			}
		} else if err != nil {
			t.Errorf("prime Tick() in tenting state n/a and no creel daemon = %v; want nil, since it starts no daemon", err)
		}
	}
	startCreelDaemon(t, h, "ly:orch")
	if _, err := primeDeps.Tick(t.Context(), dobbyengine.TickInput{}); errors.Is(err, creelcli.ErrDaemonNotSpawnedUnderTest) {
		t.Errorf("prime Tick() with tenting on and a creel daemon answering = %v; want no creel error", err)
	}
}

// TestHubDobbyDeps_WaitReminders pins that every dobby gets the wait reminder seams.
// It also pins what they read over a hub: the reminded rows, the presence, the template's interval,
// and the pause record's latest resume.
// It redirects the credential directory, where the presence file lies, with t.Setenv.
// That is process-global state, so the test does not run in parallel.
func TestHubDobbyDeps_WaitReminders(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "task1")
	prime := h.Location
	primeGeom, err := hubgeom.DobbyGeometry(prime, prime.WorktreeName)
	if err != nil {
		t.Fatalf("DobbyGeometry(prime) = %v; want nil", err)
	}
	primeDeps, err := hubDobbyDeps(prime, primeGeom)
	if err != nil {
		t.Fatalf("hubDobbyDeps(prime) = %v; want nil", err)
	}
	beamGeom, err := hubgeom.DobbyGeometry(prime, "task1")
	if err != nil {
		t.Fatalf("DobbyGeometry(task1) = %v; want nil", err)
	}
	beamDeps, err := hubDobbyDeps(prime, beamGeom)
	if err != nil {
		t.Fatalf("hubDobbyDeps(beam) = %v; want nil", err)
	}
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
	slack, err := hubgeom.SlackGeometry(prime.HubPath)
	if err != nil {
		t.Fatalf("SlackGeometry = %v; want nil", err)
	}
	if _, err := slackengine.WritePresence(slack.PresencePath, slackengine.PresenceSlack, time.Now()); err != nil {
		t.Fatalf("WritePresence(slack) = %v", err)
	}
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
}

// startCreelDaemon runs creel's daemon in process for the hub over a fake delivery.
// The delivery holds receiver as a live strand.
// A client built over the hub then connects to it and spawns no daemon of its own.
func startCreelDaemon(t *testing.T, h *hubforge.Hub, receiver string) {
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
	delivery := creelfake.NewDelivery()
	delivery.SetStrands(creelfake.LiveStrand(receiver))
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

// TestHubDobbyDeps_WaitReminderPostReachesTheSlackRelaySignedAsTheDobby pins the Slack post of the wait reminder.
// Each dobby's line is posted to the hub's Slack relay, signed DOBBY in the dobby's own scope.
func TestHubDobbyDeps_WaitReminderPostReachesTheSlackRelaySignedAsTheDobby(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "task1")
	prime := h.Location
	slack, err := hubgeom.SlackGeometry(prime.HubPath)
	if err != nil {
		t.Fatalf("SlackGeometry = %v; want nil", err)
	}
	relayName := slack.Shortname + ":" + slackengine.SlackProgram
	startCreelDaemon(t, h, relayName)

	tests := []struct {
		name string
		slug string
		line string
	}{
		{"Prime", "", "prime: waiting at PR-Review for 30 minutes"},
		{"Beam", "task1", "task1: waiting at PR-Review for 30 minutes"},
	}
	for _, tt := range tests {
		geom, err := hubgeom.DobbyGeometry(prime, cmp.Or(tt.slug, prime.WorktreeName))
		if err != nil {
			t.Fatalf("%s: DobbyGeometry = %v; want nil", tt.name, err)
		}
		deps, err := hubDobbyDeps(prime, geom)
		if err != nil {
			t.Fatalf("%s: hubDobbyDeps = %v; want nil", tt.name, err)
		}
		if err := deps.WaitReminders.Post(t.Context(), tt.line); err != nil {
			t.Fatalf("%s: WaitReminders.Post = %v; want nil", tt.name, err)
		}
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
	var got []mail
	for _, entry := range entries {
		if entry.Event == "posted" {
			got = append(got, mail{entry.From, entry.To, entry.Subject})
		}
	}
	want := []mail{
		{slack.Shortname + ":DOBBY", relayName, tests[0].line},
		{slack.Shortname + ":task1:DOBBY", relayName, tests[1].line},
	}
	if !slices.Equal(got, want) {
		t.Errorf("the posted mails = %q; want %q", got, want)
	}
}

// rootHoldJSON returns the `holds` member of a board.json holding one adopt hold of machine over the root subject.
// It ends with a comma, so it sits before the next member.
func rootHoldJSON(machine string) string {
	return `"holds":[{"kind":"adopt","machine":"` + machine + `","at":"2026-11-17T09:00:00Z","subjects":[{"subject":"root"}]}],`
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
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
	writeBoard := func(holds string) {
		t.Helper()
		board := `{"version":1,"prime_owner":"` + foreign + `",` + holds + `"entries":[` +
			`{"id":0,"slug":"b","title":"B","kind":"project","labels":["bug"],"beam":true}]}`
		if err := os.WriteFile(filepath.Join(h.BoardDir(), "board.json"), []byte(board), 0o644); err != nil {
			t.Fatalf("write board.json: %v", err)
		}
	}
	writeBoard("")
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
	writeBoard(rootHoldJSON(here.Name))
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
	for _, variable := range []string{"XDG_CONFIG_HOME", "HOME", "LOCALAPPDATA"} {
		t.Setenv(variable, "")
	}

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

// landingHub returns a hubforge hub holding the beam b, owned by this machine, whose pawl run waits at Beam-Await.
// It also returns the seam set of b's dobby over that hub.
func landingHub(t *testing.T) (*hubforge.Hub, dobbyengine.Deps) {
	t.Helper()
	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})

	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	if _, err := boardengine.New(cfg).UpsertTask(map[string]any{"slug": "b", "kind": "project", "title": "b", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("seed the board entry b: %v", err)
	}
	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machine name: %v", err)
	}
	if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: machine, Slugs: []string{"b"}, Beam: true}); err != nil {
		t.Fatalf("flag b as a beam: %v", err)
	}

	beam, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(h.Location, "b"))
	if err != nil {
		t.Fatalf("resolve the beam worktree: %v", err)
	}
	if err := shedrun.WriteSeed(beam, shedrun.SelfRunID, shedrun.Seed{Recipe: "pawl", Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("write the pawl run's seed: %v", err)
	}
	lockPath := shedrun.StatusLock(beam, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("create the status lock directory: %v", err)
	}
	waiting := shedengine.Status{State: shedengine.StateRunning, CurrentProducer: pawlengine.NameBeamAwait}
	if err := state.WriteJSON(shedrun.StatusFile(beam, shedrun.SelfRunID), lockPath, waiting); err != nil {
		t.Fatalf("write the pawl run's status: %v", err)
	}

	geom, err := hubgeom.DobbyGeometry(h.Location, "b")
	if err != nil {
		t.Fatalf("DobbyGeometry(b) = %v; want nil", err)
	}
	deps, err := hubDobbyDeps(h.Location, geom)
	if err != nil {
		t.Fatalf("hubDobbyDeps(b) = %v; want nil", err)
	}
	return h, deps
}

// TestHubDobbyDeps_LandingSeamsOverOneRig drives the seams of a beam's dobby and the land verbs over one landing rig.
// The subtests share the rig and run in order:
// the first needs a beam not yet flagged ready,
// and the landing-record and land-notice subtests need no landing record and no worktree-layer setting before them.
func TestHubDobbyDeps_LandingSeamsOverOneRig(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h, deps := landingHub(t)
	beam, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(h.Location, "b"))
	if err != nil {
		t.Fatalf("resolve the beam worktree: %v", err)
	}

	t.Run("LandsOnlyAFlaggedBeam", func(t *testing.T) {
		requestPath := hubgeom.PawlPaths(beam).LandRequest

		reading, err := deps.CanLand("b")
		if err != nil || reading.Passes {
			t.Fatalf("CanLand() = %+v, %v for an unflagged beam; want a reading that does not pass", reading, err)
		}
		err = deps.Land("b")
		if err == nil || !strings.Contains(err.Error(), "lym beam ready b") {
			t.Fatalf("Land() = %v for an unflagged beam; want a refusal naming `lym beam ready b`", err)
		}
		if _, statErr := os.Stat(requestPath); !errors.Is(statErr, fs.ErrNotExist) {
			t.Errorf("land request after a refused Land: stat = %v; want none written", statErr)
		}

		// The fixture's beam is not at a judged Beam-Await, so the record is written below `markReady`'s judgment.
		if _, err := hubLandDeps(h.Location).MarkReady("b", pawlengine.ReadyRecord{Slug: "b", SetAt: time.Now().UTC()}); err != nil {
			t.Fatalf("MarkReady(b) = %v; want nil", err)
		}
		reading, err = deps.CanLand("b")
		if err != nil || !reading.Passes || reading.ParentOwner != "" {
			t.Fatalf("CanLand() = %+v, %v for a flagged beam; want a passing reading with no foreign parent owner", reading, err)
		}
		if err := deps.Land("b"); err != nil {
			t.Fatalf("Land() = %v for a flagged beam; want nil", err)
		}
		if _, statErr := os.Stat(requestPath); statErr != nil {
			t.Errorf("land request after Land: stat = %v; want the request `lym beam land` writes", statErr)
		}
	})

	t.Run("MarkReadyCommitsAnUncommittedFlaggedRecord", func(t *testing.T) {
		path, lockPath := loomengine.BeamReadyPath(beam), loomengine.BeamReadyLockPath(beam)
		flaggedAt := time.Date(2026, 3, 1, 9, 30, 0, 0, time.UTC)
		if err := pawlengine.WriteReady(path, lockPath, pawlengine.ReadyRecord{Slug: "b", SetAt: flaggedAt}); err != nil {
			t.Fatalf("write the ready record: %v", err)
		}

		result, err := markReady(hubLandDeps(h.Location), "b")
		if err != nil || result["already"] != true {
			t.Fatalf("markReady(b) = %v, %v for a flagged beam; want already true", result, err)
		}

		dirty, err := exec.Command("git", "-C", filepath.Dir(path), "status", "--porcelain", "--", ".").CombinedOutput()
		if err != nil {
			t.Fatalf("git status of the ready record: %v: %s", err, dirty)
		}
		if len(strings.TrimSpace(string(dirty))) != 0 {
			t.Errorf("git status of the ready record = %q; want it committed", dirty)
		}
		record, found, err := state.ReadJSON[pawlengine.ReadyRecord](path, lockPath)
		if err != nil || !found || !record.SetAt.Equal(flaggedAt) {
			t.Errorf("ready record = %+v, %v, %v; want the original, not rewritten", record, found, err)
		}
	})

	t.Run("FileTaskReleasesTheTaskAndCodeReviewCapsReadTheHubConfig", func(t *testing.T) {
		deps := hubLandDeps(h.Location)
		// Distinct values for the code perch, so a read of another perch or of another config source fails the caps assertion.
		// The Bolt checkout's file is the prime's own config.
		loomPath := configengine.ConfigFile(h.BoardDir(), "loom")
		if err := os.MkdirAll(filepath.Dir(loomPath), 0o755); err != nil {
			t.Fatalf("create the Bolt config directory: %v", err)
		}
		if err := os.WriteFile(loomPath, []byte("code: {max_bounces: 7, hard_max_bounces: 9}\n"), 0o644); err != nil {
			t.Fatalf("write the Bolt loom.yaml: %v", err)
		}
		if err := os.WriteFile(configengine.ConfigFile(h.BoardDir(), "motif"), []byte(loomengine.MotifConfigTemplate()), 0o644); err != nil {
			t.Fatalf("write the Bolt motif.yaml: %v", err)
		}

		err := deps.FileTask(map[string]any{"slug": "b-merge-in", "title": "Merge main into the beam b", "kind": boardengine.KindTask, "project": "b", "recipe": "darn", "labels": []string{"bug"}})
		if err != nil {
			t.Fatalf("FileTask(b-merge-in) = %v; want nil", err)
		}

		tasks, err := deps.Tasks()
		if err != nil {
			t.Fatalf("Tasks() = %v; want nil", err)
		}
		var filed *boardengine.Task
		for i := range tasks {
			if tasks[i].Slug == "b-merge-in" {
				filed = &tasks[i]
			}
		}
		if filed == nil {
			t.Fatalf("Tasks() = %v; want the filed task b-merge-in", tasks)
		}
		if filed.Status != nil {
			t.Errorf("b-merge-in status = %q; want it released (nil), not draft", *filed.Status)
		}

		caps, err := deps.CodeReviewCaps()
		if err != nil {
			t.Fatalf("CodeReviewCaps() = %v; want nil", err)
		}
		if caps.Soft != 7 || caps.Hard != 9 {
			t.Errorf("CodeReviewCaps() = %+v; want soft 7 and hard 9, the code perch's caps", caps)
		}

		// A hub base still holding old keys under a stale stamp is moved before the strict load.
		// The hard cap sits beside the soft one, since the template's run-wide hard cap is below 7.
		stale := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		gitkit.CommitFile(t, stale.BoardDir(), configengine.ConfigFileRel("loom"), "code_max_bounces: 7\ncode_hard_max_bounces: 9\n", "fixture: old loom keys")
		caps, err = hubLandDeps(stale.Location).CodeReviewCaps()
		if err != nil {
			t.Fatalf("CodeReviewCaps() over old keys = %v; want nil", err)
		}
		if caps.Soft != 7 || caps.Hard != 9 {
			t.Errorf("CodeReviewCaps() over old keys = %+v; want soft 7 and hard 9", caps)
		}
	})

	t.Run("PullRequestRecordedReadsTheBeamLandingRecord", func(t *testing.T) {
		path, lockPath := loomengine.BeamLandingPath(beam), loomengine.BeamLandingLockPath(beam)
		for _, dir := range []string{filepath.Dir(path), filepath.Dir(lockPath)} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("create %s: %v", dir, err)
			}
		}

		if recorded, err := deps.PullRequestRecorded(); recorded || err != nil {
			t.Errorf("PullRequestRecorded() with no landing record = %v, %v; want false, nil", recorded, err)
		}

		if err := pawlengine.UpdateLanding(path, lockPath, "b", func(*pawlengine.LandingRecord) error { return nil }); err != nil {
			t.Fatalf("write a landing record with no pull request: %v", err)
		}
		if recorded, err := deps.PullRequestRecorded(); recorded || err != nil {
			t.Errorf("PullRequestRecorded() with a record holding no pull request = %v, %v; want false, nil", recorded, err)
		}

		err := pawlengine.UpdateLanding(path, lockPath, "b", func(record *pawlengine.LandingRecord) error {
			record.PullRequest = &pawlengine.LandingPullRequest{Number: 7, URL: "https://example.test/pull/7", PushedHead: "abc"}
			return nil
		})
		if err != nil {
			t.Fatalf("write a landing record holding a pull request: %v", err)
		}
		if recorded, err := deps.PullRequestRecorded(); !recorded || err != nil {
			t.Errorf("PullRequestRecorded() with a record holding a pull request = %v, %v; want true, nil", recorded, err)
		}
	})

	t.Run("LandNoticeReadsTheRunsWorktreeLayer", func(t *testing.T) {
		if on, err := deps.LandNotice("b"); on || err != nil {
			t.Fatalf("LandNotice(b) with no layer setting it = %v, %v; want false, nil", on, err)
		}
		if level, err := deps.RunWatch.Level("b"); level != "stops" || err != nil {
			t.Fatalf("RunWatch.Level(b) with no layer setting it = %q, %v; want stops, nil", level, err)
		}

		if got, err := deps.GateHolds.TaskWorktree("b"); got != beam.WorktreePath() || err != nil {
			t.Errorf("GateHolds.TaskWorktree(b) = %q, %v; want %q, nil", got, err, beam.WorktreePath())
		}

		set := []yamlengine.KV{{Key: dobbyengine.LandNoticeKey, Value: "on"}, {Key: dobbyengine.RunWatchKey, Value: "rows"}}
		if _, err := configengine.Set(fabricengine.ConfigDirs(beam), dobbyengine.ConfigSpec(), configengine.LayerWorktree, set); err != nil {
			t.Fatalf("set the beam worktree's settings: %v", err)
		}
		if on, err := deps.LandNotice("b"); !on || err != nil {
			t.Errorf("LandNotice(b) with its worktree's beam.yaml setting on = %v, %v; want true, nil", on, err)
		}
		if level, err := deps.RunWatch.Level("b"); level != "rows" || err != nil {
			t.Errorf("RunWatch.Level(b) with its worktree's beam.yaml setting rows = %q, %v; want rows, nil", level, err)
		}
	})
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

// TestHubDobbyDeps_RunSettingsReadTheBoardOncePerTick pins how long the run settings seams keep a board reading.
// They keep it until the next tick starts.
// A released task's parent the board decided is kept until the next tick starts too.
// It rewrites the whole board and reads settings no other landing test has set, so it has a rig of its own.
func TestHubDobbyDeps_RunSettingsReadTheBoardOncePerTick(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h, deps := landingHub(t)
	if on, err := deps.LandNotice("b"); on || err != nil {
		t.Fatalf("LandNotice(b) with no place setting it = %v, %v; want false, nil", on, err)
	}
	writeBoard := func(memberFields string) {
		t.Helper()
		board := `{"version":1,"entries":[` +
			`{"id":0,"slug":"p","title":"p","kind":"project","labels":["bug"],"run_settings":{"beam":{"land_notice":"on","run_watch":"rows","autonomy":"full"}}},` +
			`{"id":1,"slug":"b","title":"b","kind":"project","labels":["bug"],"beam":true,"project":"p"},` +
			`{"id":2,"slug":"m","title":"m","kind":"task","labels":["bug"]` + memberFields + `}]}`
		if err := os.WriteFile(filepath.Join(h.BoardDir(), "board.json"), []byte(board), 0o644); err != nil {
			t.Fatalf("write board.json: %v", err)
		}
	}
	memberParent := func() string {
		t.Helper()
		tasks, err := deps.Tasks()
		if err != nil {
			t.Fatalf("Tasks() = %v; want nil", err)
		}
		for _, task := range tasks {
			if task.Slug == "m" {
				return task.Parent
			}
		}
		t.Fatalf("Tasks() = %+v; want the released task m", tasks)
		return ""
	}
	prime := h.Location.WorktreeName

	writeBoard("")
	if level, err := deps.RunWatch.Level("b"); level != "stops" || err != nil {
		t.Errorf("RunWatch.Level(b) within the tick that read the board = %q, %v; want stops, nil", level, err)
	}
	if level, err := deps.KnockOff.Level("b"); level != dobbyengine.AutonomyOff || err != nil {
		t.Errorf("KnockOff.Level(b) within the tick that read the board = %q, %v; want %q, nil", level, err, dobbyengine.AutonomyOff)
	}
	if got := memberParent(); got != prime {
		t.Errorf("Tasks() parent of m with no beam above it = %q; want %q", got, prime)
	}
	writeBoard(`,"project":"b"`)
	if got := memberParent(); got != prime {
		t.Errorf("Tasks() parent of m moved under b within the tick = %q; want %q", got, prime)
	}

	deps.TickStarts()

	if got := memberParent(); got != "b" {
		t.Errorf("Tasks() parent of m moved under b in the next tick = %q; want b", got)
	}

	if level, err := deps.KnockOff.Level("b"); level != dobbyengine.AutonomyFull || err != nil {
		t.Errorf("KnockOff.Level(b) in the next tick = %q, %v; want %q, nil", level, err, dobbyengine.AutonomyFull)
	}

	if on, err := deps.LandNotice("b"); !on || err != nil {
		t.Errorf("LandNotice(b) in the next tick = %v, %v; want true, nil", on, err)
	}
	if level, err := deps.RunWatch.Level("b"); level != "rows" || err != nil {
		t.Errorf("RunWatch.Level(b) in the next tick = %q, %v; want rows, nil", level, err)
	}
}
