// start_test.go drives the bring-up's beamUp over a fake strandOps, session starter and watcher spawn,
// asserting the recorded calls and the saved state without a spawn.

package orchcli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/statuspane"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStart_EnsuresTheRunsStrandBeforeTheOrch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	otherBuild := statuspane.BuildIdentity{Path: "/older/lym", Size: 9, ModTime: 9}
	wantDisplay := render.Display{Anchor: render.AnchorOverview, Order: RunsStrandOrder, Title: harnessRunsWindowTitle}
	tests := []struct {
		name    string
		strands []reedengine.StrandStatus
		// sidecarGUID and sidecarBuild, when the guid is set, are the sidecar written before start runs.
		sidecarGUID  string
		sidecarBuild *statuspane.BuildIdentity
		addErr       error
		wantCalls    []string
		// wantSidecarGUID is the guid the sidecar holds after start, empty for none.
		wantSidecarGUID string
		// wantWarning, when set, is a warning the report carries.
		wantWarning string
	}{
		{
			name:            "no runs strand adds one before the orch starts",
			wantCalls:       []string{"add", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantSidecarGUID: "added-runs",
		},
		{
			name:            "a live runs strand of this build is kept",
			strands:         []reedengine.StrandStatus{{GUID: "r1", Name: "runs", Live: true}},
			sidecarGUID:     "r1",
			wantCalls:       []string{withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantSidecarGUID: "r1",
		},
		{
			name:            "a live runs strand of another build is replaced",
			strands:         []reedengine.StrandStatus{{GUID: "r1", Name: "runs", Live: true}},
			sidecarGUID:     "r1",
			sidecarBuild:    &otherBuild,
			wantCalls:       []string{"replace", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantSidecarGUID: "replaced-runs",
		},
		{
			name:            "a dead runs strand is replaced",
			strands:         []reedengine.StrandStatus{{GUID: "r1", Name: "runs"}},
			sidecarGUID:     "r1",
			wantCalls:       []string{"replace", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantSidecarGUID: "replaced-runs",
		},
		{
			name:            "a loom status strand gets the runs strand added beside it, untouched",
			strands:         []reedengine.StrandStatus{{GUID: "s1", Name: "loom-status", Live: true}},
			wantCalls:       []string{"add", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantSidecarGUID: "added-runs",
		},
		{
			name:        "a failing add leaves start a success with the orch launched and the failure on the report",
			addErr:      errors.New("reed refused"),
			wantCalls:   []string{"add", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantWarning: "could not add the runs strand, so the beam overview is missing (reed refused); way forward: fix the cause it names, then run `lym beam start`",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, tt.strands...)
			h.cli.cfg.PermissionMode = "bypass"
			h.strands.addErr = tt.addErr
			sidecarPath := filepath.Join(h.cli.paths.Dir, runsSidecarFile)
			if tt.sidecarGUID != "" {
				build := h.build
				if tt.sidecarBuild != nil {
					build = *tt.sidecarBuild
				}
				if err := statuspane.WriteSidecar(sidecarPath, tt.sidecarGUID, build); err != nil {
					t.Fatal(err)
				}
			}

			code, env := h.run(t)
			if code != 0 || env["ok"] != true {
				t.Fatalf("start = exit %d, %v; want a success", code, env)
			}
			if warnings, _ := env["warnings"].([]any); tt.wantWarning != "" && !slices.Contains(warnings, any(tt.wantWarning)) {
				t.Errorf("report warnings = %v; want one %q", warnings, tt.wantWarning)
			}

			if !slices.Equal(h.calls, tt.wantCalls) {
				t.Errorf("calls = %v; want %v", h.calls, tt.wantCalls)
			}
			if !slices.Contains(tt.wantCalls, "replace") && (len(h.strands.replaced) != 0 || len(h.strands.removed) != 0) {
				t.Errorf("replaced = %v, removed = %v; want no strand replaced or removed", h.strands.replaced, h.strands.removed)
			}
			var specs []reedengine.AddSpec
			for _, added := range h.strands.added {
				specs = append(specs, added.spec)
			}
			for _, replaced := range h.strands.replaced {
				specs = append(specs, replaced.spec)
				if replaced.replaced != "r1" {
					t.Errorf("replaced guid = %q; want r1", replaced.replaced)
				}
			}
			for _, spec := range specs {
				if spec.NameOverride != "runs" || spec.Segment != "" || spec.Display != wantDisplay {
					t.Errorf("runs strand spec = %+v; want the runs name, no segment and the overview display titled after the beam", spec)
				}
				sh := shell.ForGOOS()
				if want := sh.Invoke(h.exe) + " " + sh.Quote("batten") + " " + sh.Quote("overview"); spec.Cmd != want {
					t.Errorf("runs strand command = %q; want %q", spec.Cmd, want)
				}
			}

			sidecar := statuspane.ReadSidecar(sidecarPath)
			switch {
			case tt.wantSidecarGUID == "" && sidecar != nil:
				t.Errorf("sidecar = %+v; want none", sidecar)
			case tt.wantSidecarGUID != "" && (sidecar == nil || sidecar.GUID != tt.wantSidecarGUID || sidecar.Build != h.build):
				t.Errorf("sidecar = %+v; want guid %q with the current build", sidecar, tt.wantSidecarGUID)
			}
		})
	}
}

func TestRunsWindowTitleOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		worktree string
		beam     bool
		want     string
	}{
		{"PrimeReadsPrime", "main", false, "beam: prime"},
		{"BeamReadsItsSlug", "workspaces", true, "beam: workspaces"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := runsWindowTitleOf(tt.worktree, tt.beam); got != tt.want {
				t.Errorf("runsWindowTitleOf(%q, %v) = %q; want %q", tt.worktree, tt.beam, got, tt.want)
			}
		})
	}
}

