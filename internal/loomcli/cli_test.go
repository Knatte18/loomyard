// cli_test.go covers the cobra seam: the loom command tree, the run, pause and status refusals and specFor's Spec.
// Those refusals are driven directly against a hand-populated receiver.
// They bypass wire, since none of them needs a wired hub.

package loomcli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/frictionengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// TestCommand asserts the loom command tree.
// The loom pre-run arms no slug group: the circling, decision, peers and parent-review groups and their verbs.
// Loom has no review group.
// cmd/lym sets cobra.EnableTraverseRunHooks, so cobra calls that pre-run for a group verb too;
// over a non-git cwd an arm would write an error envelope and abort, so silence proves the skip.
// A bare "lym loom" succeeds outside a git repository, start carries --parent,
// and each generic verb takes zero or one positional run-id and refuses two.
//
//testtiming:keep pins run, step, status, pause and goto each accepting zero or one positional run-id and refusing two; its covering test builds the tree without asserting argument counts
func TestCommand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	parent := Command()
	for _, child := range parent.Commands() {
		if child.Name() == "review" {
			t.Fatal(`loom has a "review" child; want "lym loom review" to be no command`)
		}
	}
	for _, name := range []string{"circling", decisionGroup, peersGroup, parentReviewGroup} {
		group, _, err := parent.Find([]string{name})
		if err != nil || group.Name() != name {
			t.Fatalf("Find(%q) = %v, %v; want the %s group", name, group, err, name)
		}
		for _, cmd := range append([]*cobra.Command{group}, group.Commands()...) {
			ctx, _ := clihelp.NewExitContext(lymcwd.WithCwd(t.Context(), t.TempDir()))
			cmd.SetContext(ctx)
			var out bytes.Buffer
			cmd.SetOut(&out)
			if err := parent.PersistentPreRunE(cmd, []string{"some-slug"}); err != nil {
				t.Errorf("loom pre-run for %s %q = %v; want nil", name, cmd.Name(), err)
			}
			if out.Len() != 0 || clihelp.ShouldAbort(ctx) {
				t.Errorf("loom pre-run for %s %q wrote %q (abort %v); want it skipped", name, cmd.Name(), out.String(), clihelp.ShouldAbort(ctx))
			}
		}
	}

	// The pusher verb is skipped too: it exits with the resolve error of its flag, not the pre-run's arming refusal.
	var out bytes.Buffer
	missing := filepath.Join(t.TempDir(), "no-such-worktree")
	exitCode := clihelp.ExecuteIn(Command(), t.TempDir(), &out, []string{"pusher", "--worktree", missing})
	wayForward := "; way forward: run lym loom pusher --worktree with the path of an existing code worktree; the next commit, dobby tick or resume starts the pusher again"
	if exitCode != 1 || !strings.Contains(out.String(), wayForward) {
		t.Errorf("loom pusher --worktree <missing> = exit %d, output %q; want exit 1 and the resolve error ending in %q", exitCode, out.String(), wayForward)
	}

	// The group guard fires before any cwd resolution.
	dir := t.TempDir()
	if exitCode := clihelp.ExecuteIn(Command(), dir, &bytes.Buffer{}, nil); exitCode != 0 {
		t.Errorf("ExecuteIn(%q, nil) = %d; want 0", dir, exitCode)
	}

	if start, _, err := parent.Find([]string{"start"}); err != nil || start.Name() != "start" || start.Flags().Lookup("parent") == nil {
		t.Errorf(`Find("start") = %v, %v; want the start verb with a --parent flag`, start, err)
	}

	for _, name := range []string{"run", "step", "status", "pause", "goto"} {
		t.Run(name, func(t *testing.T) {
			cmd, _, err := parent.Find([]string{name})
			if err != nil {
				t.Fatalf("Find(%q) = %v; want nil", name, err)
			}
			if cmd.Args == nil {
				t.Fatalf("%s.Args = nil; want cobra.MaximumNArgs(1)", name)
			}
			if err := cmd.Args(cmd, nil); err != nil {
				t.Errorf("%s.Args(cmd, nil) = %v; want nil (zero positionals accepted)", name, err)
			}
			if err := cmd.Args(cmd, []string{"a-run-id"}); err != nil {
				t.Errorf("%s.Args(cmd, [%q]) = %v; want nil (one positional accepted)", name, "a-run-id", err)
			}
			if err := cmd.Args(cmd, []string{"a-run-id", "extra"}); err == nil {
				t.Errorf("%s.Args(cmd, [%q, %q]) = nil; want a refusal (two positionals)", name, "a-run-id", "extra")
			}
		})
	}
}

