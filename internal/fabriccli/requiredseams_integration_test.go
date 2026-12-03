// requiredseams_integration_test.go checks the installed seam adapters against run records the real shed module writes.
// It also checks the refusal of a read whose seam is unset.

package fabriccli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestOriginCodeTip_ReadsTheMachineThroughTheInstalledCodec commits transitions whose status records name machines.
// The code tip read answers the machine and the code tip of the newest one.
func TestOriginCodeTip_ReadsTheMachineThroughTheInstalledCodec(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "codec-tip"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	added := hubforge.AddPair(t, h, slug)
	pair, err := lymcwd.NamedWorktree(h.Path, slug)
	if err != nil {
		t.Fatalf("NamedWorktree(%q): %v", slug, err)
	}
	if _, err := fabricengine.PushPairAnchored(pair, fabricengine.SyncOptions{}, fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded}); err != nil {
		t.Fatalf("PushPairAnchored(%q): %v", slug, err)
	}
	_, statusRel, err := shedrun.TreeRunFileRels(slug)
	if err != nil {
		t.Fatalf("TreeRunFileRels(%q): %v", slug, err)
	}
	held := gitkit.RevParse(t, h.PairCodeWorktree(slug), "HEAD")
	message := "transition\n\n" + fabriclayout.TransitionTrailerKey + ": " + slug + "\n" + fabriclayout.WarpSHATrailerKey + ": " + held

	for _, machine := range []string{"oslo", "bergen"} {
		record, err := json.Marshal(shedengine.Status{
			State:   shedengine.StateRunning,
			History: []shedengine.HistoryEntry{{Producer: "Code-Burler", Outcome: shedengine.Done, Machine: machine}},
		})
		if err != nil {
			t.Fatalf("marshal the status record: %v", err)
		}
		gitkit.CommitOnBare(t, h.RecordsBare, fabriclayout.RecordsBranchName(added.Branch), statusRel, string(record), message)
		gitkit.Git(t, h.PairRecordsSibling(slug), "fetch")

		got, err := fabricengine.OriginCodeTip(fabricengine.NewRepoHandles(), h.Location, slug)

		if err != nil {
			t.Fatalf("OriginCodeTip(%q) error = %v; want none", slug, err)
		}
		got.At = time.Time{}
		if want := (fabriclayout.CodeTipReading{Tip: held, Machine: machine}); got != want {
			t.Errorf("OriginCodeTip(%q) = %+v; want %+v", slug, got, want)
		}
	}
}