func TestStart_Flow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	held := &shuttleengine.SessionHeldError{SessionID: recordedTestSessionID, PID: 4242, Err: errors.New("session held")}
	tests := []struct {
		name    string
		strands []reedengine.StrandStatus
		seed    orchengine.State
		// resumeErrs answers each resume in turn.
		resumeErrs []error
		// foreignOwner makes another machine own the beam.
		foreignOwner bool
		wantCode     int
		wantArchives int
		wantCalls    []string
		wantStarts   int
		wantResumeID string
		// wantPrompt is the launched prompt, with ROLE standing for the role file's path.
		wantPrompt string
		// wantRemoteName is empty where no strand is listed, since the hub is no git repository to name one from.
		wantRemoteName string
		wantSource     string
		wantSessionID  string
	}{
		{
			name:       "AFreshStartResetsTheAbandonedPhase",
			seed:       orchengine.State{Phase: orchengine.PhaseClearing, Strand: "old", PhaseEventsOffset: 9},
			wantCalls:  []string{"add", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantStarts: 1, wantPrompt: "START ROLE", wantSource: orchengine.SourceFresh, wantSessionID: "minted-id",
		},
		{
			name:       "AResumeEndsTheLiveHolderAndResumesTheSameSession",
			strands:    []reedengine.StrandStatus{{GUID: "corpse", Name: "tst:orch"}},
			seed:       orchengine.State{Phase: orchengine.PhaseIdle, SessionID: recordedTestSessionID},
			resumeErrs: []error{held, nil},
			wantCalls:  []string{"add", withdrawOrch, releaseOrch, "remove", "start", "start", withdrawOrch, releaseOrch},
			wantStarts: 2, wantResumeID: recordedTestSessionID, wantPrompt: "RESTART REREAD ROLE", wantRemoteName: "neve::tst:orch",
			wantSource: orchengine.SourceResume, wantSessionID: recordedTestSessionID,
		},
		{
			name:         "AForeignOwnerIsRefusedAfterTheOwnerArchive",
			foreignOwner: true,
			wantCode:     1, wantArchives: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, tt.strands...)
			// The test writes its own start and restart stencils, so each launch prompt is compared whole.
			for name, text := range map[string]string{
				"orch-template-start":   "START {{.role_path}}",
				"orch-template-restart": "RESTART{{if .role_reread}} REREAD {{.role_path}}{{end}}",
			} {
				if err := os.WriteFile(stencilstore.Path(h.cli.stencilsDir, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			h.cli.cfg.PermissionMode = "bypass"
			h.cli.cfg.RemoteControl, h.cli.cfg.RemoteControlName = true, remoteControlTemplate
			h.cli.machineName = func() (string, error) { return "neve", nil }
			h.cli.orchRegistered = func(int) (bool, error) { return true, nil }
			h.cli.endOrch = func() ([]runproc.Ended, error) { return nil, nil }
			h.cli.remoteControlCheckpoint = func(string) (int64, error) { return 0, nil }
			h.starter.resumeErrs = tt.resumeErrs
			if tt.seed.Phase != "" {
				saveSeedState(t, h, tt.seed)
			}
			if tt.foreignOwner {
				h.cli.readBeamFacts = func() (beamFacts, error) {
					return beamFacts{slug: "b", here: "desktop", owner: "laptop", elsewhere: true}, nil
				}
			}
			archives := 0

			code, env := h.runWith(t, BeamUpOptions{Prepare: true, ArchiveOwned: func() error {
				archives++
				return nil
			}})

			if code != tt.wantCode || archives != tt.wantArchives {
				t.Fatalf("exit = %d, archives = %d, env %v; want exit %d and %d archives", code, archives, env, tt.wantCode, tt.wantArchives)
			}
			if !slices.Equal(h.calls, tt.wantCalls) {
				t.Errorf("calls = %v; want %v", h.calls, tt.wantCalls)
			}
			if len(h.starter.specs) != tt.wantStarts {
				t.Fatalf("starts = %d; want %d", len(h.starter.specs), tt.wantStarts)
			}
			if tt.wantCode != 0 {
				if msg, _ := env["error"].(string); !strings.Contains(msg, "lym adopt b") {
					t.Errorf("refusal = %q; want it to name `lym adopt b`", msg)
				}
				if state := readStateFile(t, h); state != nil || h.spawns != 0 {
					t.Errorf("state file = %q, spawns = %d; want none", state, h.spawns)
				}
				return
			}

			spec := h.starter.specs[len(h.starter.specs)-1]
			wantPrompt := strings.ReplaceAll(tt.wantPrompt, "ROLE", h.cli.paths.RolePath)
			if spec.Prompt != wantPrompt || spec.ResumeSessionID != tt.wantResumeID {
				t.Errorf("spec prompt, resume id = %q, %q; want %q, %q", spec.Prompt, spec.ResumeSessionID, wantPrompt, tt.wantResumeID)
			}
			if spec.PermissionMode != "bypass" || spec.RemoteControlName != tt.wantRemoteName ||
				spec.ConfigRole != agentconfig.RoleOrch || len(spec.Skills) != 0 {
				t.Errorf("spec = %+v; want permission mode bypass, remote-control name %q, the orch role and no skills", spec, tt.wantRemoteName)
			}
			if env["action"] != "relaunched" || env["strand"] != "new-guid" || env["prompt_source"] != tt.wantSource {
				t.Errorf("envelope = %v; want a relaunch of new-guid from %q", env, tt.wantSource)
			}
			st := h.state(t)
			if st.Phase != orchengine.PhaseIdle || st.Strand != "new-guid" || st.SessionID != tt.wantSessionID || st.PhaseEventsOffset != 0 {
				t.Errorf("state = %+v; want idle, strand new-guid, session %q and a zero offset", st, tt.wantSessionID)
			}
			if len(h.strands.added) != 1 || h.strands.added[0].spec.NameOverride != "runs" || h.spawns != 1 {
				t.Errorf("added = %+v, spawns = %d; want the runs strand and one watcher", h.strands.added, h.spawns)
			}
		})
	}
}

func TestStart_NoStrandLaunchesAndSpawnsWatcher(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	h := newStartHarness(t)
	h.cli.cfg.PermissionMode = "bypass"
	code, env := h.run(t)

	if code != 0 {
		t.Fatalf("exit = %d; env = %v", code, env)
	}
	if len(h.starter.specs) != 1 || h.spawns != 1 {
		t.Fatalf("starts = %d, spawns = %d; want 1 and 1", len(h.starter.specs), h.spawns)
	}
	spec := h.starter.specs[0]
	if !strings.Contains(spec.Prompt, h.cli.paths.RolePath) {
		t.Errorf("prompt = %q; want the start pointer at the role file", spec.Prompt)
	}
	role, err := os.ReadFile(h.cli.paths.RolePath)
	if err != nil {
		t.Fatalf("role file not rendered before launch: %v", err)
	}
	if len(role) == 0 || !strings.Contains(string(role), "Decision for <slug>:") {
		t.Errorf("role file = %q; want it rendered with its markers filled", role)
	}

	if spec.PermissionMode != "bypass" {
		t.Errorf("PermissionMode = %q; want bypass", spec.PermissionMode)
	}
	if !spec.ForkSubagents || !spec.AllowPush {
		t.Errorf("ForkSubagents, AllowPush = %v, %v; want both true", spec.ForkSubagents, spec.AllowPush)
	}
	if spec.ModelChoice.Engine != "claude" || spec.PromptEngine != "claude" {
		t.Errorf("engine/PromptEngine = %q/%q; want claude/claude, whatever shuttle's default engine is", spec.ModelChoice.Engine, spec.PromptEngine)
	}
	if !spec.Interactive || spec.NameOverride != "orch" || spec.Role != "orch" || !spec.Display.Focus {
		t.Errorf("spec = %+v; want interactive, focused and named orch", spec)
	}
	if spec.Display.Anchor != render.AnchorOwnWindow {
		t.Errorf("Display.Anchor = %q; want %q, so the orch gets a window of its own", spec.Display.Anchor, render.AnchorOwnWindow)
	}
	if spec.Segment != segmentcolor.Coordinator {
		t.Errorf("Segment = %q; want %q", spec.Segment, segmentcolor.Coordinator)
	}
	if spec.ConfigRole != agentconfig.RoleOrch || len(spec.Skills) != 0 {
		t.Errorf("ConfigRole/Skills = %q/%v; want %q and no skills on the spec", spec.ConfigRole, spec.Skills, agentconfig.RoleOrch)
	}
	if spec.SkillLoadTimeout != h.cli.cfg.HandoffTimeout() {
		t.Errorf("SkillLoadTimeout = %v; want the handoff timeout %v", spec.SkillLoadTimeout, h.cli.cfg.HandoffTimeout())
	}
	if want := "cd '" + h.cli.location.AnchorPath() + "'; lym orch resume-context"; spec.ContextAfterCompaction != want {
		t.Errorf("ContextAfterCompaction = %q; want %q", spec.ContextAfterCompaction, want)
	}
	if spec.TurnHookCommand != "lym slack hook" {
		t.Errorf("TurnHookCommand = %q; want %q", spec.TurnHookCommand, "lym slack hook")
	}
	if spec.Model != "opus" || spec.Effort != "high" {
		t.Errorf("model/effort = %q/%q; want opus/high", spec.Model, spec.Effort)
	}
	if len(spec.OutputFiles) != 1 || filepath.Dir(spec.OutputFiles[0]) != h.cli.paths.HandoffsDir || !strings.HasSuffix(spec.OutputFiles[0], ".never") {
		t.Errorf("output files = %v; want one session-*.never sentinel under %s", spec.OutputFiles, h.cli.paths.HandoffsDir)
	}

	// An existing strand is not listed in these rows unless strands says so, and the fixed name addresses creel either way.
	boom := errors.New("creel: cannot reach the daemon")
	corpse := []reedengine.StrandStatus{{GUID: "corpse", Name: "tst:orch"}}
	rounds := []struct {
		name         string
		strands      []reedengine.StrandStatus
		recorded     string
		withdrawErrs []error
		releaseErrs  []error
		wantCalls    []string
		// wantFailureIn is the text the recorded fresh_launch_failure holds, empty for none.
		wantFailureIn string
	}{
		{
			name:      "a relaunch withdraws and releases before removing the old strand and starting, then again after saving",
			strands:   corpse,
			wantCalls: []string{"add", withdrawOrch, releaseOrch, "remove", "start", withdrawOrch, releaseOrch},
		},
		{
			name:      "a resume after stop with no strand listed sends no first release, starts and records no failure",
			recorded:  recordedTestSessionID,
			wantCalls: []string{"add", withdrawOrch, "start", withdrawOrch, releaseOrch},
		},
		{
			name:          "a first release that fails records the failure and start succeeds",
			strands:       corpse,
			releaseErrs:   []error{boom},
			wantCalls:     []string{"add", withdrawOrch, releaseOrch, "remove", "start", withdrawOrch, releaseOrch},
			wantFailureIn: "release before the fresh launch: " + boom.Error(),
		},
		{
			name:          "a second withdraw that fails records the failure and start succeeds",
			strands:       corpse,
			withdrawErrs:  []error{nil, boom},
			wantCalls:     []string{"add", withdrawOrch, releaseOrch, "remove", "start", withdrawOrch, releaseOrch},
			wantFailureIn: "withdraw after the fresh launch: " + boom.Error(),
		},
		{
			name:          "a second release that fails records the failure and start succeeds",
			releaseErrs:   []error{boom},
			wantCalls:     []string{"add", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantFailureIn: "release after the fresh launch: " + boom.Error(),
		},
	}
	for _, tt := range rounds {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, tt.strands...)
			h.creel.withdrawErrs, h.creel.releaseErrs = tt.withdrawErrs, tt.releaseErrs
			if tt.recorded != "" {
				saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1", SessionID: tt.recorded})
			}

			if code, env := h.run(t); code != 0 || env["ok"] != true {
				t.Fatalf("start = exit %d, %v; want a success", code, env)
			}
			if !slices.Equal(h.calls, tt.wantCalls) {
				t.Errorf("calls = %v; want %v", h.calls, tt.wantCalls)
			}
			failure := h.state(t).FreshLaunchFailure
			if tt.wantFailureIn == "" && failure != "" || !strings.Contains(failure, tt.wantFailureIn) {
				t.Errorf("fresh_launch_failure = %q; want one holding %q", failure, tt.wantFailureIn)
			}
		})
	}

	t.Run("a withdrawn resume line clears the noticed mark of the entry owning the old recorded GUID only", func(t *testing.T) {
		t.Parallel()

		h := newStartHarness(t, corpse...)
		// The .git directory makes this worktree the prime, not a task worktree.
		if err := os.MkdirAll(filepath.Join(h.cli.location.WorktreePath(), ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		geometry, err := hubgeom.PauseGeometry(h.cli.location)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		entryOf := func(guid string, pausedAt time.Time) pauserecord.Entry {
			return pauserecord.Entry{
				Scope: pauserecord.ScopeHub, PausedAt: pausedAt, ResumedAt: now,
				Sessions: []pauserecord.Session{{GUID: guid, Orch: true, ResumeNoticed: true}},
			}
		}
		if _, err := pauserecord.Update(geometry.RecordPath, now, func(r *pauserecord.Record) error {
			r.Resumed = append(r.Resumed, entryOf("old-guid", now.Add(-2*time.Minute)), entryOf("other-guid", now.Add(-time.Minute)))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, Strand: "old-guid"})
		h.creel.withdrawn = [][]orchengine.CreelWithdrawn{{{ID: 5, Subject: pauserecord.ResumeLine}}}

		if code, env := h.run(t); code != 0 {
			t.Fatalf("start = exit %d, %v; want a success", code, env)
		}
		record, err := pauserecord.Read(geometry.RecordPath)
		if err != nil {
			t.Fatal(err)
		}
		noticed := map[string]bool{}
		for _, entry := range record.Resumed {
			noticed[entry.Sessions[0].GUID] = entry.Sessions[0].ResumeNoticed
		}
		if noticed["old-guid"] || !noticed["other-guid"] {
			t.Errorf("noticed marks = %v; want the old GUID's cleared and the other kept", noticed)
		}
	})
}

func TestStart_LiveStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cases := []struct {
		name string
		// watcher holds watch.lock;
		// stopping records the watcher stopping;
		// releases frees the lock on the first sleep.
		watcher, stopping, releases bool
		wantAction                  string
		wantSpawns                  int
		wantSleeps                  int
		wantStopping                bool
		// seed, when set, is the state saved before start runs, replacing the one stopping seeds.
		seed *orchengine.State
		// wantSessionID is the session id the saved state holds after start.
		wantSessionID string
		// wantCreelCalls are the creel calls start made, none for a strand the state already names.
		wantCreelCalls []string
		// wantStrandAtCalls is the strand the persisted state names at each of those calls,
		// which shows the rounds run around the reset.
		wantStrandAtCalls []string
		// withdrawErr fails the first withdraw: start then binds nothing and reports creel's error.
		withdrawErr error
	}{
		{
			name: "with a watcher does nothing", watcher: true, wantAction: actionAlreadyRunning,
			wantCreelCalls:    []string{"withdraw:orch", "release:orch", "withdraw:orch", "release:orch"},
			wantStrandAtCalls: []string{"", "", "g1", "g1"},
		},
		{
			name: "without a watcher spawns the watcher only", wantAction: actionSpawnedWatcher, wantSpawns: 1,
			wantCreelCalls:    []string{"withdraw:orch", "release:orch", "withdraw:orch", "release:orch"},
			wantStrandAtCalls: []string{"", "", "g1", "g1"},
		},
		{name: "a stopping watcher that exits is replaced", watcher: true, stopping: true, releases: true, wantAction: actionSpawnedWatcher, wantSpawns: 1, wantSleeps: 1, wantSessionID: "g1-id"},
		{name: "a stopping watcher that never exits is reported live", watcher: true, stopping: true, wantAction: actionAlreadyRunning, wantSleeps: 3, wantStopping: true, wantSessionID: "g1-id"},
		{
			name:              "a live strand other than the recorded one clears the session id, with a round of creel calls on each side of the reset",
			seed:              &orchengine.State{Phase: orchengine.PhaseIdle, Strand: "old", SessionID: "old-id"},
			wantAction:        actionSpawnedWatcher,
			wantSpawns:        1,
			wantCreelCalls:    []string{"withdraw:orch", "release:orch", "withdraw:orch", "release:orch"},
			wantStrandAtCalls: []string{"old", "old", "g1", "g1"},
		},
		{
			name:        "a live strand other than the recorded one binds nothing when the first withdraw fails",
			seed:        &orchengine.State{Phase: orchengine.PhaseIdle, Strand: "old", SessionID: "old-id"},
			withdrawErr: errors.New("creel: the daemon did not start"),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, reedengine.StrandStatus{GUID: "g1", Name: "orch", Live: true})
			var marked []string
			h.cli.markRemoteControl = func(guid string) error {
				marked = append(marked, guid)
				return nil
			}
			seed := c.seed
			if c.stopping {
				seed = &orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1", SessionID: "g1-id", WatcherStopping: true}
			}
			if seed != nil {
				if err := orchengine.SaveState(h.cli.paths, *seed); err != nil {
					t.Fatal(err)
				}
			}
			if c.watcher {
				if err := os.MkdirAll(h.cli.paths.Dir, 0o755); err != nil {
					t.Fatal(err)
				}
				l, err := lock.AcquireWriteLock(h.cli.paths.WatchLockPath)
				if err != nil {
					t.Fatal(err)
				}
				released := false
				release := func() {
					if !released {
						released = true
						l.Release()
					}
				}
				defer release()
				if c.releases {
					h.onSleep = release
				}
			}

			var strandAtCalls []string
			h.creel.onCall = func() { strandAtCalls = append(strandAtCalls, h.state(t).Strand) }
			if c.withdrawErr != nil {
				h.creel.withdrawErrs = []error{c.withdrawErr}
				before := h.state(t)

				code, env := h.run(t)
				if msg, _ := env["error"].(string); code == 0 || !strings.Contains(msg, c.withdrawErr.Error()) {
					t.Fatalf("exit = %d; env = %v; want creel's error", code, env)
				}
				if st := h.state(t); !reflect.DeepEqual(st, before) || h.spawns != 0 {
					t.Errorf("state = %+v, spawns = %d; want the state %+v unchanged and no watcher", st, h.spawns, before)
				}
				return
			}

			code, env := h.run(t)
			if code != 0 || env["action"] != c.wantAction {
				t.Fatalf("exit = %d; env = %v", code, env)
			}
			if !slices.Equal(h.creel.fakeCreel.calls, c.wantCreelCalls) || !slices.Equal(strandAtCalls, c.wantStrandAtCalls) {
				t.Errorf("creel calls = %v on strands %v; want %v on strands %v", h.creel.fakeCreel.calls, strandAtCalls, c.wantCreelCalls, c.wantStrandAtCalls)
			}
			if len(h.starter.specs) != 0 || h.spawns != c.wantSpawns {
				t.Errorf("starts = %d, spawns = %d; want 0 and %d", len(h.starter.specs), h.spawns, c.wantSpawns)
			}
			if h.sleeps != c.wantSleeps {
				t.Errorf("sleeps = %d; want %d", h.sleeps, c.wantSleeps)
			}
			if c.wantStopping {
				if env["watcher_stopping"] != true || env["hint"] != stoppingWatcherHint {
					t.Errorf("envelope = %v; want watcher_stopping true and the hint", env)
				}
			} else if _, has := env["watcher_stopping"]; has {
				t.Errorf("envelope = %v; want no watcher_stopping", env)
			}
			if !c.watcher || c.releases {
				if st := h.state(t); st.Strand != "g1" || st.SessionID != c.wantSessionID {
					t.Errorf("state strand = %q, session id = %q; want the adopted g1 and %q", st.Strand, st.SessionID, c.wantSessionID)
				}
			}
			if len(marked) != 0 {
				t.Errorf("marked strands = %v; want none for a strand already running", marked)
			}
		})
	}
}