// TestNewLoomCLI_SetsInjectedSeams pins the fields newLoomCLI sets:
// Command does not expose the receiver it builds, and its other tests do not assert these fields.
//
//testtiming:keep pins newLoomCLI setting spawnWatchdog, midMerge, recordedParentBranch, parkWait and suppressWatchdogSpawn, fields the constructor's callers do not expose; its covering tests build the CLI without asserting them
func TestNewLoomCLI_SetsInjectedSeams(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	c := newLoomCLI()

	if c.spawnWatchdog == nil {
		t.Error("newLoomCLI().spawnWatchdog = nil; want reedengine.SpawnWatchdog")
	}
	if c.midMerge == nil {
		t.Error("newLoomCLI().midMerge = nil; want fabricengine.MidMerge")
	}
	if c.recordedParentBranch == nil {
		t.Error("newLoomCLI().recordedParentBranch = nil; want the origin-record reader")
	}
	// An unset seam turns every production park wait into an immediate refusal.
	if c.parkWait.cap == nil || c.parkWait.now == nil || c.parkWait.sleep == nil {
		t.Errorf("newLoomCLI().parkWait has an unset seam: cap %t, now %t, sleep %t; want all set",
			c.parkWait.cap != nil, c.parkWait.now != nil, c.parkWait.sleep != nil)
	}
	if c.suppressWatchdogSpawn != testing.Testing() {
		t.Errorf("newLoomCLI().suppressWatchdogSpawn = %v; want %v (testing.Testing())", c.suppressWatchdogSpawn, testing.Testing())
	}
}

// TestProductionFiles_LoomCLILiteralOnlyInFactory proves that only newLoomCLI builds a *loomCLI composite literal.
// It scans the package's non-test production files for the "&loomCLI{" token, which may appear only in cli.go.
// Every CLI must come from newLoomCLI, which sets the injected seams; no behavior test reaches that shape.
//
//testtiming:keep scans the package's production files for a loomCLI composite literal outside newLoomCLI's file, a source-shape guard no behavior test reaches
func TestProductionFiles_LoomCLILiteralOnlyInFactory(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	matches, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob *.go: %v", err)
	}

	const token = "&loomCLI{"
	const factoryFile = "cli.go"

	for _, path := range matches {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if strings.Contains(string(data), token) && filepath.Base(path) != factoryFile {
			t.Errorf("%s references %q outside %s; every *loomCLI must be built through newLoomCLI", path, token, factoryFile)
		}
	}
}

// loomVerbCommand returns the shedverbs command named verb, armed against c.specFor(verb) assigned onto c.spec.
// It fills the Spec with no resolution and no git spawn, so this untagged suite can run it.
func loomVerbCommand(c *loomCLI, verb string) *cobra.Command {
	spec := c.specFor(verb)
	c.spec = &spec
	for _, cmd := range shedverbs.Verbs(loomVerbTexts, c.spec) {
		if cmd.Name() == verb {
			return cmd
		}
	}
	panic("loomVerbCommand: no shedverbs command named " + verb)
}

