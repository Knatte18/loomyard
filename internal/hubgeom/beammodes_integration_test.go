// beammodes_integration_test.go drives BeamModes over one real hub:
// the worktree each setting is read from, the beam's parent branch and its recorded pull request.

package hubgeom_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/desktophook"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// writeBeamFile writes document as the beam.yaml under dir, replacing any file there.
func writeBeamFile(t *testing.T, dir, document string) {
	t.Helper()
	writeFile(t, configengine.ConfigFile(dir, "beam"), document)
}

// listBeamOnBoard writes the board under boardDir with beam as its one entry, an open beam project.
// A beam the board lists reads every per-task setting from its worktree's own files.
func listBeamOnBoard(t *testing.T, boardDir, beam string) {
	t.Helper()
	writeFile(t, filepath.Join(boardDir, "board.json"),
		`{"version":1,"entries":[{"id":0,"slug":"`+beam+`","title":"Beam","kind":"project","labels":["bug"],"beam":true}]}`)
}

// emptyAccountRegistry points HOME and XDG_STATE_HOME at empty directories, so the machine registers no Claude account.
// It sets process-global environment, so a test calling it is not parallel.
func emptyAccountRegistry(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
}

// writeFile writes document at path, creating its directory and replacing any file there.
func writeFile(t *testing.T, path, document string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(document), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// writeMachineFile writes document as this machine's override of the hub-wide module spec names, for the hub of l.
func writeMachineFile(t *testing.T, l *lymcwd.Location, spec configengine.Spec, document string) {
	t.Helper()
	path, applies := configengine.LayerFile(fabricengine.ConfigDirs(l), spec, configengine.LayerMachine)
	if !applies {
		t.Fatalf("LayerFile(%s, machine) does not apply; want the machine file", spec.Name)
	}
	writeFile(t, path, document)
}

// TestBeamModes runs the board reader's cases as ordered steps over one hub copy and its beam pair.
// The steps share the copy, so a file an earlier step set stays in place until a later step rewrites it.
// A failed step ends the flow.
// It sets HOME and XDG_STATE_HOME and captures the process-global logger, so it does not run in parallel.
func TestBeamModes(t *testing.T) {
	tiergate.Require(t, 1)
	emptyAccountRegistry(t)

	h := hubforge.CopyRegistered(t, geometryHub)
	l := h.Location
	const beam = templateBeam
	beamLocation, err := lymcwd.Resolve(fabricengine.WorktreePath(l, beam))
	if err != nil {
		t.Fatalf("lymcwd.Resolve(beam pair): %v", err)
	}

	if !t.Run("every value reads from the worktree whose own files set it", func(t *testing.T) {
		requireBeamModesOfEverySource(t, h, beamLocation)
	}) {
		return
	}
	if !t.Run("an account reaching an absent beam is not read", func(t *testing.T) {
		requireAccountOfAbsentBeamUnread(t, h, beamLocation)
	}) {
		return
	}
	if !t.Run("a refused hub cap is not read", func(t *testing.T) {
		writeBeamFile(t, h.BoardDir(), "hub_max_runs: -1\n")
		got, err := hubgeom.BeamModes(h.BoardDir(), nil)
		if err != nil {
			t.Fatalf("BeamModes() error = %v; want nil", err)
		}
		unread := boardengine.SettingValue{Unread: true}
		if got.Hub.MaxRuns != unread || got.Root.MaxRuns != unread {
			t.Errorf("BeamModes() hub and root max runs = %+v, %+v; want both unread", got.Hub.MaxRuns, got.Root.MaxRuns)
		}
	}) {
		return
	}
	// This step breaks the beam's landing record, which the first step updates, so it runs last.
	t.Run("a failed read costs its own value", func(t *testing.T) {
		requireFailedReadsCostTheirOwnValue(t, h, beamLocation)
	})
}

// requireBeamModesOfEverySource pins what the board's reader answers for the root and a beam the board lists.
// Each value comes with the worktree whose own files set it: root for the prime, empty for the template.
// The Bolt checkout's beam.yaml is the prime's own file.
// Its per-task keys are the root's, and they reach each beam that sets none.
// The prime's worktree beam.yaml is never read.
// A window placement of "" takes this machine's desktop placement, set by the machine.
// beam.max_runs reads through the worktree's own stack, never its parent's.
// The beam also gets its parent branch from its origin record and its pull request from its landing record.
// It also pins the settings the hub holds once:
// its gate slots, with this machine's override, its beam.hub_max_runs and its default run profiles.
// A beam named with no worktree on this machine is left out.
// A farm the hub enables reads as the root's beam.gate_host, with no trace of this machine's listener address.
func requireBeamModesOfEverySource(t *testing.T, h *hubforge.Hub, beamLocation *lymcwd.Location) {
	t.Helper()
	l := h.Location
	beam := beamLocation.WorktreeName
	listBeamOnBoard(t, h.BoardDir(), beam)
	writeBeamFile(t, h.BoardDir(), "autonomy: off\npull_request: \"off\"\ntriage_cadence: immediate\nwindow_placement: same\nmax_runs: 5\nhub_max_runs: 6\ngate_host: farm-first\n")
	writeBeamFile(t, l.AnchorPath(), "autonomy: off\npull_request: \"review\"\ntriage_cadence: off\nwindow_placement: next\nmax_runs: 9\n")
	writeBeamFile(t, beamLocation.AnchorPath(), "autonomy: on\npull_request: \"trail\"\nwindow_placement: \"\"\nmax_runs: 2\nhub_max_runs: 1\n")
	writeMachineFile(t, l, desktophook.ConfigSpec(), "window_placement: next\n")
	enableFarm := []yamlengine.KV{{Key: gateslot.FarmEnabledKey, Value: "true"}}
	if _, err := configengine.Set(fabricengine.ConfigDirs(l), gateslot.ConfigSpec(), configengine.LayerDefault, enableFarm); err != nil {
		t.Fatalf("enable the farm: %v", err)
	}
	writeMachineFile(t, l, gateslot.ConfigSpec(), "slots: 4\nfarm:\n  listen: 0.0.0.0:45027\n")
	writeFile(t, configengine.ConfigFile(h.BoardDir(), runprofile.ModuleName),
		"lean:\n  darn:\n    loom: {code: {max_bounces: 1}}\ndefaults:\n  darn: lean\n")
	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machinename.Name() = %v; want nil", err)
	}
	const pullRequestURL = "https://github.com/example/repo/pull/12"
	setPullRequest := func(rec *pawlengine.LandingRecord) error {
		rec.PullRequest = &pawlengine.LandingPullRequest{Number: 12, URL: pullRequestURL}
		return nil
	}
	if err := pawlengine.UpdateLanding(loomengine.BeamLandingPath(beamLocation), loomengine.BeamLandingLockPath(beamLocation), beam, setPullRequest); err != nil {
		t.Fatalf("UpdateLanding(%q): %v", beam, err)
	}
	primeBranch := strings.TrimSpace(gitkit.Git(t, l.WorktreePath(), "branch", "--show-current"))

	got, err := hubgeom.BeamModes(h.BoardDir(), []string{beam, "bm-elsewhere"})
	if err != nil {
		t.Fatalf("BeamModes() error = %v; want nil", err)
	}
	want := boardengine.BeamModes{
		Machine: machine,
		Root: boardengine.BeamMode{
			Autonomy:        boardengine.SettingValue{Value: "off", SetBy: boardengine.RootSubject},
			TriageCadence:   boardengine.SettingValue{Value: "immediate", SetBy: boardengine.RootSubject},
			TriageTypes:     boardengine.SettingValue{Value: "bug"},
			PullRequest:     boardengine.SettingValue{Value: "off", SetBy: boardengine.RootSubject},
			WindowPlacement: boardengine.SettingValue{Value: "same", SetBy: boardengine.RootSubject},
			MaxRuns:         boardengine.SettingValue{Value: "5", SetBy: boardengine.RootSubject},
			Account:         boardengine.SettingValue{Value: "auto"},
			TaskAccount:     boardengine.SettingValue{Value: "auto"},
		},
		Beams: map[string]boardengine.BeamMode{beam: {
			Autonomy:          boardengine.SettingValue{Value: "on", SetBy: beam},
			TriageCadence:     boardengine.SettingValue{Value: "immediate", SetBy: boardengine.RootSubject},
			TriageTypes:       boardengine.SettingValue{Value: "bug"},
			PullRequest:       boardengine.SettingValue{Value: "trail", SetBy: beam},
			WindowPlacement:   boardengine.SettingValue{Value: "next", SetBy: boardengine.MachineSubject},
			MaxRuns:           boardengine.SettingValue{Value: "2", SetBy: beam},
			Account:           boardengine.SettingValue{Value: "auto"},
			TaskAccount:       boardengine.SettingValue{Value: "auto"},
			ParentBranch:      primeBranch,
			PullRequestNumber: 12,
			PullRequestURL:    pullRequestURL,
		}},
		Hub: boardengine.HubSettings{
			GateSlots:         boardengine.SettingValue{Value: "4"},
			MaxRuns:           boardengine.SettingValue{Value: "6"},
			DefaultProfiles:   map[string]string{"darn": "lean"},
			Farm:              boardengine.SettingValue{Value: "farm-first", SetBy: boardengine.RootSubject},
			IntakeIntervalMin: boardengine.SettingValue{Value: "60"},
			TriageWaitH:       boardengine.SettingValue{Value: "24"},
		},
		Accounts:  map[string]boardengine.ListedAccount{},
		RootCells: stopclass.Reading{Level: stopclass.LevelOff, Read: true, Overrides: map[stopclass.Cell]stopclass.Override{}},
		TableKeys: hubgeom.AutonomyTableKeys(),
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("BeamModes() mismatch (-want +got):\n%s", diff)
	}
}

