// beamhub_integration_test.go drives the adopt verb and the hold check's hub-filled seams over one hub with a beam.
// A missed assignment in the seams' wiring fails there, and the fake-seam rows cannot see it.

package adoptcli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBeamHubFlow(t *testing.T) {
	// Not parallel: the first step stamps the process's build channel.
	tiergate.Require(t, 1)
	boardkit.InstallReplay(t)

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{Beam: true})
	hubforge.AddPairWith(t, h, "p", fabricengine.AddOptions{})
	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machine name: %v", err)
	}

	// The steps run in order, none in parallel:
	// each builds on the board entries, owners and holds the steps before it left,
	// so a failed step ends the flow.
	if !t.Run("AnAdoptFromABeamRefusesASlugOffTheBoardAndOneFromATaskPairNamesThePrime", func(t *testing.T) {
		// A dev build refuses a hub that is not its sandbox before any of the verb's own refusals, and writes nothing.
		channel := buildinfo.Channel
		t.Cleanup(func() { buildinfo.Channel = channel })
		buildinfo.Channel = buildinfo.ChannelDev
		state := func() string {
			return gitkit.RevParse(t, h.BoardDir(), "HEAD") + gitkit.GitStatusPorcelain(t, h.BoardDir())
		}
		before := state()

		for _, args := range [][]string{{"root"}, {"--here"}, {"check", "root"}} {
			var out bytes.Buffer
			clihelp.ExecuteIn(Command(), h.PrimeWorktree(), &out, args)

			for _, want := range []string{"this lym is a dev build", "run the installed lym", "creel.sandbox_hubs"} {
				envelope.RequireErr(t, out.String(), want)
			}
		}
		if after := state(); after != before {
			t.Errorf("board head and changes after a dev build's adopt = %q; want %q", after, before)
		}
		buildinfo.Channel = channel

		primeName, err := fabricengine.PrimeName(h.Location)
		if err != nil {
			t.Fatalf("prime name: %v", err)
		}
		run := func(cwd string) string {
			var out bytes.Buffer
			clihelp.ExecuteIn(Command(), cwd, &out, []string{"ghost"})
			return out.String()
		}

		envelope.RequireErr(t, run(h.PairCodeWorktree("b")), "is not on the board")
		envelope.RequireErr(t, run(h.PairCodeWorktree("p")), `"`+primeName+`"`)
	}) {
		return
	}

	if !t.Run("TheHoldCheckSeamsOfASubjectOwnedElsewhereNameTheRerun", func(t *testing.T) {
		const (
			rerun          = "lym adopt b root"
			beyondAnyLimit = 1000
		)
		board, err := boardengine.OpenHub(h.Path)
		if err != nil {
			t.Fatalf("open the hub's board: %v", err)
		}
		if _, err := board.UpsertTask(map[string]any{"slug": "b", "title": "b", "kind": "project", "labels": []string{"bug"}}); err != nil {
			t.Fatalf("seed the beam project: %v", err)
		}
		if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: "otherbox", Slugs: []string{"b"}, Beam: true}); err != nil {
			t.Fatalf("record another machine as the beam's owner: %v", err)
		}
		deps, err := hubHoldCheckDeps(h.Location, nil, false)
		if err != nil {
			t.Fatalf("hubHoldCheckDeps: %v", err)
		}

		record, ran, err := deps.Check(context.Background(), "b", rerun)
		if ran || err == nil || !strings.Contains(err.Error(), "owned by otherbox") || !strings.Contains(err.Error(), "run "+rerun) {
			t.Errorf("Check() = %+v, ran %v, error %v; want it not to run, with the owned-elsewhere line naming %q", record, ran, err, rerun)
		}
		if _, err := os.Stat(filepath.Join(subjectDir(h.Path, "b"), checkRecordName)); !os.IsNotExist(err) {
			t.Errorf("Stat(check.json) error = %v; want no record written, so no gate ran", err)
		}

		task, lines, lost := deps.Fix("root", beyondAnyLimit, failedRecord(), rerun)
		if task != "" || lost != nil {
			t.Errorf("Fix() task = %q, lost = %v; want no task filed and no refusal", task, lost)
		}
		if len(lines) != 1 || !strings.HasPrefix(lines[0], fixLimitLineOpening) || !strings.Contains(lines[0], "run "+rerun) {
			t.Errorf("Fix() lines = %q; want the limit line naming %q", lines, rerun)
		}
	}) {
		return
	}

	if !t.Run("HereAdoptsTheSubjectOfItsWorktree", func(t *testing.T) {
		if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: machine, Slugs: []string{"b"}, Beam: true, Takeover: true}); err != nil {
			t.Fatalf("record this machine as the beam's owner: %v", err)
		}

		tests := []struct {
			name        string
			cwd         string
			wantSubject string
		}{
			{"FromThePrimeTheSubjectIsRoot", h.PrimeWorktree(), boardengine.RootSubject},
			{"FromABeamTheSubjectIsTheBeam", h.PairCodeWorktree("b"), "b"},
		}
		for _, tt := range tests {
			var out bytes.Buffer
			exit := clihelp.ExecuteIn(Command(), tt.cwd, &out, []string{"--here"})
			got := envelope.RequireOK(t, out.String())
			if exit != 0 || got.Raw["outcome"] != "owned_here" || got.Raw["subject"] != tt.wantSubject {
				t.Errorf("%s: lym adopt --here = exit %d, envelope %+v; want exit 0, outcome owned_here and subject %q", tt.name, exit, got, tt.wantSubject)
			}
			if owners, err := boardengine.ReadOwners(h.BoardDir()); err != nil || len(owners.Holds) != 0 {
				t.Errorf("%s: the hub's holds = %+v, %v; want none written", tt.name, owners.Holds, err)
			}
		}
	}) {
		return
	}

	if !t.Run("ACheckFromABeamExitsZeroWhileOneRuns", func(t *testing.T) {
		scratch := filepath.Join(fabriclayout.AdoptScratchDir(h.Path), "root")
		if err := os.MkdirAll(scratch, 0o755); err != nil {
			t.Fatal(err)
		}
		held, err := lock.AcquireWriteLock(filepath.Join(scratch, "check.lock"))
		if err != nil {
			t.Fatalf("hold the check lock: %v", err)
		}
		t.Cleanup(func() { _ = held.Release() })
		here, err := machinename.ReadIdentity()
		if err != nil {
			t.Fatalf("read this machine's identity: %v", err)
		}
		hold := boardengine.Hold{Kind: boardengine.HoldKindAdopt, Machine: here.Name, At: time.Now(), Subjects: []boardengine.HoldSubject{{Subject: boardengine.RootSubject}}}
		if _, err := boardengine.WriteHold(h.BoardDir(), hold); err != nil {
			t.Fatalf("plant this machine's hold over root: %v", err)
		}

		var out bytes.Buffer
		exit := clihelp.ExecuteIn(Command(), h.PairCodeWorktree("b"), &out, []string{"check", "root"})

		got := envelope.RequireOK(t, out.String())
		if exit != 0 || got.Raw["already_running"] != true {
			t.Errorf("lym adopt check root from a beam = exit %d, envelope %+v; want exit 0 and already_running true", exit, got)
		}
		if _, err := os.Stat(filepath.Join(scratch, "check.json")); !os.IsNotExist(err) {
			t.Errorf("Stat(check.json) error = %v; want no record written", err)
		}
	}) {
		return
	}

	t.Run("DropBoltHoldLeavesNoBoltHoldEntry", func(t *testing.T) {
		geometry, err := hubgeom.PauseGeometry(h.Location)
		if err != nil {
			t.Fatalf("PauseGeometry: %v", err)
		}
		now := time.Now()
		entry := func(scope, caller string) pauserecord.Entry {
			return pauserecord.Entry{Scope: scope, PausedAt: now, GraceEnd: now, Caller: caller, Sessions: []pauserecord.Session{}, Machine: "boxA"}
		}
		if _, err := pauserecord.Update(geometry.RecordPath, now, func(record *pauserecord.Record) error {
			record.Live = append(record.Live, entry("a", pauserecord.BoltHoldCaller), entry("b", pauserecord.BoltHoldCaller), entry("c", "EXTERNAL"))
			return nil
		}); err != nil {
			t.Fatalf("plant the pause entries: %v", err)
		}
		deps, err := hubHoldCheckDeps(h.Location, nil, false)
		if err != nil {
			t.Fatalf("hubHoldCheckDeps: %v", err)
		}

		if err := deps.DropBoltHold(); err != nil {
			t.Fatalf("DropBoltHold() error = %v; want nil", err)
		}

		record, err := pauserecord.Read(geometry.RecordPath)
		if err != nil {
			t.Fatalf("read the pause record: %v", err)
		}
		if len(record.Live) != 1 || record.Live[0].Scope != "c" || record.Live[0].Caller != "EXTERNAL" {
			t.Errorf("live entries = %+v; want the operator's entry of c alone", record.Live)
		}
	})
}