// TestVerbRefusals covers the run verb's seed-missing pre-flight, the pause verb's absent-file and bare refusals,
// and the status verb's !found refusal.
// Each is driven directly against the leaf command shedverbs.Verbs returns for a hand-populated *loomCLI.
// They never go through the full PersistentPreRunE/wire path, which would spawn git in this untagged suite.
// c.shedPaths.StatusPath and StatusLockPath point at a temporary directory with no status.json unless a row seeds one,
// so each verb's refusal fires on exactly the precondition it owns.
func TestVerbRefusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name       string
		verb       string
		wantRemedy string
		// wantAlso, when set, is a second remedy the output must hold.
		wantAlso string
		// treeArgs, when set, runs these arguments through the loom tree as lym mounts it, not the one verb.
		treeArgs []string
		// runningAt, when set, seeds a running status at that row for the pair some-slug, which the refusal leaves unchanged.
		runningAt string
	}{
		{
			name:       "Approve_UnknownCommand",
			treeArgs:   []string{"approve"},
			wantRemedy: "unknown subcommand",
			wantAlso:   "approve",
		},
		{
			name:       "Reject_UnknownCommand",
			treeArgs:   []string{"reject"},
			wantRemedy: "unknown subcommand",
			wantAlso:   "reject",
		},
		{
			name:       "Run_SeedMissing",
			verb:       "run",
			wantRemedy: `lym loom start`,
			wantAlso:   `lym loom step`,
		},
		{
			name:       "Pause_AbsentFile",
			verb:       "pause",
			wantRemedy: `lym loom start`,
		},
		{
			name:       "Pause_BareNamesBothWaysForward",
			verb:       "pause",
			runningAt:  "Plan-Write",
			wantRemedy: `lym tender pause some-slug`,
			wantAlso:   `lym loom pause --after Plan-Write`,
		},
		{
			name:       "Status_NotFound",
			verb:       "status",
			wantRemedy: `lym loom start`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			c := &loomCLI{
				shedPaths: shedbuild.ShedPaths{
					StatusPath:     filepath.Join(dir, "status.json"),
					StatusLockPath: filepath.Join(dir, "status.json.lock"),
				},
			}
			var before []byte
			if tt.runningAt != "" {
				c.location = &lymcwd.Location{HubPath: dir, WorktreeName: "some-slug", AnchorRel: "."}
				writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{
					CurrentProducer: tt.runningAt,
					State:           shedengine.StateRunning,
					History:         []shedengine.HistoryEntry{},
				})
				var err error
				if before, err = os.ReadFile(c.shedPaths.StatusPath); err != nil {
					t.Fatal(err)
				}
			}

			var out bytes.Buffer
			var exitCode int
			if tt.treeArgs != nil {
				root := &cobra.Command{Use: "lym"}
				root.AddCommand(Command())
				exitCode = clihelp.Execute(root, &out, append([]string{"loom"}, tt.treeArgs...))
			} else {
				exitCode = clihelp.Execute(loomVerbCommand(c, tt.verb), &out, nil)
			}

			if exitCode != 1 {
				t.Errorf("%s: exit code = %d; want 1", tt.name, exitCode)
			}
			if !strings.Contains(out.String(), `"ok":false`) {
				t.Errorf("%s: output missing ok:false envelope; got: %q", tt.name, out.String())
			}
			if !strings.Contains(out.String(), tt.wantRemedy) {
				t.Errorf("%s: output missing remedy %q; got: %q", tt.name, tt.wantRemedy, out.String())
			}
			if tt.wantAlso != "" && !strings.Contains(out.String(), tt.wantAlso) {
				t.Errorf("%s: output missing remedy %q; got: %q", tt.name, tt.wantAlso, out.String())
			}
			if tt.runningAt != "" {
				if after, err := os.ReadFile(c.shedPaths.StatusPath); err != nil || !bytes.Equal(before, after) {
					t.Errorf("status file after a refused bare pause = %q, %v; want it unchanged: %q", after, err, before)
				}
			}
		})
	}
}

