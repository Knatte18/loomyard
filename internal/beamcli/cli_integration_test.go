// cli_integration_test.go runs "lym beam" verbs over fixture hubs.
// It reaches each verb's own refusal from the worktree the verb is run in.

package beamcli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamcli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCLI_EachVerbReachesItsOwnRefusal(t *testing.T) {
	// Not parallel: the dev build rows stamp the process's build channel.
	tiergate.Require(t, 1)

	h := hubforge.CopyRegistered(t, beamcli.BeamHub)
	boardkit.InstallReplay(t)
	hubforge.AddPairWith(t, h, "task-in-b", fabricengine.AddOptions{SkipPush: true, Parent: "b"})
	hubforge.AddPair(t, h, "task-in-root")
	gitkit.Git(t, h.PrimeWorktree(), "push", "origin", "HEAD:refs/heads/remote-only")
	outside := t.TempDir()

	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	board := boardengine.New(cfg)
	for _, entry := range []map[string]any{
		{"slug": "b", "kind": "project", "title": "b", "labels": []string{"bug"}},
		{"slug": "t", "kind": "task", "project": "b", "title": "t", "labels": []string{"bug"}},
	} {
		if _, err := board.UpsertTask(entry); err != nil {
			t.Fatalf("seed board entry %v: %v", entry["slug"], err)
		}
	}
	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machine name: %v", err)
	}
	if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: machine, Slugs: []string{"b"}, Beam: true}); err != nil {
		t.Fatalf("flag b as a beam: %v", err)
	}

	taskHub := hubforge.CopyRegistered(t, beamcli.TaskHub)
	loose := filepath.Join(taskHub.Path, "loose")
	if err := os.MkdirAll(loose, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) = %v; want nil", loose, err)
	}

	startWroteNothing := func(t *testing.T, _ string) {
		for _, worktree := range []string{h.PrimeWorktree(), h.PairCodeWorktree("b"), h.PairCodeWorktree("task-in-b"), h.PairCodeWorktree("task-in-root")} {
			orchDir := filepath.Join(worktree, ".lym", "orch")
			if _, err := os.Stat(orchDir); !os.IsNotExist(err) {
				t.Errorf("Stat(%s) = %v; want no orch state written", orchDir, err)
			}
		}
		stamp := hubreconcile.Geometry{BoardDir: h.BoardDir()}.StampPath()
		if _, err := os.Stat(stamp); !os.IsNotExist(err) {
			t.Errorf("Stat(%s) = %v; want the hub left unreconciled", stamp, err)
		}
	}
	landReachedTheVerb := func(t *testing.T, out string) {
		if strings.Contains(out, "neither the prime nor a beam") {
			t.Errorf("land of b from a task pair = %q; want the verb's own refusal, not the prime-or-beam refusal", out)
		}
	}
	dobbyWroteNothing := func(root string) func(*testing.T, string) {
		return func(t *testing.T, _ string) {
			owners, err := runproc.Owners(fabriclayout.RunProcDir(taskHub.Path))
			if err != nil || len(owners) != 0 {
				t.Errorf("runproc.Owners() = %v, %v; want no record written", owners, err)
			}
			// A refusal appends to the log only where a beam directory exists, and creates neither.
			beamDir := filepath.Join(root, ".lym", "beam")
			for _, path := range []string{beamDir, filepath.Join(beamDir, dobbyengine.LockFileName), filepath.Join(beamDir, dobbyengine.LogFileName)} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Errorf("Stat(%s) = %v; want it absent", path, err)
				}
			}
		}
	}
	unmarkedPair := taskHub.PairCodeWorktree("task1")
	formerPath := func(hub *hubforge.Hub) string {
		return filepath.Join(filepath.Dir(hub.Path), "gone", filepath.Base(hub.Path))
	}
	// movedByHand makes the git links of hub's Bolt checkout and of the given pairs name a folder that is gone.
	movedByHand := func(hub *hubforge.Hub, pairs ...string) func(*testing.T) {
		return func(t *testing.T) {
			for _, checkout := range append([]string{hub.BoardDir()}, pairs...) {
				link := filepath.Join(checkout, ".git")
				standing, err := os.ReadFile(link)
				if err != nil {
					t.Fatalf("read %s: %v", link, err)
				}
				moved := strings.ReplaceAll(string(standing), filepath.ToSlash(hub.Path), filepath.ToSlash(formerPath(hub)))
				if err := os.WriteFile(link, []byte(moved), 0o644); err != nil {
					t.Fatalf("write %s: %v", link, err)
				}
				t.Cleanup(func() {
					if err := os.WriteFile(link, standing, 0o644); err != nil {
						t.Errorf("restore %s: %v", link, err)
					}
				})
			}
		}
	}

	// The start and stop rows come first: they assert a hub no verb has reconciled.
	tests := []struct {
		name string
		// channel is the build channel the verb runs under; empty is the test binary's own.
		channel string
		// prepare, when set, runs before the verb and undoes its change when the row ends.
		prepare func(t *testing.T)
		cwd     string
		args    []string
		want    []string
		check   func(t *testing.T, out string)
	}{
		{
			name:    "StartFromADevBuildInAHubThatIsNotItsSandbox",
			channel: buildinfo.ChannelDev,
			cwd:     h.PrimeWorktree(),
			args:    []string{"start", "--all"},
			want:    []string{"lym beam start: this lym is a dev build", "run the installed lym", "creel.sandbox_hubs"},
			check:   startWroteNothing,
		},
		{
			name:    "StartGoalFromADevBuildInAHubThatIsNotItsSandbox",
			channel: buildinfo.ChannelDev,
			cwd:     h.PrimeWorktree(),
			args:    []string{"start-goal", "b"},
			want:    []string{"lym beam start-goal: this lym is a dev build", "run the installed lym", "creel.sandbox_hubs"},
			check:   startWroteNothing,
		},
		{
			name:  "StartInATaskPairOfABeamNamesTheBeamAndItsPath",
			cwd:   h.PairCodeWorktree("task-in-b"),
			args:  []string{"start"},
			want:  []string{"task-in-b is a task pair", "belongs to b", h.PairCodeWorktree("b"), "lym beam start"},
			check: startWroteNothing,
		},
		{
			name:  "StartInATaskPairOfTheRootNamesRootAndThePrime",
			cwd:   h.PairCodeWorktree("task-in-root"),
			args:  []string{"start"},
			want:  []string{"task-in-root is a task pair", "belongs to root", h.PrimeWorktree(), "lym beam start"},
			check: startWroteNothing,
		},
		{
			name:  "StartOfANamedTaskPairNamesItsBeam",
			cwd:   h.PrimeWorktree(),
			args:  []string{"start", "task-in-b"},
			want:  []string{"task-in-b is a task pair", "belongs to b", h.PairCodeWorktree("b")},
			check: startWroteNothing,
		},
		{
			name:  "StartOfAnUnknownSlugNamesBeamCreateInItsParent",
			cwd:   h.PrimeWorktree(),
			args:  []string{"start", "ghost"},
			want:  []string{"ghost has no pair on this machine", "lym beam create ghost", "parent worktree"},
			check: startWroteNothing,
		},
		{
			name:  "StartOfAnUnknownSlugOnOriginNamesAdopt",
			cwd:   h.PrimeWorktree(),
			args:  []string{"start", "remote-only"},
			want:  []string{"remote-only has no pair on this machine", "lym adopt remote-only"},
			check: startWroteNothing,
		},
		{
			name:  "StartOfASlugWithAllNamesBothWaysForward",
			cwd:   h.PrimeWorktree(),
			args:  []string{"start", "b", "--all"},
			want:  []string{"exclusive", "drop the slug", "drop --all"},
			check: startWroteNothing,
		},
		{
			name:  "StopOfASlugWithAllNamesBothWaysForward",
			cwd:   h.PrimeWorktree(),
			args:  []string{"stop", "b", "--all"},
			want:  []string{"lym beam stop: a slug and --all are exclusive; way forward: drop the slug to stop the whole hub on this machine, or drop --all to stop b alone"},
			check: startWroteNothing,
		},
		{
			name: "StopOfABeamThatIsBeingStoppedStartsNoSecondStop",
			prepare: func(t *testing.T) {
				orchDir := filepath.Join(h.PairCodeWorktree("b"), ".lym", "orch")
				if err := os.MkdirAll(orchDir, 0o755); err != nil {
					t.Fatal(err)
				}
				held, err := lock.AcquireWriteLock(filepath.Join(orchDir, "stop.lock"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					_ = held.Release()
					if err := os.RemoveAll(orchDir); err != nil {
						t.Error(err)
					}
				})
			},
			cwd:  h.PrimeWorktree(),
			args: []string{"stop", "b"},
			want: []string{"lym beam stop: a stop of b is already under way"},
		},
		{
			name:  "StartOutsideAHubNamesWhereToRun",
			cwd:   outside,
			args:  []string{"start"},
			want:  []string{"not a git repository", "prime worktree or from a beam"},
			check: startWroteNothing,
		},
		{
			name:    "StartInAHubMovedByHandNamesTheMoveThatMendsIt",
			prepare: movedByHand(h),
			cwd:     h.PrimeWorktree(),
			args:    []string{"start"},
			want:    []string{"lym beam start: ", "`lym hub move " + formerPath(h) + " " + filepath.Dir(h.Path) + "`"},
			check:   startWroteNothing,
		},
		{
			name:    "StartFromAPairOfAHubMovedByHandNamesTheMoveThatMendsIt",
			prepare: movedByHand(h, h.PairCodeWorktree("b")),
			cwd:     h.PairCodeWorktree("b"),
			args:    []string{"start"},
			want:    []string{"lym beam start: ", "`lym hub move " + formerPath(h) + " " + filepath.Dir(h.Path) + "`"},
			check:   startWroteNothing,
		},
		{
			name:    "StartGoalInAHubMovedByHandNamesTheMoveThatMendsIt",
			prepare: movedByHand(h),
			cwd:     h.PrimeWorktree(),
			args:    []string{"start-goal", "b"},
			want:    []string{"lym beam start-goal: ", "`lym hub move " + formerPath(h) + " " + filepath.Dir(h.Path) + "`"},
			check:   startWroteNothing,
		},
		{
			name: "CreateFromABeamReachesTheVerbsOwnRefusal",
			cwd:  h.PairCodeWorktree("b"),
			args: []string{"create", "t"},
			want: []string{"is a task"},
		},
		{
			name: "StartGoalFromABeamReachesTheVerbsOwnRefusal",
			cwd:  h.PairCodeWorktree("b"),
			args: []string{"start-goal", "t"},
			want: []string{"lym beam start-goal", "is a task"},
		},
		{
			name: "CreateFromThePrimeNamesTheParentWorktree",
			cwd:  h.PrimeWorktree(),
			args: []string{"create", "t"},
			want: []string{"is created from its parent's worktree"},
		},
		{
			name:  "LandFromATaskPairReachesTheVerbsOwnRefusal",
			cwd:   h.PairCodeWorktree("task-in-b"),
			args:  []string{"land", "b"},
			want:  []string{"has no pawl run"},
			check: landReachedTheVerb,
		},
		{
			name:  "DobbyOfADirectoryThatIsNoWorktree",
			cwd:   taskHub.Path,
			args:  []string{"dobby", loose},
			want:  []string{"lym beam start"},
			check: dobbyWroteNothing(loose),
		},
		{
			name:  "DobbyOfATaskPairWithNoBeamMark",
			cwd:   taskHub.Path,
			args:  []string{"dobby", unmarkedPair},
			want:  []string{"lym beam start"},
			check: dobbyWroteNothing(unmarkedPair),
		},
		{
			name:    "DobbyInAHubMovedByHandNamesTheMoveThatMendsIt",
			prepare: movedByHand(taskHub),
			cwd:     taskHub.Path,
			args:    []string{"dobby", taskHub.PrimeWorktree()},
			want:    []string{"lym beam dobby: ", "`lym hub move " + formerPath(taskHub) + " " + filepath.Dir(taskHub.Path) + "`"},
			check:   dobbyWroteNothing(taskHub.PrimeWorktree()),
		},
	}
	for _, tt := range tests {
		// The rows share their hubs, so they run in sequence.
		t.Run(tt.name, func(t *testing.T) {
			if tt.channel != "" {
				channel := buildinfo.Channel
				t.Cleanup(func() { buildinfo.Channel = channel })
				buildinfo.Channel = tt.channel
			}
			if tt.prepare != nil {
				tt.prepare(t)
			}
			var out bytes.Buffer
			exit := clihelp.ExecuteIn(beamcli.Command(), tt.cwd, &out, tt.args)

			if exit == 0 {
				t.Errorf("lym beam %v exit = 0; want non-zero", tt.args)
			}
			for _, fragment := range tt.want {
				envelope.RequireErr(t, out.String(), fragment)
			}
			if tt.check != nil {
				tt.check(t, out.String())
			}
		})
	}
}