func TestExitRelaunch_RestartsCarryTheExitNote(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	relaunchAfterExit := func(c *orchCLI, st orchengine.State) (orchengine.State, error) {
		return c.relaunchAfterExit(st, "payments")
	}
	freshRestart := func(slugErr error) func(c *orchCLI, st orchengine.State) (orchengine.State, error) {
		return func(c *orchCLI, st orchengine.State) (orchengine.State, error) {
			return c.restartWatchedOrch(st, true, func() (string, error) { return "payments", slugErr })
		}
	}
	tests := []struct {
		name string
		// marked is the seeded state's exit-relaunch mark.
		marked bool
		// relaunch is the restart the watcher runs over the seeded state.
		relaunch func(c *orchCLI, st orchengine.State) (orchengine.State, error)
		// resumeErr is what the resume fails with;
		// nil starts it.
		resumeErr error
		// hubStopping has a stop of the whole hub run meanwhile, which refuses the relaunch.
		hubStopping bool
		// wantResumes is the session id each launch resumed, in launch order, empty for a fresh launch.
		wantResumes []string
		// wantSaved is the session id the saved state records afterwards.
		wantSaved string
		// wantMark is the saved state's exit-relaunch mark, and wantNote whether the last prompt carries the note.
		wantMark, wantNote bool
	}{
		{
			name: "ResumesTheRecordedSession", relaunch: relaunchAfterExit,
			wantResumes: []string{recordedTestSessionID}, wantSaved: recordedTestSessionID, wantMark: true, wantNote: true,
		},
		{
			name: "LaunchesFreshWhenThisMachineHoldsNoTranscript", relaunch: relaunchAfterExit,
			resumeErr: shuttleengine.ErrNoTranscript, wantResumes: []string{recordedTestSessionID, ""}, wantSaved: "minted-id",
			wantMark: true, wantNote: true,
		},
		{
			name: "AFreshRestartOfTheRelaunchedSessionCarriesTheNoteToo", marked: true, relaunch: freshRestart(nil),
			wantResumes: []string{""}, wantSaved: "minted-id", wantMark: true, wantNote: true,
		},
		{
			name: "AFreshRestartOfAnotherSessionCarriesNoNote", relaunch: freshRestart(nil),
			wantResumes: []string{""}, wantSaved: "minted-id",
		},
		{
			name: "AFreshRestartGoesOnWithoutANoteItCannotMake", marked: true, relaunch: freshRestart(errors.New("no worktree list")),
			wantResumes: []string{""}, wantSaved: "minted-id", wantMark: true,
		},
		{name: "AnOrchLeftDuringAHubStopStaysDown", relaunch: relaunchAfterExit, hubStopping: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, reedengine.StrandStatus{GUID: "exited", Name: "orch", Present: true, OwnWindow: true})
			h.starter.resumeErr = tt.resumeErr
			saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, Strand: "exited", SessionID: recordedTestSessionID, ExitRelaunch: tt.marked})

			if tt.hubStopping {
				holdStopLock(t, fabriclayout.HubStopLockPath(h.cli.location.HubPath))
			}

			next, err := tt.relaunch(h.cli, h.state(t))
			if tt.hubStopping {
				if !errors.Is(err, orchengine.ErrStopUnderWay) || next.Strand != "exited" || len(h.calls) != 0 {
					t.Errorf("relaunch = %+v, %v with calls %v; want ErrStopUnderWay and the exited strand left alone", next, err, h.calls)
				}
				return
			}
			if err != nil || next.Strand != "new-guid" || next.SessionID != tt.wantSaved || next.ExitRelaunch != tt.wantMark {
				t.Fatalf("relaunch = %+v, %v; want strand new-guid, session %q, exit-relaunch mark %v and no error", next, err, tt.wantSaved, tt.wantMark)
			}
			var resumes []string
			for _, spec := range h.starter.specs {
				resumes = append(resumes, spec.ResumeSessionID)
			}
			if !slices.Equal(resumes, tt.wantResumes) {
				t.Fatalf("resumed sessions = %q; want %q", resumes, tt.wantResumes)
			}
			if prompt := h.starter.specs[len(h.starter.specs)-1].Prompt; strings.Contains(prompt, "`lym beam stop payments`") != tt.wantNote {
				t.Errorf("launch prompt = %q; want the exit note naming `lym beam stop payments`: %v", prompt, tt.wantNote)
			}
		})
	}
}