// TestSpecFor asserts the Spec specFor gives the generic verbs:
// the scratch, friction and steps directories, the run identity and routing, the loop, and the restep hold.
// It must tolerate a receiver with no location.
//
//testtiming:keep pins specFor's scratch directory from the location and run-id, the friction directory passed through, and a nil location giving no scratch directory; its covering tests run specFor without asserting those fields
func TestSpecFor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	loc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}

	t.Run("ScratchDirFromLocationAndRunID", func(t *testing.T) {
		c := &loomCLI{location: loc, runID: "self", caller: "orch"}
		spec := c.specFor("step")
		if got, want := spec.ScratchDir, shedrun.ScratchDir(loc, "self"); got != want {
			t.Errorf("specFor(step).ScratchDir = %q; want %q", got, want)
		}
		if spec.Caller != "orch" {
			t.Errorf("specFor(step).Caller = %q; want orch", spec.Caller)
		}
		if spec.GotoGuard == nil {
			t.Error("specFor(step).GotoGuard = nil; want the settled-review guard for a known location")
		}
	})

	tests := []struct {
		name string
		dir  string
	}{
		{"FrictionDirSet", filepath.Join(t.TempDir(), "friction")},
		{"FrictionDirEmpty", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &loomCLI{location: loc, runID: "self", frictionDir: tt.dir}
			if got := c.specFor("step").FrictionDir; got != tt.dir {
				t.Errorf("specFor(step).FrictionDir = %q; want %q", got, tt.dir)
			}
		})
	}

	t.Run("NilLocation", func(t *testing.T) {
		c := &loomCLI{runID: "self"}
		if got := c.specFor("step").ScratchDir; got != "" {
			t.Errorf("specFor(step).ScratchDir = %q; want empty for a nil location", got)
		}
	})

	t.Run("RunIdentityAndRoutingForSelf", func(t *testing.T) {
		self := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "wt", AnchorRel: "."}
		c := &loomCLI{location: self, runID: shedrun.SelfRunID, shedPaths: shedbuild.ShedPaths{MaxBounces: 3}}
		if err := c.loadRouting(); err != nil {
			t.Fatalf("loadRouting: %v", err)
		}

		spec := c.specFor("status")

		if spec.RunID != "wt" {
			t.Errorf("RunID = %q, want %q", spec.RunID, "wt")
		}
		if wantSteps := filepath.Join(self.AnchorPath(), ".lym", "shed", "wt", "steps"); spec.StepsDir != wantSteps {
			t.Errorf("StepsDir = %q, want %q", spec.StepsDir, wantSteps)
		}
		if spec.Routing.Entry != "Motif" || spec.Routing.MaxBounces != 3 {
			t.Errorf("Routing entry %q, max bounces %d; want Motif and 3", spec.Routing.Entry, spec.Routing.MaxBounces)
		}

		// With no Segments and no config file, the status path degrades to the template:
		// each review row carries its perch's template cap.
		var template loomengine.Config
		if err := yaml.Unmarshal([]byte(loomengine.ConfigTemplate()), &template); err != nil {
			t.Fatalf("unmarshal loom template: %v", err)
		}
		var motifTemplate loomengine.MotifConfig
		if err := yaml.Unmarshal([]byte(loomengine.MotifConfigTemplate()), &motifTemplate); err != nil {
			t.Fatalf("unmarshal motif template: %v", err)
		}
		template.Discussion = motifTemplate.Discussion
		reviewRows := 0
		for _, def := range spec.Routing.Producers {
			perch, isReview := loomSegmentPerches[def.Segment]
			if !isReview {
				continue
			}
			reviewRows++
			if want := template.Caps(perch).Soft; def.MaxBounces != want {
				t.Errorf("Routing row %q (segment %q) MaxBounces = %d; want %d from the loom template", def.Name, def.Segment, def.MaxBounces, want)
			}
		}
		if reviewRows == 0 {
			t.Error("Routing holds no review-segment row; want each perch's rows checked")
		}

		// The watchdog's pause seam reads the hub's record for the run's slug.
		gitdir := "gitdir: " + filepath.Join(self.HubPath, "store", ".git", "worktrees", "wt")
		if err := os.MkdirAll(self.WorktreePath(), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(self.WorktreePath(), ".git"), []byte(gitdir), 0o644); err != nil {
			t.Fatal(err)
		}
		geometry, err := hubgeom.PauseGeometry(self)
		if err != nil {
			t.Fatalf("PauseGeometry: %v", err)
		}
		pausedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		if _, err := pauserecord.Update(geometry.RecordPath, pausedAt, func(record *pauserecord.Record) error {
			record.Live = append(record.Live, pauserecord.Entry{Scope: "wt", PausedAt: pausedAt})
			return nil
		}); err != nil {
			t.Fatalf("write pause record: %v", err)
		}
		coverage, err := spec.Loop.Pause(pausedAt.Add(time.Hour))
		if err != nil || !coverage.Covered {
			t.Errorf("Loop.Pause covered/err = %v/%v; want the run covered by the live entry", coverage.Covered, err)
		}
	})

	t.Run("LoopArmedForALocatedReceiver", func(t *testing.T) {
		standInBinary := func() (string, error) { return "/stand-in/lym", nil }
		c := &loomCLI{location: loc, runID: "self", stepIdleTimeout: 7 * time.Minute, lymBinary: standInBinary}
		spec := c.specFor("step")
		loop := spec.Loop

		if loop.LockPath != shedrun.LoopLock(loc, "self") || loop.PIDPath != shedrun.LoopPIDFile(loc, "self") || loop.LogPath != shedrun.LoopLog(loc, "self") ||
			loop.EnvelopePath != shedrun.LoopEnvelope(loc, "self") || loop.JobName != shedrun.LoopJobName(loc, "self") {
			t.Errorf("loop paths = %+v; want shedrun's constructors over the run", loop)
		}
		if got, want := loop.Delivered("abc"), shedrun.LoopDelivered(loc, "self", "abc"); got != want {
			t.Errorf("loop.Delivered(abc) = %q; want %q", got, want)
		}
		traceCopy, stderr := loop.StopFiles("0123456789abcdef")
		if traceCopy != shedrun.StepTraceCopy(loc, "self", "0123456789abcdef") || stderr != shedrun.StepStderr(loc, "self", "0123456789abcdef") {
			t.Errorf("loop.StopFiles = %q, %q; want shedrun's step trace copy and stderr", traceCopy, stderr)
		}
		if files, err := loop.TraceFiles("0123456789abcdef"); err != nil || len(files) != 0 {
			t.Errorf("loop.TraceFiles of a trace group with no file = %v, %v; want none and no error", files, err)
		}
		if loop.Executable == "" || loop.Activity == nil || loop.IdleTimeout != 7*time.Minute || spec.Hooks.AfterInterrupt == nil {
			t.Errorf("loop executable %q, activity set %v, idle %s, interrupt hook set %v; want the binary, a reading, the receiver's window and the hook", loop.Executable, loop.Activity != nil, loop.IdleTimeout, spec.Hooks.AfterInterrupt != nil)
		}
		if loop.OnExit == nil || loop.OnWake == nil {
			t.Errorf("loop exit hook set %v, wake hook set %v; want both for the parent lock", loop.OnExit != nil, loop.OnWake != nil)
		}
	})

	t.Run("LoopHooksStopTheStepsShuttleRuns", func(t *testing.T) {
		var ties []shuttleengine.StepTie
		var orphanedDirs []string
		c := &loomCLI{location: loc, runID: "self", stopRuns: func(tie shuttleengine.StepTie) (shuttleengine.StepStopReport, error) {
			ties = append(ties, tie)
			return shuttleengine.StepStopReport{Stopped: []string{"a:1:plan"}}, nil
		}, stopOrphanedRuns: func(stepsDir string) (shuttleengine.StepStopReport, error) {
			orphanedDirs = append(orphanedDirs, stepsDir)
			return shuttleengine.StepStopReport{Stopped: []string{"a:1:review"}}, nil
		}}
		spec := c.specFor("step")
		if spec.Loop.OnWatchdogKill == nil || spec.Loop.OnStepOrphaned == nil || spec.Loop.ReconcileOrphanedSteps == nil {
			t.Fatalf("loop watchdog hook set %v, orphaned-step hook set %v, reconcile hook set %v; want all three", spec.Loop.OnWatchdogKill != nil, spec.Loop.OnStepOrphaned != nil, spec.Loop.ReconcileOrphanedSteps != nil)
		}

		note := spec.Loop.OnStepOrphaned("trace-7")
		reconcileNote := spec.Loop.ReconcileOrphanedSteps()

		wantTie := shuttleengine.StepTie{StepsDir: spec.StepsDir, TraceID: "trace-7"}
		if len(ties) != 1 || ties[0] != wantTie {
			t.Errorf("stop ties = %+v; want the one tie %+v", ties, wantTie)
		}
		if note != "stopped shuttle runs: a:1:plan" {
			t.Errorf("OnStepOrphaned note = %q; want the stopped runs named", note)
		}
		if len(orphanedDirs) != 1 || orphanedDirs[0] != spec.StepsDir {
			t.Errorf("orphaned stop steps directories = %v; want the one %s", orphanedDirs, spec.StepsDir)
		}
		if reconcileNote != "stopped shuttle runs: a:1:review" {
			t.Errorf("ReconcileOrphanedSteps note = %q; want the stopped runs named", reconcileNote)
		}
	})

	t.Run("LoopExecutableEmptyWhenTheLookupFails", func(t *testing.T) {
		c := &loomCLI{lymBinary: func() (string, error) { return "", errors.New("no executable") }}
		if got := c.loopExecutable(); got != "" {
			t.Errorf("loopExecutable() = %q; want empty when the lookup fails", got)
		}
	})

	t.Run("LoopExecutableEmptyUnderGoTestWithTheDefaultLookup", func(t *testing.T) {
		if got := (&loomCLI{}).loopExecutable(); got != "" {
			t.Errorf("loopExecutable() with the default lookup = %q; want empty, since the default refuses the test binary", got)
		}
	})

	t.Run("LoopLeftZeroForANilLocation", func(t *testing.T) {
		spec := (&loomCLI{runID: "self"}).specFor("step")
		if spec.Loop.EnvelopePath != "" || spec.Loop.Activity != nil || spec.Loop.OnExit != nil || spec.Loop.OnWake != nil || spec.Hooks.AfterInterrupt != nil {
			t.Errorf("loop envelope %q, activity set %v, lock hooks set %v, interrupt hook set %v; want all zero for a nil location", spec.Loop.EnvelopePath, spec.Loop.Activity != nil, spec.Loop.OnExit != nil || spec.Loop.OnWake != nil, spec.Hooks.AfterInterrupt != nil)
		}
	})

	t.Run("InterruptHookSkippedWithTier2Off", func(t *testing.T) {
		f := newHaltFixture(t)
		f.c.runID = "self"
		f.c.frictionDir = ""

		if got := f.c.specFor("step").Hooks.AfterInterrupt(t.Context(), "Plan-Write", "watchdog", "/logs/child.log"); got != frictionengine.StatusSkipped {
			t.Errorf("hook with no friction directory = %q; want %q", got, frictionengine.StatusSkipped)
		}
	})

	// The escalate-halt check is RestepHold for every loom recipe, and an empty recipe reads as tapestry.
	escalate := landingshed.EscalateStopPrefix + "the fixer needs a decision"
	restepHolds := []struct {
		recipe string
		reason string
		want   bool
	}{
		{shedrun.RecipeTapestry, escalate, true},
		{shedrun.RecipeTapestry, "a plain reason", false},
		{shedrun.RecipeDarn, escalate, true},
		{shedrun.RecipeDarn, "a plain reason", false},
		{shedrun.RecipePawl, escalate, true},
		{"", escalate, true},
	}
	for _, tt := range restepHolds {
		t.Run("RestepHold/"+tt.recipe+"/"+tt.reason, func(t *testing.T) {
			t.Parallel()
			spec := (&loomCLI{runID: shedrun.SelfRunID, recipe: tt.recipe}).specFor("status")
			if spec.RestepHold == nil {
				t.Fatal("specFor(status).RestepHold = nil; want the escalate-halt check")
			}
			if got := spec.RestepHold("Finalize", tt.reason); got != tt.want {
				t.Errorf("RestepHold(Finalize, %q) = %v; want %v", tt.reason, got, tt.want)
			}
		})
	}
}
