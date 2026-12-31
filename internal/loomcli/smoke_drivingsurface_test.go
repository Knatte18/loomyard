// smoke_drivingsurface_test.go holds the flow scenarios for a run's driving surface on a live tmux substrate:
// what the step, resume and start verbs do to the status strand, friction notes, handoff voucher and follow state.
// Only a real tmux server shows a step's effect on reed's strand table, and no scenario starts a real LLM subprocess.

package loomcli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/consoletitle"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/statuspane"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
)

// verbSmokeTimeout bounds one step or resume invocation.
// The providerless shuttle config makes a step's producer launch fail within seconds.
const verbSmokeTimeout = 60 * time.Second

// readFollow returns the session option @lym_follow that a viewer of eng's session sees, empty when unset.
func readFollow(t *testing.T, eng *reedengine.Engine) string {
	t.Helper()
	out, err := execkit.Command(tmuxBinaryPath(t), "-L", eng.Socket(), "display-message", "-p", "-t", "="+eng.SessionName()+":", "#{@lym_follow}").Output()
	if err != nil {
		t.Fatalf("read @lym_follow: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// setFollow sets the session option @lym_follow of eng's session to value.
func setFollow(t *testing.T, eng *reedengine.Engine, value string) {
	t.Helper()
	if out, err := execkit.Command(tmuxBinaryPath(t), "-L", eng.Socket(), "set-option", "-t", "="+eng.SessionName()+":", "@lym_follow", value).CombinedOutput(); err != nil {
		t.Fatalf("set @lym_follow %s: %v; output: %s", value, err, out)
	}
}

// windowID returns the id of the window target names, a pane id or the session's current window "=<session>:".
func windowID(t *testing.T, eng *reedengine.Engine, target string) string {
	t.Helper()
	out, err := execkit.Command(tmuxBinaryPath(t), "-L", eng.Socket(), "display-message", "-p", "-t", target, "#{window_id}").Output()
	if err != nil {
		t.Fatalf("read the window of %s: %v", target, err)
	}
	return strings.TrimSpace(string(out))
}

// strandPane returns the pane id of eng's strand named name.
func strandPane(t *testing.T, eng *reedengine.Engine, name string) string {
	t.Helper()
	status, err := eng.Status()
	if err != nil {
		t.Fatalf("reed status: %v", err)
	}
	for _, s := range status.Strands {
		if agentname.Matches(s.Name, name) {
			return s.PaneID
		}
	}
	t.Fatalf("reed status holds no %s strand", name)
	return ""
}

// statusStrands returns eng's strands that carry the status strand's name.
func statusStrands(t *testing.T, eng *reedengine.Engine) []reedengine.StrandStatus {
	t.Helper()
	status, err := eng.Status()
	if err != nil {
		t.Fatalf("reed status: %v", err)
	}
	var found []reedengine.StrandStatus
	for _, s := range status.Strands {
		if agentname.Matches(s.Name, statusStrandDisplayName) {
			found = append(found, s)
		}
	}
	return found
}

// statusStrandPane returns the pane id of eng's status strand.
func statusStrandPane(t *testing.T, eng *reedengine.Engine) string {
	t.Helper()
	return strandPane(t, eng, statusStrandDisplayName)
}

// plantFrictionNote writes a friction note named name into loc's friction directory and returns its path.
// It creates the directory if it is absent.
func plantFrictionNote(t *testing.T, loc *lymcwd.Location, name string) string {
	t.Helper()
	path := filepath.Join(loomengine.LoomFrictionDir(loc), name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create friction directory: %v", err)
	}
	if err := os.WriteFile(path, []byte("# a friction note\n"), 0o644); err != nil {
		t.Fatalf("write friction note: %v", err)
	}
	return path
}

// requireNoStatusStrandAfter runs the verb args in worktree and fails the test unless reed is up with no status strand.
func requireNoStatusStrandAfter(t *testing.T, exe string, loc *lymcwd.Location, worktree string, env []string, verb string, args ...string) {
	t.Helper()
	out, _, err := runLoomCLIWithEnvNoFatal(exe, worktree, env, verbSmokeTimeout, args...)
	if err != nil {
		t.Fatalf("lym %s: %v; output: %s", verb, err, out)
	}

	eng := probeReedEngine(t, loc)
	if _, err := eng.Status(); err != nil {
		t.Fatalf("reed status after %s: %v; want reed up; output: %s", verb, err, out)
	}
	if count := statusStrandCount(t, eng, statusStrandDisplayName); count != 0 {
		t.Errorf("status strands after %s = %d; want 0", verb, count)
	}
}

// runStepVerbsThenResume drives the step verbs and a resume over one go-seeded pair, in this order:
// a genuine first step, a re-entry step beside a pre-existing status strand, then a resume.
// Each step builds on the state the one before left.
//
// The wiring guards of the friction clear and the handoff voucher need the real verb:
// each helper is unit-tested, and a helper that nothing calls stays green over an orphan.
// The driving verb is `lym loom step` rather than `lym loom start`, because `step` spawns no driver.
// `start` spawns a driver, which creates the friction directory itself,
// and that would mask an unwired clear behind a directory that exists anyway.
func runStepVerbsThenResume(t *testing.T, exe string, loc *lymcwd.Location, worktree string) {
	env := flowVerbEnv(t)
	registerPairTeardown(t, loc, worktree)
	seedGoDriverRun(t, loc)

	// The stale note is committed, as a beam pawl run's halt note is in the fabric its task runs branch from,
	// so the first seed's clear must commit its deletion or Preflight refuses the dirty worktree.
	stalePath := plantFrictionNote(t, loc, "left-over-from-an-earlier-task.md")
	if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), loc, []string{loomengine.LoomFrictionDirRel()}, "test: commit an inherited friction note", fabricengine.SyncOptions{}); err != nil {
		t.Fatalf("commit the inherited friction note: %v", err)
	}

	// The first step is a genuine first seed.
	// It dispatches Preflight, a pure-Go row, and nothing else.
	// Without the voucher, a completed step leaves state running with a live history and a free run lock.
	// That state is byte-identical to a mid-run driver death.
	// The next `lym loom step` with Tier 2 on then writes a spurious crash-resume note for a task in which nothing crashed.
	t.Run("first step clears friction notes, adds no status strand and records a handoff voucher", func(t *testing.T) {
		requireNoStatusStrandAfter(t, exe, loc, worktree, env, "loom step", "loom", "step")

		if _, statErr := os.Stat(stalePath); !os.IsNotExist(statErr) {
			t.Errorf("stale friction note still present after a genuine first seed (stat err=%v); want it cleared -- a fresh task must not inherit an earlier one's notes", statErr)
		}
		frictionDir := loomengine.LoomFrictionDir(loc)
		if info, statErr := os.Stat(frictionDir); statErr != nil || !info.IsDir() {
			t.Errorf("friction directory %q after first seed: stat err=%v; want it recreated as a directory", frictionDir, statErr)
		}
		persisted, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID))
		if err != nil || !found {
			t.Fatalf("read persisted status after step: found=%v err=%v", found, err)
		}
		if persisted.State == shedengine.StateBlocked || persisted.State == shedengine.StateFailed {
			t.Errorf("status after the first step = %s (error %q, history %+v); want Preflight to pass over the committed clear of an inherited note", persisted.State, persisted.Error, persisted.History)
		}

		voucher, found, err := state.ReadJSON[handoffVoucher](loomengine.LoomHandoffVoucher(loc), loomengine.LoomHandoffVoucherLock(loc))
		if err != nil {
			t.Fatalf("read handoff voucher: %v", err)
		}
		if !found {
			t.Fatalf("no handoff voucher at %s after a completed step; want one matching the persisted status -- without it the next run files a spurious crash-resume", loomengine.LoomHandoffVoucher(loc))
		}
		if voucher.HistoryLength != len(persisted.History) || voucher.State != string(persisted.State) {
			t.Errorf("handoff voucher = {history %d, state %q}; want {history %d, state %q} to match the persisted status",
				voucher.HistoryLength, voucher.State, len(persisted.History), persisted.State)
		}
	})

	var addedGUID string

	// The second step is an ErrSeedExists re-entry over the same task.
	// A resume's notes are the ones most worth reading, so this branch must leave them exactly where they are.
	t.Run("re-entry step keeps friction notes and leaves a pre-existing status strand untouched", func(t *testing.T) {
		eng := probeReedEngine(t, loc)
		if _, err := eng.Up(); err != nil {
			t.Fatalf("reed up: %v", err)
		}
		added, err := eng.AddStrand(statusStrandAddSpec("sleep 3600", shedrun.RecipeTapestry))
		if err != nil {
			t.Fatalf("add status strand: %v", err)
		}
		addedGUID = added.GUID

		resumePath := plantFrictionNote(t, loc, "written-during-this-task.md")
		out, _, err := runLoomCLIWithEnvNoFatal(exe, worktree, env, verbSmokeTimeout, "loom", "step")
		if err != nil {
			t.Fatalf("second loom step: %v; output: %s", err, out)
		}

		if _, statErr := os.Stat(resumePath); statErr != nil {
			t.Errorf("friction note written during this task is gone after a re-entry (stat err=%v); want it kept -- only a genuine first seed clears", statErr)
		}
		resumeSpec := filepath.Join(loc.AnchorRel, loomengine.LoomFrictionDirRel(), filepath.Base(resumePath))
		if tracked := gitkit.LsFiles(t, fabricengine.RecordsWorktree(loc), "--", resumeSpec); len(tracked) != 1 {
			t.Errorf("tracked entries for the resume note %s after a re-entry = %v; want it committed by the bootstrap's commit step", resumeSpec, tracked)
		}
		if strands := statusStrands(t, eng); len(strands) != 1 || strands[0].GUID != addedGUID {
			t.Errorf("status strands after loom step = %+v; want exactly %s, the one added before the step", strands, addedGUID)
		}
	})

	// The step subtests leave the go-seeded run with no driver, so a resume takes the wake path and spawns one.
	// A strand with children cannot be replaced, so this resume still spawns the driver and names the failure.
	// The next resume has to start from the state the steps left.
	t.Run("loom resume names a status strand it cannot replace", func(t *testing.T) {
		eng := probeReedEngine(t, loc)
		stepsLeft, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID))
		if err != nil || !found {
			t.Fatalf("read the status the steps left: found=%v err=%v", found, err)
		}
		child, err := eng.AddStrand(reedengine.AddSpec{
			NameOverride: "status-child",
			Parent:       addedGUID,
			Cmd:          "sleep 3600",
			Display:      render.Display{Anchor: render.AnchorOwnWindow},
		})
		if err != nil {
			t.Fatalf("add a child of the status strand: %v", err)
		}

		out, exit, err := runLoomCLIWithEnvNoFatal(exe, worktree, env, verbSmokeTimeout, "loom", "resume")
		if err != nil || exit != 0 {
			t.Fatalf("lym loom resume: exit %d, err %v; output: %s", exit, err, out)
		}
		if !strings.Contains(out, "a Go driver was spawned") {
			t.Errorf("lym loom resume output = %s; want the Go driver spawn", out)
		}
		if !strings.Contains(out, `"status_pane"`) || !strings.Contains(out, errStatusStrandNotReplaced.Error()) {
			t.Errorf("lym loom resume output = %s; want status_pane naming %q", out, errStatusStrandNotReplaced)
		}

		// The spawned driver may leave the run reading running; the next resume needs it halted with no driver.
		killGoDriver(worktree)
		waitRunLockFree(t, loc, 20*time.Second)
		waitRecordsIndexLockGone(t, loc, 5*time.Second)
		for _, stale := range []string{shedrun.LoopPIDFile(loc, shedrun.SelfRunID), shedrun.LoopEnvelope(loc, shedrun.SelfRunID)} {
			if err := os.Remove(stale); err != nil && !os.IsNotExist(err) {
				t.Fatalf("clear stale loop record %s: %v", stale, err)
			}
		}
		if err := state.WriteJSON(shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID), stepsLeft); err != nil {
			t.Fatalf("put the run state back: %v", err)
		}
		if _, err := eng.RemoveStrand(child.GUID, false, ""); err != nil {
			t.Fatalf("remove the status strand's child: %v", err)
		}
	})

	t.Run("loom resume leaves a follow-off session off and replaces a stale status strand", func(t *testing.T) {
		eng := probeReedEngine(t, loc)
		setFollow(t, eng, "off")
		current := "=" + eng.SessionName() + ":"
		// The viewer sits on the shell window, which outlives the resume.
		// The resume replaces the status strand added above, so that strand's window does not.
		if out, err := execkit.Command(tmuxBinaryPath(t), "-L", eng.Socket(), "select-window", "-t", current+"shell").CombinedOutput(); err != nil {
			t.Fatalf("select the shell window: %v; output: %s", err, out)
		}
		before := windowID(t, eng, current)
		stale := statusStrands(t, eng)
		if len(stale) != 1 {
			t.Fatalf("status strands before the resume = %+v; want the one added above", stale)
		}

		out, exit, err := runLoomCLIWithEnvNoFatal(exe, worktree, env, verbSmokeTimeout, "loom", "resume")
		if err != nil || exit != 0 {
			t.Fatalf("lym loom resume: exit %d, err %v; output: %s", exit, err, out)
		}
		if !strings.Contains(out, "a Go driver was spawned") {
			t.Fatalf("lym loom resume output = %s; want the Go driver spawn, which proves the wake path rather than an early refusal", out)
		}

		if got := readFollow(t, eng); got != "off" {
			t.Errorf("@lym_follow after the resume = %q; want off", got)
		}
		if got := windowID(t, eng, current); got != before {
			t.Errorf("current window after the resume = %s; want %s left as it was", got, before)
		}
		restored := statusStrands(t, eng)
		if len(restored) != 1 || !restored[0].Live || restored[0].GUID == stale[0].GUID {
			t.Errorf("status strands after the resume = %+v; want one live strand replacing %s; output: %s", restored, stale[0].GUID, out)
		}
	})
}