const recordedTestSessionID = "11111111-2222-3333-4444-555555555555"

// holdStopLock holds the lock at path, as a running stop does, until the test ends.
func holdStopLock(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	held, err := lock.AcquireWriteLock(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Release() })
}

func TestStart_Refusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cases := []struct {
		name    string
		strands []reedengine.StrandStatus
		wantIn  []string
		// seed, when set, writes the state file before start runs.
		seed func(t *testing.T, h *startHarness)
		// wantNothingStarted asserts the refusal came before the dobby, the runs strand and the orch.
		wantNothingStarted bool
	}{
		{
			name: "two orch strands",
			strands: []reedengine.StrandStatus{
				{GUID: "g1", Name: "orch", Live: true},
				{GUID: "g2", Name: "orch", Live: false},
			},
			wantIn: []string{"g1", "g2"},
		},
		{
			name: "a first withdraw refused reports creel's error with the way forward",
			seed: func(t *testing.T, h *startHarness) {
				h.creel.withdrawErrs = []error{errors.New("creel: the worktree's reed state is unreadable")}
			},
			wantIn: []string{"creel: the worktree's reed state is unreadable", "way forward", "lym beam start"},
		},
		{
			name: "a beam another machine owns names the owner and the takeover",
			seed: func(t *testing.T, h *startHarness) {
				h.cli.readBeamFacts = func() (beamFacts, error) {
					return beamFacts{slug: "b", here: "desktop", owner: "laptop", elsewhere: true}, nil
				}
			},
			wantIn:             []string{`"laptop"`, "lym adopt b"},
			wantNothingStarted: true,
		},
		{
			name: "an orch strand name that cannot be formed fails before any round",
			seed: func(t *testing.T, h *startHarness) {
				h.cli.fixedOrchStrandName = func() (string, error) {
					return "", errors.New("orch: the hub has no usable shortname record to name the orch strand")
				}
			},
			wantIn: []string{"no usable shortname record"},
		},
		{
			name: "a stop of the whole hub under way starts nothing",
			seed: func(t *testing.T, h *startHarness) {
				holdStopLock(t, fabriclayout.HubStopLockPath(h.cli.location.HubPath))
			},
			wantIn:             []string{"the whole hub is being stopped", "lym beam start"},
			wantNothingStarted: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, c.strands...)
			h.cli.startDobby = func() (dobbyengine.StartEntry, error) {
				h.calls = append(h.calls, "dobby")
				return dobbyengine.StartEntry{}, nil
			}
			if c.seed != nil {
				c.seed(t, h)
			}
			before := readStateFile(t, h)

			code, env := h.run(t)
			msg, _ := env["error"].(string)
			if code == 0 {
				t.Fatalf("exit = 0; env = %v; want a refusal", env)
			}
			for _, want := range c.wantIn {
				if !strings.Contains(msg, want) {
					t.Errorf("refusal %q missing %q", msg, want)
				}
			}
			if len(h.starter.specs) != 0 || h.spawns != 0 {
				t.Errorf("starts = %d, spawns = %d; want none", len(h.starter.specs), h.spawns)
			}
			if len(h.strands.removed) != 0 {
				t.Errorf("removed strands = %v; want none", h.strands.removed)
			}
			if c.wantNothingStarted && len(h.calls) != 0 {
				t.Errorf("calls = %v; want no dobby, window or orch started before the refusal", h.calls)
			}
			if after := readStateFile(t, h); !bytes.Equal(before, after) {
				t.Errorf("state file = %q; want it unchanged from %q", after, before)
			}
		})
	}
}

func TestStart_OwnLandingStartsTheOrchAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	h := newStartHarness(t)
	h.cli.cfg.PermissionMode = "bypass"
	h.cli.readBeamFacts = func() (beamFacts, error) {
		return beamFacts{slug: "b", here: "desktop", held: true, ownLanding: true, status: boardengine.RunStatus("running", "Finalize")}, nil
	}
	h.cli.startDobby = func() (dobbyengine.StartEntry, error) {
		h.calls = append(h.calls, "dobby")
		return dobbyengine.StartEntry{}, nil
	}

	code, env := h.run(t)

	if code != 0 || env["ok"] != true {
		t.Fatalf("start = exit %d, %v; want a success for a beam held by its own landing", code, env)
	}
	if slices.Contains(h.calls, "dobby") {
		t.Errorf("calls = %v; want no dobby start for a beam in its own landing", h.calls)
	}
	if len(h.starter.specs) != 1 {
		t.Errorf("starts = %d; want the orch started once", len(h.starter.specs))
	}
	if warnings := warningText(env); !strings.Contains(warnings, "dobby stays down") || !strings.Contains(warnings, "lym batten status b") {
		t.Errorf("warnings = %q; want the dobby-stays-down warning naming `lym batten status b`", warnings)
	}
}

func TestStart_ArchivesBeforeRefusingAForeignOwner(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		owner        string
		move         string
		archiveErr   error
		wantArchives int
		wantIn       []string
		wantNotIn    string
	}{
		{name: "AForeignOwnerArchivesThenRefuses", owner: "laptop", wantArchives: 1, wantIn: []string{"lym adopt b"}, wantNotIn: "archiving"},
		{
			name: "AFailedArchiveJoinsTheRefusal", owner: "laptop", archiveErr: errors.New("origin unreachable"), wantArchives: 1,
			wantIn: []string{"lym adopt b", "origin unreachable", "a re-run of `lym beam start` retries it"},
		},
		{name: "AnotherRefusalArchivesNothing", move: "finish the anchor change", wantIn: []string{"anchor change"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t)
			h.cli.readBeamFacts = func() (beamFacts, error) {
				return beamFacts{slug: "b", here: "desktop", owner: tt.owner, elsewhere: tt.owner != "", moveWayForward: tt.move}, nil
			}
			archives := 0

			code, env := h.runWith(t, BeamUpOptions{Prepare: true, ArchiveOwned: func() error {
				archives++
				return tt.archiveErr
			}})

			msg, _ := env["error"].(string)
			if code == 0 {
				t.Fatalf("exit = 0; env = %v; want a refusal", env)
			}
			if archives != tt.wantArchives {
				t.Errorf("archives = %d; want %d", archives, tt.wantArchives)
			}
			for _, want := range tt.wantIn {
				if !strings.Contains(msg, want) {
					t.Errorf("refusal %q missing %q", msg, want)
				}
			}
			if tt.wantNotIn != "" && strings.Contains(msg, tt.wantNotIn) {
				t.Errorf("refusal %q names %q; want an archive that succeeded left out", msg, tt.wantNotIn)
			}
		})
	}
}