// TestInstallRequiredSeams is not parallel: it replaces the process's installed seams.
func TestInstallRequiredSeams(t *testing.T) {
	tiergate.Require(t, 1)

	const slug = "seams"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, slug)
	pair, err := lymcwd.NamedWorktree(h.Path, slug)
	if err != nil {
		t.Fatalf("NamedWorktree(%q): %v", slug, err)
	}
	records := h.PairRecordsSibling(slug)

	restorePaths := fabricengine.SetRunRecordPaths(nil)
	t.Cleanup(restorePaths)
	restoreCodec := fabricengine.SetStatusCodec(nil)
	t.Cleanup(restoreCodec)
	t.Cleanup(fabricengine.SetRunLocks(nil))

	wantRefusal := func(call string, err error, seam fabriccore.RequiredSeam) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), string(seam)) {
			t.Errorf("%s error = %v; want a refusal naming %s", call, err, seam)
		}
	}
	_, _, err = fabricengine.OriginRunStatus(fabricengine.NewRepoHandles(), h.Location, slug)
	wantRefusal("OriginRunStatus() with no paths", err, fabriccore.SeamRunRecordPaths)
	_, err = fabricengine.OriginCodeTip(fabricengine.NewRepoHandles(), h.Location, slug)
	wantRefusal("OriginCodeTip() with no paths", err, fabriccore.SeamRunRecordPaths)

	gitkit.CommitFile(t, records, "unpushed.txt", "unpushed\n", "unpushed")
	onOrigin := func() string {
		return gitkit.Git(t, records, "ls-remote", "origin", "refs/heads/"+gitkit.CurrentBranch(t, records))
	}
	before := onOrigin()
	_, err = fabricengine.CoalescePushRequest(fabriclayout.PushSpawn{WeftPath: records}, fabricengine.SyncOptions{}, fabriclayout.MachineNames{})
	wantRefusal("CoalescePushRequest() with no paths", err, fabriccore.SeamRunRecordPaths)
	_, err = fabricengine.PushPairAnchored(pair, fabricengine.SyncOptions{}, fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded})
	wantRefusal("PushPairAnchored() with no paths", err, fabriccore.SeamRunRecordPaths)
	if got := onOrigin(); got != before {
		t.Errorf("origin's records branch = %q; want it unchanged at %q", got, before)
	}
	restorePaths()
	_, err = fabricengine.OriginCodeTip(fabricengine.NewRepoHandles(), h.Location, slug)
	wantRefusal("OriginCodeTip() with no codec", err, fabriccore.SeamStatusCodec)

	fabriccli.InstallRequiredSeams()
	// Shed maps its reserved id to the worktree's own run directory, so no reconcile shows this part of the adapter.
	if isReserved := fabriccli.RunRecordPathsForTest().Reserved; !isReserved(shedrun.SelfRunID) || isReserved(slug) {
		t.Errorf("Reserved(%q), Reserved(%q) = %v, %v; want true, false", shedrun.SelfRunID, slug, isReserved(shedrun.SelfRunID), isReserved(slug))
	}

	// The prime's records are left one commit behind origin, and shed's prime lock is held.
	primeRecords := h.PrimeRecords()
	primeRecordsBranch := gitkit.CurrentBranch(t, primeRecords)
	gitkit.CommitFile(t, primeRecords, "ahead.txt", "ahead\n", "ahead")
	gitkit.MustRun(t, primeRecords, "git", "push", "origin", primeRecordsBranch)
	gitkit.MustRun(t, primeRecords, "git", "reset", "--keep", "HEAD~1")
	lockPath := shedrun.PrimeRunLock(h.Location)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", filepath.Dir(lockPath), err)
	}
	held, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireWriteLock(%s): %v", lockPath, err)
	}
	primeBefore := gitkit.RevParse(t, primeRecords, "HEAD")
	report, err := fabricengine.ReconcileOrigin(h.Location, fabriclayout.ReconcileScope{}, fabricengine.OriginSeams{}, fabricengine.ReconcileOptions{})
	if err != nil {
		t.Fatalf("ReconcileOrigin() error = %v; want nil", err)
	}
	if err := held.Release(); err != nil {
		t.Fatalf("release %s: %v", lockPath, err)
	}
	busy := slices.IndexFunc(report.Branches, func(b fabriclayout.BranchOutcome) bool {
		return b.Prime && b.Repo == fabriclayout.RepoRecords
	})
	if busy < 0 || report.Branches[busy].State != fabriclayout.BranchBusy || report.Branches[busy].BusyLock != "prime" {
		t.Errorf("ReconcileOrigin() branches = %+v; want the prime's records busy on the prime lock", report.Branches)
	}
	if got := gitkit.RevParse(t, primeRecords, "HEAD"); got != primeBefore {
		t.Errorf("prime records HEAD = %q; want %q, nothing moved", got, primeBefore)
	}

	statusPath := shedrun.StatusFile(pair, slug)
	_, statusRel, err := shedrun.TreeRunFileRels(slug)
	if err != nil {
		t.Fatalf("TreeRunFileRels(%q): %v", slug, err)
	}
	commitStatus := func(path, message string, status shedengine.Status) {
		t.Helper()
		err := state.UpdateJSON(path, shedrun.StatusLock(pair, slug), func(shedengine.Status, bool) (shedengine.Status, error) {
			return status, nil
		})
		if err != nil {
			t.Fatalf("UpdateJSON(%s): %v", path, err)
		}
		gitkit.MustRun(t, records, "git", "add", statusRel)
		gitkit.MustRun(t, records, "git", "commit", "-m", message)
		gitkit.MustRun(t, records, "git", "push", "origin", gitkit.CurrentBranch(t, records))
		gitkit.MustRun(t, records, "git", "fetch")
	}

	commitStatus(statusPath, "run status", shedengine.Status{State: shedengine.StatePaused})
	written, err := os.ReadFile(statusPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", statusPath, err)
	}
	got, found, err := fabricengine.OriginRunStatus(fabricengine.NewRepoHandles(), h.Location, slug)
	if err != nil || !found || string(got) != string(written) {
		t.Errorf("OriginRunStatus(%q) = %q, found %v, %v; want %q, true, nil", slug, got, found, err, written)
	}

	message := "transition\n\n" + fabriclayout.TransitionTrailerKey + ": " + slug + "\n" +
		fabriclayout.WarpSHATrailerKey + ": " + gitkit.RevParse(t, h.PairCodeWorktree(slug), "HEAD")
	commitStatus(filepath.Join(records, filepath.FromSlash(statusRel)), message, shedengine.Status{
		State: shedengine.StateRunning,
		History: []shedengine.HistoryEntry{
			{Producer: "first", Outcome: shedengine.Done, Machine: "oslo"},
			{Producer: "second", Outcome: shedengine.Done, Machine: "bergen"},
		},
	})
	tip, err := fabricengine.OriginCodeTip(fabricengine.NewRepoHandles(), h.Location, slug)
	if err != nil || tip.Machine != "bergen" {
		t.Errorf("OriginCodeTip(%q) machine = %q, %v; want %q, nil", slug, tip.Machine, err, "bergen")
	}

	if got, want := fabriccli.RunLocksForTest().StatusLock(pair, slug), shedrun.StatusLock(pair, slug); got != want {
		t.Errorf("StatusLock(%q) = %q; want %q, the lock the status write took", slug, got, want)
	}

	commitStatus(statusPath, "taken over", shedengine.Status{
		State:    shedengine.StatePaused,
		Takeover: &shedengine.Takeover{Machine: "oslo", Subject: "beam", At: "2026-11-17T10:00:00Z"},
	})
	takenOver, err := os.ReadFile(statusPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", statusPath, err)
	}
	wantEntry := fabriclayout.TakeoverEntry{Machine: "oslo", Subject: "beam", At: "2026-11-17T10:00:00Z"}
	entry, found, err := fabricengine.ReadUpstreamTakeover(pair, records, slug)
	if err != nil || !found || entry != wantEntry {
		t.Errorf("ReadUpstreamTakeover(%q) = %+v, found %v, %v; want %+v, true, nil", slug, entry, found, err, wantEntry)
	}

	decode := fabriccli.StatusCodecForTest().Takeover
	tests := []struct {
		name      string
		data      []byte
		want      fabriclayout.TakeoverEntry
		wantFound bool
		wantErr   bool
	}{
		{name: "Takeover", data: takenOver, want: fabriclayout.TakeoverEntry{Machine: "oslo", Subject: "beam", At: "2026-11-17T10:00:00Z"}, wantFound: true},
		{name: "NoTakeover", data: written},
		{name: "Unparseable", data: []byte("{not json"), wantErr: true},
	}
	for _, tt := range tests {
		entry, found, err := decode(tt.data)
		if entry != tt.want || found != tt.wantFound || (err != nil) != tt.wantErr {
			t.Errorf("%s: Takeover() = %+v, %v, %v; want %+v, %v, error %v", tt.name, entry, found, err, tt.want, tt.wantFound, tt.wantErr)
		}
	}

	paths := fabriccli.RunRecordPathsForTest()
	if got, want := paths.RunsRootRel(), shedrun.RunsRootRel(); got != want {
		t.Errorf("RunsRootRel() = %q; want %q", got, want)
	}
	if got, want := paths.RunDirRel(pair, slug), shedrun.RunDirRel(pair, slug); got != want {
		t.Errorf("RunDirRel(%q) = %q; want %q", slug, got, want)
	}
	if got := paths.SelfRunID; got != shedrun.SelfRunID {
		t.Errorf("SelfRunID = %q; want %q", got, shedrun.SelfRunID)
	}

	codec := fabriccli.StatusCodecForTest()
	writtenByShed := func(name string, status shedengine.Status) []byte {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		err := state.UpdateJSON(path, path+".lock", func(shedengine.Status, bool) (shedengine.Status, error) {
			return status, nil
		})
		if err != nil {
			t.Fatalf("UpdateJSON(%s): %v", path, err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", path, err)
		}
		return data
	}
	running := writtenByShed("running.json", shedengine.Status{
		CurrentProducer: "third",
		State:           shedengine.StateRunning,
		History: []shedengine.HistoryEntry{
			{Producer: "first", Outcome: shedengine.Done},
			{Producer: "second", Outcome: shedengine.Done},
		},
	})
	done := writtenByShed("done.json", shedengine.Status{State: shedengine.StateDone})
	for _, tt := range []struct {
		name string
		data []byte
		want bool
	}{{"Running", running, true}, {"Done", done, false}} {
		if got, err := codec.Unfinished(tt.data); err != nil || got != tt.want {
			t.Errorf("%s: Unfinished() = %v, %v; want %v, nil", tt.name, got, err, tt.want)
		}
	}
	wantRows := fabriclayout.RunStatusRows{CurrentProducer: "third", State: string(shedengine.StateRunning), HistoryProducers: []string{"first", "second"}}
	if got, err := codec.Rows(running); err != nil || !reflect.DeepEqual(got, wantRows) {
		t.Errorf("Rows() = %+v, %v; want %+v, nil", got, err, wantRows)
	}
	notJSON := []byte("{not json")
	if _, err := codec.Unfinished(notJSON); err == nil {
		t.Error("Unfinished() of bytes that are not JSON = nil error; want one")
	}
	if _, err := codec.Rows(notJSON); err == nil {
		t.Error("Rows() of bytes that are not JSON = nil error; want one")
	}
	untouched := filepath.Join(t.TempDir(), "status.json")
	if err := os.WriteFile(untouched, done, 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", untouched, err)
	}
	if parseErr, writeErr := codec.Rewind(notJSON, untouched, untouched+".lock"); parseErr == nil || writeErr != nil {
		t.Errorf("Rewind() of bytes that are not JSON = %v, %v; want a parse error alone", parseErr, writeErr)
	}
	if got, err := os.ReadFile(untouched); err != nil || string(got) != string(done) {
		t.Errorf("status file after the refused Rewind() = %q, %v; want %q", got, err, done)
	}

	// The records branch is left diverged from origin, so a call that got past its refusal would fetch, push or record.
	branch := gitkit.CurrentBranch(t, records)
	gitkit.CommitOnBare(t, h.RecordsBare, branch, "other.txt", "other\n", "another machine's commit")
	gitkit.CommitFile(t, records, "diverged.txt", "diverged\n", "diverged")
	refs := func() string {
		return onOrigin() + " " + gitkit.RevParse(t, records, "HEAD") + " " + gitkit.RevParse(t, records, "refs/remotes/origin/"+branch)
	}
	here := fabriclayout.MachineNames{Current: "neve"}
	takeOver := fabricengine.TakeOverRequest{Slug: slug, Subject: "beam", Machine: "oslo", Pair: pair, At: time.Now()}
	refusals := []struct {
		name  string
		unset func() (restore func())
		call  func() error
		seam  fabriccore.RequiredSeam
	}{
		{
			name:  "TakeOverRun() with no run locks",
			unset: func() func() { return fabricengine.SetRunLocks(nil) },
			call:  func() error { _, err := fabricengine.TakeOverRun(h.Location, takeOver); return err },
			seam:  fabriccore.SeamRunLocks,
		},
		{
			name:  "TakeOverRun() with no paths",
			unset: func() func() { return fabricengine.SetRunRecordPaths(nil) },
			call:  func() error { _, err := fabricengine.TakeOverRun(h.Location, takeOver); return err },
			seam:  fabriccore.SeamRunRecordPaths,
		},
		{
			name:  "ReadUpstreamTakeover() with no codec",
			unset: func() func() { return fabricengine.SetStatusCodec(nil) },
			call:  func() error { _, _, err := fabricengine.ReadUpstreamTakeover(pair, records, slug); return err },
			seam:  fabriccore.SeamStatusCodec,
		},
		{
			name:  "ReadUpstreamTakeover() with no paths",
			unset: func() func() { return fabricengine.SetRunRecordPaths(nil) },
			call:  func() error { _, _, err := fabricengine.ReadUpstreamTakeover(pair, records, slug); return err },
			seam:  fabriccore.SeamRunRecordPaths,
		},
		{
			name:  "PushPairAnchored() with machine names and no codec",
			unset: func() func() { return fabricengine.SetStatusCodec(nil) },
			call: func() error {
				_, err := fabricengine.PushPairAnchored(pair, fabricengine.SyncOptions{}, fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded, Here: here})
				return err
			},
			seam: fabriccore.SeamStatusCodec,
		},
		{
			name:  "CoalescePushRequest() with machine names and no codec",
			unset: func() func() { return fabricengine.SetStatusCodec(nil) },
			call: func() error {
				_, err := fabricengine.CoalescePushRequest(fabriclayout.PushSpawn{WeftPath: records}, fabricengine.SyncOptions{}, here)
				return err
			},
			seam: fabriccore.SeamStatusCodec,
		},
	}
	wantRefs := refs()
	for _, tt := range refusals {
		restore := tt.unset()
		err := tt.call()
		restore()
		wantRefusal(tt.name, err, tt.seam)
		if got := refs(); got != wantRefs {
			t.Errorf("%s left origin, HEAD and the tracking ref at %q; want %q", tt.name, got, wantRefs)
		}
		if failed, err := fabricengine.ListFailedPushes(h.Path); err != nil || len(failed) != 0 {
			t.Errorf("%s left the failed-push records %+v, %v; want none", tt.name, failed, err)
		}
	}
}
