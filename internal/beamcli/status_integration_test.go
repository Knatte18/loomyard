// status_integration_test.go runs "lym beam status" over a hubforge hub with one local beam.

package beamcli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/beamcli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStatus_PrintsThePrimesDobbyAndEachLocalBeams(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyRegistered(t, beamcli.BeamHub)
	boardkit.InstallReplay(t)

	const runSlug = "run-x"
	if err := shedrun.WriteSeed(h.Location, runSlug, shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("shedrun.WriteSeed = %v; want nil", err)
	}
	runStatus, err := json.Marshal(shedengine.Status{State: shedengine.StateRunning, CurrentProducer: "Plan"})
	if err != nil {
		t.Fatalf("Marshal(status) = %v; want nil", err)
	}
	statusFile := shedrun.StatusFile(h.Location, runSlug)
	if err := os.MkdirAll(filepath.Dir(statusFile), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) = %v; want nil", filepath.Dir(statusFile), err)
	}
	if err := os.WriteFile(statusFile, runStatus, 0o644); err != nil {
		t.Fatalf("WriteFile(%s) = %v; want nil", statusFile, err)
	}

	beamLocation, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("b"))
	if err != nil {
		t.Fatalf("ResolveWorktree(b) = %v; want nil", err)
	}
	beamOrch := orchcli.PrimePaths(beamLocation)
	if err := orchengine.SaveState(beamOrch, orchengine.State{Phase: orchengine.PhaseIdle, SessionID: "session-b"}); err != nil {
		t.Fatalf("SaveState(b) = %v; want nil", err)
	}
	watch, acquired, err := lock.TryAcquireWriteLock(beamOrch.WatchLockPath)
	if err != nil || !acquired {
		t.Fatalf("TryAcquireWriteLock(%s) = %v, %v; want it held", beamOrch.WatchLockPath, acquired, err)
	}
	t.Cleanup(func() { _ = watch.Release() })

	var out bytes.Buffer
	clihelp.ExecuteIn(beamcli.Command(), h.PairCodeWorktree("b"), &out, []string{"status"})

	env := envelope.Decode(t, out.String())
	if !env.OK {
		t.Fatalf("lym beam status = %s; want ok", out.String())
	}
	var result struct {
		Dobbies []struct {
			Worktree string `json:"worktree"`
			View     struct {
				Alive bool `json:"alive"`
			} `json:"view"`
			Lines []string `json:"lines"`
			Orch  struct {
				Live        bool   `json:"live"`
				WatcherLive bool   `json:"watcher_live"`
				SessionID   string `json:"session_id"`
			} `json:"orch"`
		} `json:"dobbies"`
	}
	encoded, err := json.Marshal(env.Raw["result"])
	if err != nil {
		t.Fatalf("Marshal(result) = %v; want nil", err)
	}
	if err := json.Unmarshal(encoded, &result); err != nil {
		t.Fatalf("Unmarshal(result) = %v; want nil", err)
	}

	type entry struct {
		Worktree string
		Alive    bool
		Header   string
		// Runs is the run lines after the header, with their column gaps collapsed.
		Runs []string
		// OrchLive, WatcherLive and Session are the entry's orch view.
		OrchLive    bool
		WatcherLive bool
		Session     string
	}
	var got []entry
	for _, dobby := range result.Dobbies {
		header := ""
		var runs []string
		if len(dobby.Lines) > 0 {
			header = dobby.Lines[0]
			for _, line := range dobby.Lines[1:] {
				runs = append(runs, strings.Join(strings.Fields(line), " "))
			}
		}
		got = append(got, entry{dobby.Worktree, dobby.View.Alive, header, runs, dobby.Orch.Live, dobby.Orch.WatcherLive, dobby.Orch.SessionID})
	}
	want := []entry{
		{"prime", false, "dobby prime: not running; way forward: lym beam start", []string{"run-x running Plan 0m no pass yet"}, false, false, ""},
		{"b", false, "dobby b: not running; way forward: lym beam start", []string{"no runs driven"}, false, true, "session-b"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("lym beam status dobbies mismatch (-want +got):\n%s", diff)
	}

	// A hub with no check record shows no section and the call creates no adopt directory.
	scratch := fabriclayout.AdoptScratchDir(h.Path)
	if _, held := env.Raw["result"].(map[string]any)["adopt_checks"]; held {
		t.Errorf("lym beam status = %s; want no adopt_checks with no record", out.String())
	}
	if _, held := env.Raw["result"].(map[string]any)["adopt"]; held {
		t.Errorf("lym beam status = %s; want no adopt section with no record", out.String())
	}
	if _, err := os.Stat(scratch); !os.IsNotExist(err) {
		t.Errorf("Stat(%s) = %v; want the adopt scratch directory still absent", scratch, err)
	}

	// A green record shows as one adopt_checks item naming its subject and log.
	subjectDir := filepath.Join(scratch, "b")
	if err := os.MkdirAll(subjectDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) = %v; want nil", subjectDir, err)
	}
	record := `{"subject": "b", "pid": 1, "gate": "adopt", "state": "green", "start": "2026-10-27T12:00:00Z", "ended_at": "2026-10-27T12:05:00Z", "tiers": [{"tier": 0, "outcome": "green"}]}`
	if err := os.WriteFile(filepath.Join(subjectDir, "check.json"), []byte(record), 0o644); err != nil {
		t.Fatalf("WriteFile(check.json) = %v; want nil", err)
	}
	out.Reset()
	clihelp.ExecuteIn(beamcli.Command(), h.PairCodeWorktree("b"), &out, []string{"status"})
	checks, _ := envelope.Decode(t, out.String()).Raw["result"].(map[string]any)["adopt_checks"].([]any)
	if len(checks) != 1 {
		t.Fatalf("lym beam status = %s; want one adopt_checks item", out.String())
	}
	check, _ := checks[0].(map[string]any)
	if check["subject"] != "b" || check["state"] != "green" || check["suite_log"] != filepath.Join(subjectDir, "suite.log") {
		t.Errorf("lym beam status = %s; want adopt_checks item b green naming %s", out.String(), filepath.Join(subjectDir, "suite.log"))
	}

	// A hold this machine wrote shows as the one adopt section, beside the unchanged check item.
	here, err := boardengine.EnsureIdentity()
	if err != nil {
		t.Fatalf("EnsureIdentity() = %v; want nil", err)
	}
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	// A hold leaves out a subject its board lacks.
	if _, err := boardengine.New(cfg).UpsertTask(map[string]any{"slug": "b", "kind": "project", "title": "b", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("seed the board entry b: %v", err)
	}
	adopt := boardengine.AdoptRequest{Machine: here.Name, Identity: here, Slugs: []string{"b"}, Now: time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)}
	if _, err := boardengine.WriteAdopt(h.BoardDir(), adopt); err != nil {
		t.Fatalf("WriteAdopt() = %v; want nil", err)
	}
	out.Reset()
	clihelp.ExecuteIn(beamcli.Command(), h.PairCodeWorktree("b"), &out, []string{"status"})
	body, _ := envelope.Decode(t, out.String()).Raw["result"].(map[string]any)
	section, _ := body["adopt"].(map[string]any)
	if subjects, _ := section["subjects"].([]any); section["kind"] != boardengine.HoldKindAdopt || section["machine"] != here.Name || len(subjects) != 1 || subjects[0] != "b" {
		t.Errorf("lym beam status = %s; want one adopt section of kind adopt by %s over b", out.String(), here.Name)
	}
	if checks, _ := body["adopt_checks"].([]any); len(checks) != 1 {
		t.Errorf("lym beam status = %s; want the check item beside the adopt section", out.String())
	}

	// A board that does not decode fails the verb, naming the decode failure, in place of showing a section.
	if err := os.WriteFile(filepath.Join(h.BoardDir(), "board.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatalf("WriteFile(board.json) = %v; want nil", err)
	}
	out.Reset()
	clihelp.ExecuteIn(beamcli.Command(), h.PairCodeWorktree("b"), &out, []string{"status"})
	if failed := envelope.Decode(t, out.String()); failed.OK || !strings.Contains(out.String(), "decode failed") {
		t.Errorf("lym beam status = %s; want a failure naming the board's decode failure", out.String())
	}
}