func TestStart_ReconcilesTheHubFirst(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const stopSentinel = "SENTINEL-way-forward-of-the-stopped-branch"
	addRemovedPair := func(h *startHarness) {
		h.report.Mutations = fabriclayout.MutationsOf([]fabriclayout.Mutation{
			{Kind: fabriclayout.KindWorktreeRemoved, Target: "/hub/ended-slug", Detail: "ended pair removed"},
		})
	}
	liveOrch := reedengine.StrandStatus{GUID: "g1", Name: "orch", Live: true}
	tests := []struct {
		name    string
		strands []reedengine.StrandStatus
		prepare func(t *testing.T, h *startHarness)
		wantOK  bool
		check   func(t *testing.T, h *startHarness, env map[string]any)
	}{
		{
			name: "the reconcile runs before the launch and its report and the failed pushes are on the envelope",
			prepare: func(t *testing.T, h *startHarness) {
				h.report.Branches = []fabriclayout.BranchOutcome{{Branch: "main", Repo: "code", State: fabriclayout.BranchFastForward, Moved: true}}
				failed := fabriclayout.FailedPush{Repo: "code", Branch: "feature", Class: fabriclayout.PushFailureAuth, Error: "403"}
				if err := fabricengine.RecordPushFailure(h.cli.location.HubPath, failed, time.Now()); err != nil {
					t.Fatal(err)
				}
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if h.reconciles != 1 || h.callsAtReconcile != 0 || len(h.starter.specs) != 1 {
					t.Errorf("reconciles = %d at call %d, starts = %d; want one reconcile before the one launch", h.reconciles, h.callsAtReconcile, len(h.starter.specs))
				}
				if report, ok := env["reconcile"].(map[string]any); !ok || len(envList(t, report, "Branches")) != 1 {
					t.Errorf("envelope reconcile = %#v; want the report with its one branch", env["reconcile"])
				}
				pushes := envList(t, env, "failed_pushes")
				if row, _ := pushes[0].(map[string]any); len(pushes) != 1 || row["branch"] != "feature" {
					t.Errorf("failed_pushes = %v; want the one recorded push", pushes)
				}
				if got := envList(t, env, "mutations"); len(got) != 0 || env["partial"] != false {
					t.Errorf("mutations = %v, partial = %v; want an empty array and false", got, env["partial"])
				}
			},
		},
		{
			name: "a stop launches and its summary is a line of the start prompt",
			prepare: func(t *testing.T, h *startHarness) {
				h.report.Branches = []fabriclayout.BranchOutcome{{Branch: "main", Repo: "code", State: fabriclayout.BranchDirty, WayForward: stopSentinel}}
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				summary := h.report.Summary()
				if !strings.Contains(summary, stopSentinel) {
					t.Fatalf("summary = %q; want the stop's way forward", summary)
				}
				if len(h.starter.specs) != 1 || !strings.Contains(h.starter.specs[0].Prompt, summary) {
					t.Errorf("starts = %d; want one whose prompt carries %q", len(h.starter.specs), summary)
				}
			},
		},
		{
			name: "a launch failing after a teardown mutation reports it as partial",
			prepare: func(t *testing.T, h *startHarness) {
				addRemovedPair(h)
				h.starter.err = errors.New("provider never came up")
			},
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if got := envList(t, env, "mutations"); len(got) != 1 || env["partial"] != true {
					t.Errorf("mutations = %v, partial = %v; want the one mutation and true", got, env["partial"])
				}
			},
		},
		{
			name:    "a launch failing after an empty reconcile record is not partial",
			prepare: func(t *testing.T, h *startHarness) { h.starter.err = errors.New("provider never came up") },
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if got := envList(t, env, "mutations"); len(got) != 0 || env["partial"] != false {
					t.Errorf("mutations = %v, partial = %v; want an empty array and false", got, env["partial"])
				}
			},
		},
		{
			name:    "an unreachable origin launches with the warning",
			prepare: func(t *testing.T, h *startHarness) { h.report.Unreachable = true },
			wantOK:  true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if warning := warningText(env); !strings.Contains(warning, "unreachable") || len(h.starter.specs) != 1 {
					t.Errorf("warning = %q, starts = %d; want the unreachable warning and one launch", warning, len(h.starter.specs))
				}
			},
		},
		{
			name: "a reconcile error launches with the error reported",
			prepare: func(t *testing.T, h *startHarness) {
				h.reconcileErr = errors.New("ls-remote failed for the records repository")
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if warning := warningText(env); !strings.Contains(warning, "ls-remote failed for the records repository") || len(h.starter.specs) != 1 {
					t.Errorf("warning = %q, starts = %d; want the reconcile error and one launch", warning, len(h.starter.specs))
				}
			},
		},
		{
			name: "a hub with no prime owner claims it once and reports the claim",
			prepare: func(t *testing.T, h *startHarness) {
				h.claims = []claimAnswer{{claimed: "desktop"}}
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if warning := warningText(env); h.claimCalls != 1 || !strings.Contains(warning, "claimed for machine desktop") || len(h.starter.specs) != 1 {
					t.Errorf("claims = %d, warning = %q, starts = %d; want one claim reported and one launch", h.claimCalls, warning, len(h.starter.specs))
				}
			},
		},
		{
			name: "a lost claim reports the other machine and the launch goes on",
			prepare: func(t *testing.T, h *startHarness) {
				h.claims = []claimAnswer{{lostTo: "laptop"}}
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if warning := warningText(env); !strings.Contains(warning, "machine laptop") || len(h.starter.specs) != 1 {
					t.Errorf("warning = %q, starts = %d; want the other machine named and one launch", warning, len(h.starter.specs))
				}
			},
		},
		{
			name: "a failing claim warns and the launch goes on",
			prepare: func(t *testing.T, h *startHarness) {
				h.claims = []claimAnswer{{err: errors.New("origin is unreachable")}}
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if warning := warningText(env); !strings.Contains(warning, "origin is unreachable") || len(h.starter.specs) != 1 {
					t.Errorf("warning = %q, starts = %d; want the failure and one launch", warning, len(h.starter.specs))
				}
			},
		},
		{
			name: "under NoPrimeClaim a hub with no prime owner is reconciled but its prime is left unclaimed",
			prepare: func(t *testing.T, h *startHarness) {
				h.claims = []claimAnswer{{claimed: "desktop"}}
				h.noPrimeClaim = true
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if h.reconciles != 1 || h.claimCalls != 0 || strings.Contains(warningText(env), "claimed for machine") || len(h.starter.specs) != 1 {
					t.Errorf("reconciles = %d, claims = %d, warning = %q, starts = %d; want one reconcile, no claim and one launch", h.reconciles, h.claimCalls, warningText(env), len(h.starter.specs))
				}
			},
		},
		{
			name: "an owned_elsewhere beam and task are ended once before the launch, the dobby with the beam only, and named in owner_pauses",
			prepare: func(t *testing.T, h *startHarness) {
				h.report.Entries = []fabriclayout.EntryOutcome{
					{Slug: "p1", State: fabriclayout.EntryOwnedElsewhere, Local: true, Owner: "laptop"},
					{Slug: "p2", State: fabriclayout.EntryOwnedElsewhere, Local: true, Owner: "laptop"},
				}
				h.pauseOwned = true
				h.beams = map[string]bool{"p1": true}
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				ended := envList(t, env, "owner_pauses")
				if !reflect.DeepEqual(h.ownerPaused, []string{"p1", "p2"}) || !reflect.DeepEqual(h.ownerEndDobby, map[string]bool{"p1": true, "p2": false}) ||
					len(ended) != 2 || h.callsAtOwnerPause != 0 || len(h.starter.specs) != 1 {
					t.Errorf("ended = %v, dobby flags = %v, owner_pauses = %v, calls before the end = %d, starts = %d; want p1 with its dobby and p2 without, before any strand call, and one launch",
						h.ownerPaused, h.ownerEndDobby, ended, h.callsAtOwnerPause, len(h.starter.specs))
				}
				for i, want := range []string{"p1", "p2"} {
					if row, _ := ended[i].(map[string]any); row["slug"] != want || row["owner"] != "laptop" {
						t.Errorf("owner_pauses[%d] = %v; want slug %s owned by laptop", i, ended[i], want)
					}
				}
			},
		},
		{
			name: "a failing end warns naming the re-run of beam start and the launch goes on",
			prepare: func(t *testing.T, h *startHarness) {
				h.report.Entries = []fabriclayout.EntryOutcome{{Slug: "p1", State: fabriclayout.EntryOwnedElsewhere, Local: true, Owner: "laptop"}}
				h.pauseOwned, h.pauseOwnedErr = true, errors.New("end refused")
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				warning := warningText(env)
				if !strings.Contains(warning, "p1 is owned by machine laptop and could not be ended (end refused); re-run `lym beam start`, which ends it again") || len(envList(t, env, "owner_pauses")) != 0 || len(h.starter.specs) != 1 {
					t.Errorf("warning = %q, starts = %d; want the failure and the re-run named, nothing ended and one launch", warning, len(h.starter.specs))
				}
			},
		},
		{
			name: "a failed beam read ends nothing for that entry and warns, and the launch goes on",
			prepare: func(t *testing.T, h *startHarness) {
				h.report.Entries = []fabriclayout.EntryOutcome{{Slug: "p1", State: fabriclayout.EntryOwnedElsewhere, Local: true, Owner: "laptop"}}
				h.pauseOwned, h.beamErr = true, errors.New("board unreadable")
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				warning := warningText(env)
				if !strings.Contains(warning, "p1 is owned by machine laptop and could not be ended (board unreadable); re-run `lym beam start`, which ends it again") || len(h.ownerPaused) != 0 || len(envList(t, env, "owner_pauses")) != 0 || len(h.starter.specs) != 1 {
					t.Errorf("warning = %q, ended = %v, starts = %d; want the read's error named, nothing ended and one launch", warning, h.ownerPaused, len(h.starter.specs))
				}
			},
		},
		{
			name: "with no end wired an owned_elsewhere entry is named under the warnings and the launch goes on",
			prepare: func(t *testing.T, h *startHarness) {
				h.report.Entries = []fabriclayout.EntryOutcome{{Slug: "p1", State: fabriclayout.EntryOwnedElsewhere, Local: true, Owner: "laptop"}}
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if warning := warningText(env); !strings.Contains(warning, "p1 is owned by machine laptop and was not ended; re-run `lym beam start`, which ends it again") || len(h.starter.specs) != 1 {
					t.Errorf("warning = %q, starts = %d; want p1 and its owner named as not ended and one launch", warning, len(h.starter.specs))
				}
			},
		},
		{
			name:    "an already-live strand still runs the reconcile and reports it",
			strands: []reedengine.StrandStatus{liveOrch},
			prepare: func(t *testing.T, h *startHarness) { addRemovedPair(h) },
			wantOK:  true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if h.reconciles != 1 || env["action"] != actionSpawnedWatcher || len(envList(t, env, "mutations")) != 1 {
					t.Errorf("reconciles = %d, env = %v; want one reconcile and its mutation reported", h.reconciles, env)
				}
			},
		},
		{
			name: "without Prepare nothing is reconciled, claimed or paused and the launch goes on",
			prepare: func(t *testing.T, h *startHarness) {
				addRemovedPair(h)
				h.report.Entries = []fabriclayout.EntryOutcome{{Slug: "p1", State: fabriclayout.EntryOwnedElsewhere, Local: true, Owner: "laptop"}}
				h.claims = []claimAnswer{{claimed: "desktop"}}
				h.pauseOwned = true
				h.prepareOff = true
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if h.reconciles != 0 || h.claimCalls != 0 || len(h.ownerPaused) != 0 || len(h.starter.specs) != 1 {
					t.Errorf("reconciles = %d, claims = %d, paused = %v, starts = %d; want none reconciled, claimed or paused and one launch", h.reconciles, h.claimCalls, h.ownerPaused, len(h.starter.specs))
				}
				if got := envList(t, env, "mutations"); len(got) != 0 || len(envList(t, env, "owner_pauses")) != 0 || warningText(env) != "" {
					t.Errorf("env = %v; want no mutation, owner end or warning", env)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, tt.strands...)
			tt.prepare(t, h)
			code, env := h.run(t)
			if (code == 0) != tt.wantOK {
				t.Fatalf("exit = %d; env = %v; want success = %v", code, env, tt.wantOK)
			}
			tt.check(t, h, env)
		})
	}
}

//testtiming:keep pins that a failed launch spawns no watcher and leaves the saved state unchanged
func TestStart_StarterErrorFailsAndSavesNoState(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cases := []struct {
		name string
		err  string
		// seed, when set, is the state saved before start runs.
		seed *orchengine.State
	}{
		{name: "fresh launch", err: "provider never came up"},
		{
			name: "a failed resume",
			err:  "pane never came up",
			seed: &orchengine.State{Phase: orchengine.PhaseIdle, SessionID: "rec-id"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t)
			h.starter.err = errors.New(c.err)
			if c.seed != nil {
				saveSeedState(t, h, *c.seed)
			}
			before := h.state(t)

			code, env := h.run(t)
			msg, _ := env["error"].(string)
			if code == 0 || !strings.Contains(msg, c.err) {
				t.Fatalf("exit = %d; env = %v", code, env)
			}
			if h.spawns != 0 {
				t.Errorf("spawns = %d; want none after a failed launch", h.spawns)
			}
			if st := h.state(t); !reflect.DeepEqual(st, before) {
				t.Errorf("state = %+v; want the seeded state %+v, unchanged", st, before)
			}
		})
	}
}