// requireAccountOfAbsentBeamUnread pins a beam under a beam whose worktree is not on this machine.
// Its account is marked unread with an info line and no failed-read warning, and its other settings still read.
func requireAccountOfAbsentBeamUnread(t *testing.T, h *hubforge.Hub, beamLocation *lymcwd.Location) {
	t.Helper()
	beam := beamLocation.WorktreeName
	writeBeamFile(t, beamLocation.AnchorPath(), "autonomy: on\n")
	writeFile(t, filepath.Join(h.BoardDir(), "board.json"), `{"version":1,"entries":[`+
		`{"id":0,"slug":"far-beam","title":"Far","kind":"project","labels":["bug"],"beam":true},`+
		`{"id":1,"slug":"`+beam+`","title":"Beam","kind":"project","labels":["bug"],"beam":true,"project":"far-beam"}]}`)
	boardkit.InstallReplay(t)
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	if _, err := boardengine.New(cfg).UpsertTask(map[string]any{"slug": beam, "end_pull_request": true}); err != nil {
		t.Fatalf("mark %s for an end pull request: %v", beam, err)
	}
	logs := logcapture.CaptureVerbose(t)

	got, err := hubgeom.BeamModes(h.BoardDir(), []string{beam})
	if err != nil {
		t.Fatalf("BeamModes() error = %v; want nil", err)
	}
	mode := got.Beams[beam]
	if want := (boardengine.SettingValue{Unread: true}); mode.Account != want {
		t.Errorf("BeamModes() account = %+v; want %+v", mode.Account, want)
	}
	if want := (boardengine.SettingValue{Value: "on", SetBy: beam}); mode.Autonomy != want {
		t.Errorf("BeamModes() autonomy = %+v; want %+v", mode.Autonomy, want)
	}
	if want := (boardengine.SettingValue{Value: "review", SetBy: beam}); mode.PullRequest != want {
		t.Errorf("BeamModes() pull request of a beam marked for an end pull request = %+v; want %+v", mode.PullRequest, want)
	}
	if !strings.Contains(logs.String(), "the account reaches a beam not on this machine") || strings.Contains(logs.String(), "a beam setting did not read") {
		t.Errorf("log lacks the absent-beam line, or warns of a failed read:\n%s", logs.String())
	}
}