// runOlderRunStart drives a step and three starts over one pair whose seed names the removed llm driver.
// The step may add no status strand, and each start must leave exactly one and turn follow on.
// The first two starts find the driver lock held, so the run's window is all they change.
// The second of them runs beside a runs strand, over an older build's status strand in a window of its own.
// It must replace that strand with one in an overview window of its own, right after the runs strand's.
// The last start finds the locks free and a driver session the earlier lym left, which must end for a Go driver.
func runOlderRunStart(t *testing.T, exe string, loc *lymcwd.Location, worktree string) {
	env := flowVerbEnv(t)
	registerPairTeardown(t, loc, worktree)
	seedOlderRun(t, loc)

	t.Run("loom step adds no status strand", func(t *testing.T) {
		requireNoStatusStrandAfter(t, exe, loc, worktree, env, "loom step", "loom", "step")
	})

	// A driver spawned here would start agents, whose windows take the viewer.
	driverLock := holdTestLock(t, shedrun.DriverLock(loc, shedrun.SelfRunID))

	t.Run("start leaves exactly one status strand", func(t *testing.T) {
		eng := probeReedEngine(t, loc)
		if _, err := eng.Up(); err != nil {
			t.Fatalf("reed up: %v", err)
		}
		if _, err := eng.AddStrand(statusStrandAddSpec("sleep 3600", shedrun.RecipeTapestry)); err != nil {
			t.Fatalf("add status strand: %v", err)
		}
		if count := statusStrandCount(t, eng, statusStrandDisplayName); count != 1 {
			t.Fatalf("status strands before start = %d; want 1", count)
		}
		// A second run in a reused pair starts over a session whose viewer turned follow off.
		setFollow(t, eng, "off")

		out, _, err := runLoomCLIWithEnvNoFatal(exe, worktree, env, loomStartTimeout, "loom", "start", "--"+shedrun.NoWaitFlag)
		if err != nil {
			t.Fatalf("lym loom start: %v; output: %s", err, out)
		}

		if count := statusStrandCount(t, eng, statusStrandDisplayName); count != 1 {
			t.Errorf("status strands after the start = %d; want 1; output: %s", count, out)
		}
		if got := readFollow(t, eng); got != "on" {
			t.Errorf("@lym_follow after the start = %q; want on; output: %s", got, out)
		}
		// The start spawned nothing, so the relevant window is the overview holding the status strand.
		if got, want := windowID(t, eng, "="+eng.SessionName()+":"), windowID(t, eng, statusStrandPane(t, eng)); got != want {
			t.Errorf("current window after the start = %s; want the status strand's window %s; output: %s", got, want, out)
		}
	})

	t.Run("start replaces an older status strand and leaves exactly one beside the runs strand", func(t *testing.T) {
		eng := probeReedEngine(t, loc)
		if _, err := eng.Up(); err != nil {
			t.Fatalf("reed up: %v", err)
		}
		// The status strand the start above left makes room for the older build's.
		for _, left := range statusStrands(t, eng) {
			if _, err := eng.RemoveStrand(left.GUID, false, ""); err != nil {
				t.Fatalf("remove the status strand the earlier start left: %v", err)
			}
		}
		runsSpec := reedengine.AddSpec{
			NameOverride: orchcli.RunsStrandName,
			Cmd:          "sleep 3600",
			Display:      render.Display{Anchor: render.AnchorOverview, Order: orchcli.RunsStrandOrder, Title: "beam: smoke"},
		}
		if _, err := eng.AddStrand(runsSpec); err != nil {
			t.Fatalf("add runs strand: %v", err)
		}
		older, err := eng.AddStrand(reedengine.AddSpec{
			NameOverride: statusStrandDisplayName,
			Cmd:          "sleep 3600",
			Display:      render.Display{Anchor: render.AnchorOwnWindow, KeepViewer: true},
		})
		if err != nil {
			t.Fatalf("add the older status strand: %v", err)
		}
		olderBuild := statuspane.BuildIdentity{Path: "/older/lym", Size: 9, ModTime: 9}
		if err := statuspane.WriteSidecar(statusSidecarPath(loc), older.GUID, olderBuild); err != nil {
			t.Fatalf("write the status sidecar: %v", err)
		}
		if count := statusStrandCount(t, eng, statusStrandDisplayName); count != 1 {
			t.Fatalf("status strands before start = %d; want 1", count)
		}
		// A second run in a reused pair starts over a session whose viewer turned follow off.
		setFollow(t, eng, "off")

		out, _, err := runLoomCLIWithEnvNoFatal(exe, worktree, env, loomStartTimeout, "loom", "start", "--"+shedrun.NoWaitFlag)
		if err != nil {
			t.Fatalf("lym loom start: %v; output: %s", err, out)
		}

		if count := statusStrandCount(t, eng, statusStrandDisplayName); count != 1 {
			t.Fatalf("status strands after the start = %d; want 1; output: %s", count, out)
		}
		status, err := eng.Status()
		if err != nil {
			t.Fatalf("reed status: %v", err)
		}
		for _, s := range status.Strands {
			if agentname.Matches(s.Name, statusStrandDisplayName) && s.GUID == older.GUID {
				t.Errorf("status strand guid = %s, the older strand's; want it replaced; output: %s", s.GUID, out)
			}
		}
		if got := readFollow(t, eng); got != "on" {
			t.Errorf("@lym_follow after the start = %q; want on; output: %s", got, out)
		}
		statusPane := statusStrandPane(t, eng)
		statusWindow := windowID(t, eng, statusPane)
		runsPane := strandPane(t, eng, orchcli.RunsStrandName)
		if statusWindow == windowID(t, eng, runsPane) {
			t.Errorf("status strand window = %s, the runs strand's window; want a window of its own; output: %s", statusWindow, out)
		}
		display := func(pane, format string) string {
			t.Helper()
			shown, err := execkit.Command(tmuxBinaryPath(t), "-L", eng.Socket(), "display-message", "-p", "-t", pane, format).Output()
			if err != nil {
				t.Fatalf("read %s of %s: %v", format, pane, err)
			}
			return strings.TrimSpace(string(shown))
		}
		if got := display(statusPane, "#{@lym_overview}"); got != "1" {
			t.Errorf("status window @lym_overview = %q; want 1; output: %s", got, out)
		}
		wantName := consoletitle.Title("", hubforge.TestShortname, "", shedrun.RecipeTapestry)
		if got := display(statusPane, "#{window_name}"); got != wantName {
			t.Errorf("status window name = %q; want %q, the hub shortname and the seeded recipe; output: %s", got, wantName, out)
		}
		statusIndex, err := strconv.Atoi(display(statusPane, "#{window_index}"))
		if err != nil {
			t.Fatalf("status window index: %v", err)
		}
		runsIndex, err := strconv.Atoi(display(runsPane, "#{window_index}"))
		if err != nil {
			t.Fatalf("runs window index: %v", err)
		}
		if statusIndex != runsIndex+1 {
			t.Errorf("status window index = %d; want %d, one above the runs window; output: %s", statusIndex, runsIndex+1, out)
		}
	})

	t.Run("start ends the driver session an earlier lym left and spawns a Go driver", func(t *testing.T) {
		eng := probeReedEngine(t, loc)
		if _, err := eng.Up(); err != nil {
			t.Fatalf("reed up: %v", err)
		}
		_, err := eng.AddStrand(reedengine.AddSpec{
			NameOverride: loomengine.LoomDriverStrandName,
			Cmd:          "sleep 3600",
			Display:      render.Display{Anchor: render.AnchorOwnWindow},
		})
		if err != nil {
			t.Fatalf("add the driver strand: %v", err)
		}
		if count := driverStrandCount(t, eng); count != 1 {
			t.Fatalf("driver strands before start = %d; want 1", count)
		}
		_ = driverLock.Release()

		out, exit, err := runLoomCLIWithEnvNoFatal(exe, worktree, env, loomStartTimeout, "loom", "start")
		if err != nil || exit != 0 {
			t.Fatalf("lym loom start: exit %d, err %v; output: %s", exit, err, out)
		}

		if count := driverStrandCount(t, eng); count != 0 {
			t.Errorf("driver strands after the start = %d; want 0; output: %s", count, out)
		}
		if _, err := os.Stat(loomengine.LoomDriverLog(loc)); err != nil {
			t.Errorf("stat the Go driver's log after the start: %v; want the spawned driver's; output: %s", err, out)
		}
	})
}