func TestStart_ResumesTheRecordedSession(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	corpse := []reedengine.StrandStatus{{GUID: "corpse", Name: "orch", Live: false}}
	cases := []struct {
		name    string
		strands []reedengine.StrandStatus
		warning string
		// recorded is the session id the seeded state holds.
		recorded string
		// note, when set, is a last completed handoff file that exists, in place of a missing one.
		note bool
		// resumeErr is the error a resume start fails with.
		resumeErr error
		// seedStrand is the strand the seeded state names.
		seedStrand string
		// stopping seeds WatcherStopping and holds watch.lock for the whole run.
		stopping bool
		// stopArrives sets WatcherStopping in the persisted state once the start has loaded it.
		// It also fails the second withdraw, so the start saves its state twice.
		stopArrives bool
		// stopFirst runs the stop verb, then reports no strand, as after the removal.
		stopFirst bool
		// away makes the operator away from the orch, which the pointer the launch carries says.
		away bool
		// carried is the count of operator instructions the starter reports a launch carried over.
		carried int
		// roleCurrent renders the role files and records the session as launched after them,
		// so no role file is newer than the launch.
		roleCurrent bool
		// phase is the phase the seeded state holds;
		// empty seeds idle.
		phase orchengine.Phase
		// owed seeds a role reread an earlier launch handed and no turn end has settled.
		owed bool
		// wantWarning is the warning the start adds beside the starter's own.
		wantWarning string

		wantStarts    int
		wantResumeID  string
		wantSource    string
		wantSaved     string
		wantHint      string
		wantAbandoned string
		wantSessionID string
	}{
		{
			name: "a recorded id is resumed with the restart pointer, naming no unchanged role", strands: corpse, recorded: recordedTestSessionID, roleCurrent: true, warning: "registry unreadable",
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID,
		},
		{
			name: "no strand listed resumes the recorded id too, naming the role its render changed", recorded: recordedTestSessionID,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID,
		},
		{
			name: "a recorded id left partway through a clear cycle is resumed with the restart pointer naming the role", strands: corpse, recorded: recordedTestSessionID, roleCurrent: true, phase: orchengine.PhaseResuming,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID,
		},
		{
			name: "a recorded id whose last restart pointer went unread is resumed with the restart pointer naming the role", strands: corpse, recorded: recordedTestSessionID, roleCurrent: true, owed: true,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID,
		},
		{
			name:    "a stop leaves the id and the next start resumes it",
			strands: []reedengine.StrandStatus{{GUID: "g1", Name: "orch", Live: true}}, recorded: recordedTestSessionID, seedStrand: "g1", stopFirst: true,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID,
		},
		{
			name: "a session with no transcript here launches fresh from the last note with the carry-over, names the id it gave up and says so", recorded: "old-id", note: true, resumeErr: noTranscriptErr, carried: 2,
			wantStarts: 2, wantResumeID: "old-id", wantSource: orchengine.SourceLastHandoff, wantSaved: "minted-id", wantAbandoned: "old-id",
			wantWarning: freshLaunchNote(abandonedFor("old-id", noTranscriptErr), 2),
		},
		{
			name: "a session with no transcript here and no note launches the start stencil", recorded: "old-id", resumeErr: noTranscriptErr,
			wantStarts: 2, wantResumeID: "old-id", wantSource: orchengine.SourceFresh, wantSaved: "minted-id", wantAbandoned: "old-id",
			wantWarning: freshLaunchNote(abandonedFor("old-id", noTranscriptErr), 0),
		},
		{
			name: "a session of a tent whose orch now starts outside one launches fresh from the last note", recorded: "old-id", note: true, resumeErr: needsTentErr,
			wantStarts: 2, wantResumeID: "old-id", wantSource: orchengine.SourceLastHandoff, wantSaved: "minted-id", wantAbandoned: "old-id",
			wantWarning: freshLaunchNote(abandonedFor("old-id", needsTentErr), 0),
		},
		{
			name: "a start stencil says the operator is away", recorded: "old-id", resumeErr: noTranscriptErr, away: true,
			wantStarts: 2, wantResumeID: "old-id", wantSource: orchengine.SourceFresh, wantSaved: "minted-id", wantAbandoned: "old-id",
			wantWarning: freshLaunchNote(abandonedFor("old-id", noTranscriptErr), 0),
		},
		{
			name: "a restart pointer says the operator is away", strands: corpse, recorded: recordedTestSessionID, away: true,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID,
		},
		{
			name: "a stopping watcher carries its hint with the resume", recorded: recordedTestSessionID, stopping: true,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID, wantHint: stoppingWatcherHint,
		},
		{
			name: "a signal to stop that reaches the watcher during the launch stays recorded", recorded: recordedTestSessionID, stopArrives: true,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, c.strands...)
			h.starter.warning = c.warning
			h.starter.resumeErr = c.resumeErr
			h.starter.carried = c.carried
			h.starter.runDir = "/runs/launched"
			h.cli.cfg.PermissionMode = "bypass"
			h.cli.paths.Away.Path, h.cli.paths.CreelName = filepath.Join(t.TempDir(), "away.json"), "ly:orch"
			wantOperator := "The operator is present."
			if c.away {
				wantOperator = "The operator is away since 2026-01-02 03:04 +00:00."
				if _, _, err := h.cli.paths.Away.Set("ly:orch", slackengine.AwayOn, time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)); err != nil {
					t.Fatal(err)
				}
			}
			seed := orchengine.State{Phase: orchengine.PhaseIdle, Strand: c.seedStrand, LastHandoff: "/keep/me.md", SessionID: c.recorded, RunDir: "/runs/recorded", WatcherStopping: c.stopping}
			if c.note {
				seed.LastHandoff = filepath.Join(t.TempDir(), "handoff.md")
				if err := os.WriteFile(seed.LastHandoff, []byte("h"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if c.phase != "" {
				seed.Phase = c.phase
			}
			if c.roleCurrent {
				if err := orchengine.RenderRoleFile(h.cli.paths); err != nil {
					t.Fatal(err)
				}
				seed.LaunchedAt = time.Now()
			}
			seed.RoleRereadOwed, seed.RoleRereadOnLaunch = c.owed, c.owed
			saveSeedState(t, h, seed)
			if c.stopping {
				l, err := lock.AcquireWriteLock(h.cli.paths.WatchLockPath)
				if err != nil {
					t.Fatal(err)
				}
				defer l.Release()
			}
			if c.stopFirst {
				if code, env := runVerb(t, h.cli.stopCmd()); code != 0 {
					t.Fatalf("stop exit = %d; env = %v", code, env)
				}
				h.strands.strands = nil
			}
			if c.stopArrives {
				h.creel.withdrawErrs = []error{nil, errors.New("creel is down")}
				h.creel.onCall = func() {
					h.creel.onCall = nil
					st := h.state(t)
					st.WatcherStopping = true
					saveSeedState(t, h, st)
				}
			}

			code, env := h.run(t)
			if code != 0 || env["prompt_source"] != c.wantSource || env["action"] != actionRelaunched {
				t.Fatalf("exit = %d; env = %v", code, env)
			}
			for key, want := range map[string]string{"hint": c.wantHint, "session_id": c.wantSessionID, "abandoned_session": c.wantAbandoned} {
				got, has := env[key].(string)
				if got != want || has != (want != "") {
					t.Errorf("report %s = %q (present %v); want %q", key, got, has, want)
				}
			}
			if warning, want := warningText(env), joinFailures(c.warning, c.wantWarning); warning != want {
				t.Errorf("warnings = %q; want %q", warning, want)
			}
			if len(h.starter.specs) != c.wantStarts || h.spawns != 1 {
				t.Fatalf("starts = %d, spawns = %d; want %d and 1", len(h.starter.specs), h.spawns, c.wantStarts)
			}
			first := h.starter.specs[0]
			if first.ResumeSessionID != c.wantResumeID || first.PermissionMode != "bypass" || !first.ForkSubagents {
				t.Errorf("first spec = %+v; want resume id %q, bypass and ForkSubagents", first, c.wantResumeID)
			}
			wantResumeRunDir := ""
			if c.wantResumeID != "" {
				wantResumeRunDir = "/runs/recorded"
			}
			if first.ResumeRunDir != wantResumeRunDir {
				t.Errorf("first spec ResumeRunDir = %q; want %q", first.ResumeRunDir, wantResumeRunDir)
			}
			launched := h.starter.specs[len(h.starter.specs)-1]
			// Every fresh launch's pointer names the role;
			// a resume's does when the role may not be current.
			wantReread := c.wantSource != orchengine.SourceResume || !c.roleCurrent || c.phase != "" || c.owed
			if names := strings.Contains(launched.Prompt, h.cli.paths.RolePath); names != wantReread {
				t.Errorf("prompt = %q names the role file %v; want it named only when a role file is newer than the launch, the phase is inside a cycle or a reread is owed", launched.Prompt, names)
			}
			if resumed := c.wantSource == orchengine.SourceResume; launched.SkipSkillLoadTurn != resumed || (launched.ResumeSessionID != "") != resumed {
				t.Errorf("spec = %+v; want a resume id and no skill-load turn exactly when the launch resumes", launched)
			}
			if c.wantSource == orchengine.SourceLastHandoff && !strings.Contains(launched.Prompt, seed.LastHandoff) {
				t.Errorf("prompt = %q; want it to name the note %s", launched.Prompt, seed.LastHandoff)
			}
			if strings.Count(launched.Prompt, wantOperator) != 1 {
				t.Errorf("prompt = %q; want it to say once %q", launched.Prompt, wantOperator)
			}
			if strings.Contains(launched.Prompt, "Autonomy is") {
				t.Errorf("prompt = %q; want it to carry no autonomy line", launched.Prompt)
			}
			wantNote := "/keep/me.md"
			if c.note {
				wantNote = seed.LastHandoff
			}
			if st := h.state(t); st.Strand != "new-guid" || st.SessionID != c.wantSaved || st.RunDir != "/runs/launched" || st.LastHandoff != wantNote {
				t.Errorf("state = %+v; want LastHandoff %q kept, strand new-guid, session id %q and run dir /runs/launched", st, wantNote, c.wantSaved)
			}
			if st, want := h.state(t), c.stopping || c.stopArrives; st.WatcherStopping != want || (st.FreshLaunchFailure != "") != c.stopArrives {
				t.Errorf("WatcherStopping = %v, FreshLaunchFailure = %q; want %v and a failure only after a failed withdraw", st.WatcherStopping, st.FreshLaunchFailure, want)
			}
			if st := h.state(t); st.RoleRereadOwed != wantReread || st.RoleRereadOnLaunch != wantReread {
				t.Errorf("RoleRereadOwed = %v, RoleRereadOnLaunch = %v; want both %v, owed until the launched session answers a pointer naming the role", st.RoleRereadOwed, st.RoleRereadOnLaunch, wantReread)
			}
		})
	}
}