// requireFailedReadsCostTheirOwnValue breaks several of the board reader's sources on one hub.
// Each marks unread, or leaves empty, only what it feeds, and the beam the board lists stays among the beams.
// The beam's autonomy value is refused by its beam.yaml, which also fails that worktree's own beam.max_runs read.
func requireFailedReadsCostTheirOwnValue(t *testing.T, h *hubforge.Hub, beamLocation *lymcwd.Location) {
	t.Helper()
	l := h.Location
	beam := beamLocation.WorktreeName
	listBeamOnBoard(t, h.BoardDir(), beam)
	writeBeamFile(t, h.BoardDir(), "autonomy: off\npull_request: \"off\"\nwindow_placement: same\nmax_runs: 5\n")
	writeBeamFile(t, l.AnchorPath(), "autonomy: off\npull_request: \"review\"\nwindow_placement: next\nmax_runs: 9\n")
	writeBeamFile(t, beamLocation.AnchorPath(), "autonomy: bogus\npull_request: \"trail\"\nwindow_placement: \"\"\n")
	writeMachineFile(t, l, desktophook.ConfigSpec(), "window_placement: bogus\n")
	writeMachineFile(t, l, gateslot.ConfigSpec(), "slots: 0\n")
	writeFile(t, configengine.ConfigFile(h.BoardDir(), runprofile.ModuleName), "defaults: [\n")
	writeFile(t, loomengine.BeamLandingPath(beamLocation), "{")
	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machinename.Name() = %v; want nil", err)
	}
	primeBranch := strings.TrimSpace(gitkit.Git(t, l.WorktreePath(), "branch", "--show-current"))

	got, err := hubgeom.BeamModes(h.BoardDir(), []string{beam})
	if err != nil {
		t.Fatalf("BeamModes() error = %v; want nil", err)
	}
	unread := boardengine.SettingValue{Unread: true}
	want := boardengine.BeamModes{
		Machine: machine,
		Root: boardengine.BeamMode{
			Autonomy:        boardengine.SettingValue{Value: "off", SetBy: boardengine.RootSubject},
			TriageCadence:   boardengine.SettingValue{Value: "batch"},
			TriageTypes:     boardengine.SettingValue{Value: "bug"},
			PullRequest:     boardengine.SettingValue{Value: "off", SetBy: boardengine.RootSubject},
			WindowPlacement: boardengine.SettingValue{Value: "same", SetBy: boardengine.RootSubject},
			MaxRuns:         boardengine.SettingValue{Value: "5", SetBy: boardengine.RootSubject},
			Account:         boardengine.SettingValue{Value: "auto"},
			TaskAccount:     boardengine.SettingValue{Value: "auto"},
		},
		Beams: map[string]boardengine.BeamMode{beam: {
			Autonomy:        unread,
			TriageCadence:   boardengine.SettingValue{Value: "batch"},
			TriageTypes:     boardengine.SettingValue{Value: "bug"},
			PullRequest:     boardengine.SettingValue{Value: "trail", SetBy: beam},
			WindowPlacement: unread,
			MaxRuns:         unread,
			Account:         boardengine.SettingValue{Value: "auto"},
			TaskAccount:     boardengine.SettingValue{Value: "auto"},
			ParentBranch:    primeBranch,
		}},
		Hub: boardengine.HubSettings{
			GateSlots:             unread,
			Farm:                  unread,
			MaxRuns:               boardengine.SettingValue{Value: "8"},
			IntakeIntervalMin:     boardengine.SettingValue{Value: "60"},
			TriageWaitH:           boardengine.SettingValue{Value: "24"},
			DefaultProfilesUnread: true,
		},
		Accounts:  map[string]boardengine.ListedAccount{},
		RootCells: stopclass.Reading{Level: stopclass.LevelOff, Read: true, Overrides: map[stopclass.Cell]stopclass.Override{}},
		TableKeys: hubgeom.AutonomyTableKeys(),
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("BeamModes() mismatch (-want +got):\n%s", diff)
	}
}