// noTranscriptErr is a resume refusal for a session this machine holds no transcript of.
var noTranscriptErr = fmt.Errorf("shuttle: resume check: claudeengine: no transcript for that session: %w", shuttleengine.ErrNoTranscript)

// needsTentErr is a resume refusal for a session that began in a tent.
var needsTentErr = fmt.Errorf("shuttle: resume check: %w", shuttleengine.ErrResumeNeedsTent)

func TestStart_ResumeOverALiveHolder(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	held := &shuttleengine.SessionHeldError{SessionID: recordedTestSessionID, PID: 4242, TranscriptCopied: true, Err: errors.New("claudeengine: session held by live process 4242")}
	tests := []struct {
		name       string
		resumeErrs []error
		registered bool
		// registeredErr is the error the read of who registered the holder fails with.
		registeredErr error
		endErr        error
		wantCode      int
		wantAsked     []int
		wantEnds      int
		wantStarts    int
		wantError     []string
	}{
		{name: "ThisWorktreesOwnEarlierOrchIsEndedAndTheSameSessionResumed", resumeErrs: []error{held, nil}, registered: true, wantAsked: []int{4242}, wantEnds: 1, wantStarts: 2},
		{name: "AHolderLymDidNotRegisterRefusesNamingItsPIDAndLaunchesNothingFresh", resumeErrs: []error{held}, wantCode: 1, wantAsked: []int{4242}, wantStarts: 1, wantError: []string{"live process 4242", "lym beam start"}},
		{name: "AFailedEndOfTheOwnHolderRefusesAndLaunchesNothingFresh", resumeErrs: []error{held}, registered: true, endErr: errors.New("signal refused"), wantCode: 1, wantAsked: []int{4242}, wantEnds: 1, wantStarts: 1, wantError: []string{"signal refused", "lym beam start"}},
		{name: "AResumeThatFailsForAnotherCauseLaunchesNothingFresh", resumeErrs: []error{errors.New("pane never came up")}, wantCode: 1, wantStarts: 1, wantError: []string{"pane never came up", "lym beam start"}},
		{name: "AFailedReadOfWhoRegisteredTheHolderRefusesAndLaunchesNothingFresh", resumeErrs: []error{held}, registeredErr: errors.New("process table unreadable"), wantCode: 1, wantAsked: []int{4242}, wantStarts: 1, wantError: []string{"process table unreadable", "lym beam start"}},
		{name: "AResumeThatFailsAfterTheOwnHolderWasEndedLaunchesNothingFresh", resumeErrs: []error{held, held}, registered: true, wantCode: 1, wantAsked: []int{4242}, wantEnds: 1, wantStarts: 2, wantError: []string{"session held by live process 4242", "lym beam start"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t)
			h.starter.resumeErrs = tt.resumeErrs
			var asked []int
			h.cli.orchRegistered = func(pid int) (bool, error) {
				asked = append(asked, pid)
				return tt.registered, tt.registeredErr
			}
			ends := 0
			h.cli.endOrch = func() ([]runproc.Ended, error) {
				ends++
				return nil, tt.endErr
			}
			saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, SessionID: recordedTestSessionID})

			code, env := h.run(t)

			if code != tt.wantCode {
				t.Fatalf("exit = %d; env = %v; want exit %d", code, env, tt.wantCode)
			}
			msg, _ := env["error"].(string)
			for _, want := range tt.wantError {
				if !strings.Contains(msg, want) {
					t.Errorf("error = %q; want it to name %q", msg, want)
				}
			}
			if !slices.Equal(asked, tt.wantAsked) || ends != tt.wantEnds {
				t.Errorf("registration asked for %v and ends = %d; want %v and %d", asked, ends, tt.wantAsked, tt.wantEnds)
			}
			if len(h.starter.specs) != tt.wantStarts {
				t.Fatalf("starts = %d; want %d", len(h.starter.specs), tt.wantStarts)
			}
			for i, spec := range h.starter.specs {
				if spec.ResumeSessionID != recordedTestSessionID {
					t.Errorf("started spec resumes %q; want every start to resume %q and none to launch fresh", spec.ResumeSessionID, recordedTestSessionID)
				}
				if wantCopied := i > 0; spec.TranscriptCopied != wantCopied {
					t.Errorf("start %d carries TranscriptCopied = %v; want %v, the held error's copy fact for a retry and none for the first start", i, spec.TranscriptCopied, wantCopied)
				}
			}
			if tt.wantCode != 0 {
				return
			}
			if env["session_id"] != recordedTestSessionID || env["prompt_source"] != orchengine.SourceResume {
				t.Errorf("report = %v; want the session %s resumed", env, recordedTestSessionID)
			}
			if st := h.state(t); st.SessionID != recordedTestSessionID {
				t.Errorf("state session id = %q; want %q kept", st.SessionID, recordedTestSessionID)
			}
		})
	}
}

func TestStart_RegistersTheLaunchedOrchProcess(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name           string
		holderPID      int
		holderErr      error
		registerErr    error
		wantRegistered []int
		wantWarning    string
	}{
		{name: "TheProviderProcessIsRegistered", holderPID: 777, wantRegistered: []int{777}},
		{name: "NoProviderProcessFoundWarns", wantWarning: "is not registered as this worktree's orch (the provider names no live process holding it)"},
		{name: "AHolderReadFailureIsNamedInTheWarning", holderErr: errors.New("process table unreadable"), wantWarning: "is not registered as this worktree's orch (process table unreadable)"},
		{name: "AFailedRegistrationWarns", holderPID: 777, registerErr: errors.New("disk full"), wantRegistered: []int{777}, wantWarning: "process 777 is not registered as this worktree's orch (disk full)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t)
			h.starter.holderPID = tt.holderPID
			h.starter.holderErr = tt.holderErr
			var registered []int
			h.cli.registerOrch = func(pid int) error {
				registered = append(registered, pid)
				return tt.registerErr
			}

			code, env := h.run(t)

			if code != 0 {
				t.Fatalf("exit = %d; env = %v", code, env)
			}
			if !slices.Equal(registered, tt.wantRegistered) {
				t.Errorf("registered = %v; want %v", registered, tt.wantRegistered)
			}
			warning := warningText(env)
			if (warning == "") != (tt.wantWarning == "") || !strings.Contains(warning, tt.wantWarning) {
				t.Errorf("warnings = %q; want %q", warning, tt.wantWarning)
			}
		})
	}
}
