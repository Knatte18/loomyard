// amend_test.go — tier 0 tests for the parent's amendment, run against an in-memory records store.

package driftengine

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAmend(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const amendedAt = "2026-01-02T03:04:05Z"
	blocked := statusAt(verifyRow, shedengine.StateBlocked, "")
	amend := func(t *testing.T, f *verifyFixture, req AmendRequest) {
		t.Helper()
		if err := Amend(f.deps, blocked, req); err != nil {
			t.Fatalf("Amend(%+v) = %v; want nil", req, err)
		}
	}
	check := func(t *testing.T, f *verifyFixture) CheckReport {
		t.Helper()
		report, err := Check(context.Background(), f.deps)
		if err != nil {
			t.Fatalf("Check() = _, %v; want nil", err)
		}
		return report
	}
	sealFault := func(t *testing.T, f *verifyFixture) string {
		t.Helper()
		head, err := baselineHead(f.deps)
		if err != nil {
			t.Fatalf("baselineHead() = _, %v; want nil", err)
		}
		seal, err := CheckSeal(f.deps, f.records(), head)
		if err != nil {
			t.Fatalf("CheckSeal() = _, %v; want nil", err)
		}
		return seal.Fault
	}

	t.Run("a rejection leaves an unexpected cell and its stored ruling, and an entry that covers the cell makes it expected and drops the ruling", func(t *testing.T) {
		t.Parallel()
		f := newVerifyFixture(t)
		f.seedChanged(expectsX)
		f.storeRuling(JudgedTuple{Case: "a.txt", Identity: Identity{Key: "y", N: 1}, Kind: CellChanged, Old: "2", New: "3", Ruling: RulingNoMatch, Reason: "wrong direction"})
		if unexpected := check(t, f).Unexpected(); len(unexpected) != 1 {
			t.Fatalf("%d unexpected cells before the amendment; want one", len(unexpected))
		}
		before := len(f.store.commits)

		rejection := AmendRequest{By: AmendedByParent, Reject: "y must stay\n  at 2 "}
		if err := Amend(f.deps, statusAt(weaveRow, shedengine.StateBlocked, ""), rejection); err != nil {
			t.Fatalf("Amend(%+v) = %v; want nil", rejection, err)
		}

		requireRecordsCommits(t, f.store, before, 1)
		if unexpected := check(t, f).Unexpected(); len(unexpected) != 1 || len(f.records().Judged.Tuples) != 1 {
			t.Errorf("after a rejection: %d unexpected cells, stored tuples %+v; want the one cell still unexpected and its ruling kept", len(unexpected), f.records().Judged.Tuples)
		}
		before = len(f.store.commits)

		amend(t, f, AmendRequest{By: AmendedByParent, Entries: expectsY})

		requireRecordsCommits(t, f.store, before, 1)
		want := []Amendment{
			{By: AmendedByParent, At: amendedAt, Kind: "reject", Why: "y must stay at 2"},
			{By: AmendedByParent, At: amendedAt, Kind: amendmentKindEntries, Entries: expectsY},
		}
		if got := f.scope().Amendments; !slices.Equal(got, want) {
			t.Errorf("amendments = %+v; want %+v", got, want)
		}
		if len(f.records().Judged.Tuples) != 0 {
			t.Errorf("stored tuples = %+v; want the covered cell's ruling dropped", f.records().Judged.Tuples)
		}
		if report := check(t, f); len(report.Cells) != 1 || !report.Cells[0].Expected {
			t.Errorf("cells after the amendment = %+v; want the one cell expected", report.Cells)
		}
		if fault := sealFault(t, f); fault != "" {
			t.Errorf("seal fault after an entries amendment = %q; want none, since the seal commit is untouched", fault)
		}
	})

	t.Run("under command an entry naming a case drops that case's stored rulings", func(t *testing.T) {
		t.Parallel()
		f := newVerifyFixture(t)
		f.seedCommand()
		err := WriteRecords(f.deps, func(_ *ScopeRecord, judged *JudgedRecord) error {
			judged.Cases = []JudgedCase{
				{CodeHead: "code-head-0", Case: "a.txt", Ruling: RulingNoMatch, Reason: "r"},
				{CodeHead: "code-head-0", Case: "b.txt", Ruling: RulingUnexpected, Reason: "r"},
			}
			return nil
		})
		if err != nil {
			t.Fatalf("WriteRecords() = %v; want nil", err)
		}

		amend(t, f, AmendRequest{By: AmendedByParent, Entries: expectsCommandCase})

		if got := f.records().Judged.Cases; len(got) != 1 || got[0].Case != "b.txt" {
			t.Errorf("stored cases = %+v; want only b.txt's ruling kept", got)
		}
	})

	t.Run("an entry the parser refuses is refused naming the way forward and writes nothing", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			prepare func(f *verifyFixture)
			entries string
			want    string
		}{
			{"ACaseOutsideTheBaseline", func(f *verifyFixture) { f.seedChanged(expectsX) }, "cases:\n  nope.txt:\n    keys:\n      - key: y\n        why: w\n", `case "nope.txt"`},
			{"AKeysEntryUnderCommand", func(f *verifyFixture) { f.seedCommand() }, expectsY, "holds keys or lines"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newVerifyFixture(t)
				tt.prepare(f)
				before := len(f.store.commits)

				err := Amend(f.deps, blocked, AmendRequest{By: AmendedByParent, Entries: tt.entries})

				if err == nil {
					t.Fatalf("Amend() = nil; want a refusal")
				}
				for _, fragment := range []string{"drift amend refused: expected.yaml", tt.want, "correct the entry in the --entries file", "lym drift amend <slug> again"} {
					if !strings.Contains(err.Error(), fragment) {
						t.Errorf("refusal %q does not name %q", err.Error(), fragment)
					}
				}
				if len(f.store.commits) != before {
					t.Errorf("%d commits after a refused amendment; want none written", len(f.store.commits)-before)
				}
			})
		}
	})

	t.Run("a request with none or two forms is refused naming every flag before anything is read", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			req  AmendRequest
		}{
			{"None", AmendRequest{By: AmendedByParent}},
			{"EntriesAndRestore", AmendRequest{By: AmendedByParent, Entries: expectsY, Restore: true}},
			{"RestoreAndDiscard", AmendRequest{By: AmendedByParent, Restore: true, Discard: true}},
			{"ABlankReject", AmendRequest{By: AmendedByParent, Reject: " "}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				err := Amend(Deps{}, blocked, tt.req)
				if err == nil {
					t.Fatalf("Amend() = nil; want a refusal")
				}
				for _, flag := range []string{"--entries", "--reject", "--restore", "--discard", "--accept"} {
					if !strings.Contains(err.Error(), flag) {
						t.Errorf("refusal %q does not name %q", err.Error(), flag)
					}
				}
			})
		}
	})

	t.Run("restore makes a seal check failed by an edited file pass", func(t *testing.T) {
		t.Parallel()
		f := newVerifyFixture(t)
		f.seedChanged(expectsY)
		writeTree(t, filepath.Dir(f.paths.Expected), map[string]string{expectedFileName: expectsX})
		if sealFault(t, f) == "" {
			t.Fatalf("seal fault = none after an edit; want one")
		}
		before := len(f.store.commits)

		amend(t, f, AmendRequest{By: AmendedByParent, Restore: true})

		requireRecordsCommits(t, f.store, before, 1)
		if data, err := os.ReadFile(f.paths.Expected); err != nil || string(data) != expectsY {
			t.Errorf("expected.yaml = %q, %v; want the sealed copy %q", data, err, expectsY)
		}
		if fault := sealFault(t, f); fault != "" {
			t.Errorf("seal fault after the restore = %q; want none", fault)
		}
		if got := f.scope().Amendments; len(got) != 1 || got[0].Kind != amendmentKindRestore {
			t.Errorf("amendments = %+v; want one restore", got)
		}
	})

	t.Run("restore writes back hand-edited or half-written records at a Drift-Verify, Drift-Expect or Drift-Await halt", func(t *testing.T) {
		t.Parallel()
		handEdit := func(t *testing.T, f *verifyFixture) {
			if err := os.WriteFile(f.paths.Scope, []byte(`{"scope":"full"}`), 0o644); err != nil {
				t.Fatal(err)
			}
			if !f.records().Mismatch {
				t.Fatalf("records mismatch = false after a hand edit; want true")
			}
		}
		// stopBetweenTheFiles leaves a write's scope.json beside the committed judged.json.
		stopBetweenTheFiles := func(t *testing.T, f *verifyFixture) {
			committed := readFileString(t, f.paths.Judged)
			err := WriteRecords(killedBeforeCommit(f.deps), func(scope *ScopeRecord, judged *JudgedRecord) error {
				scope.Diff = DiffCommand
				judged.Cases = []JudgedCase{{Case: "a.txt"}}
				return nil
			})
			if err == nil {
				t.Fatal("WriteRecords() with no commit = nil; want the commit's error")
			}
			filekit.Write(t, f.paths.Judged, committed)
		}
		tests := []struct {
			name  string
			st    VerbStatus
			spoil func(t *testing.T, f *verifyFixture)
		}{
			{"DriftVerify", blocked, handEdit},
			{"DriftExpect", statusAt(expectRow, shedengine.StateBlocked, ""), handEdit},
			{"DriftAwait", statusAt("Drift-Await", shedengine.StateBlocked, ""), handEdit},
			{"DriftAwaitAfterAStoppedWrite", statusAt("Drift-Await", shedengine.StateBlocked, ""), stopBetweenTheFiles},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newVerifyFixture(t)
				f.seedChanged(expectsY)
				tt.spoil(t, f)

				if err := Amend(f.deps, tt.st, AmendRequest{By: AmendedByParent, Restore: true}); err != nil {
					t.Fatalf("Amend() = %v; want nil", err)
				}

				records := f.records()
				if records.Mismatch || len(records.Scope.Amendments) != 1 || records.Scope.Diff != DiffLines {
					t.Errorf("records = mismatch %v, amendments %+v, diff %q; want the committed copy back and one restore recorded", records.Mismatch, records.Scope.Amendments, records.Scope.Diff)
				}
			})
		}
	})

	t.Run("restore writes back hand-edited records when the scope is off", func(t *testing.T) {
		t.Parallel()
		f := newVerifyFixture(t)
		off := countedScope()
		off.Scope = ScopeOff
		f.seed(off, verifyBaseline)
		if err := os.WriteFile(f.paths.Scope, []byte(`{"scope":"off","awaited_at":"edited"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if !f.records().Mismatch {
			t.Fatalf("records mismatch = false after a hand edit; want true")
		}

		amend(t, f, AmendRequest{By: AmendedByParent, Restore: true})

		if records := f.records(); records.Mismatch || records.Scope.Scope != ScopeOff || records.Scope.AwaitedAt == "edited" {
			t.Errorf("records = mismatch %v, scope %q, awaited_at %q; want the committed copy back", records.Mismatch, records.Scope.Scope, records.Scope.AwaitedAt)
		}
	})

	t.Run("restore with nothing failed is refused", func(t *testing.T) {
		t.Parallel()
		f := newVerifyFixture(t)
		f.seedChanged(expectsY)
		before := len(f.store.commits)

		err := Amend(f.deps, blocked, AmendRequest{By: AmendedByParent, Restore: true})

		if err == nil || !strings.Contains(err.Error(), "nothing to restore") || !strings.Contains(err.Error(), "lym loom status") {
			t.Errorf("Amend() = %v; want a refusal naming nothing to restore and lym loom status", err)
		}
		if len(f.store.commits) != before {
			t.Errorf("%d commits after a refused restore; want none", len(f.store.commits)-before)
		}
	})

	t.Run("discard clears a seal made at another code head, and the run is then checked against its amendments alone", func(t *testing.T) {
		t.Parallel()
		f := newVerifyFixture(t)
		f.seed(countedScope(), verifyBaseline)
		f.moveHead("code-head-1")
		f.seal(expectsY)
		f.current = verifyChanged
		if sealFault(t, f) == "" {
			t.Fatalf("seal fault = none after a seal at another code head; want one")
		}
		before := len(f.store.commits)

		amend(t, f, AmendRequest{By: AmendedByOperator, Discard: true})

		requireRecordsCommits(t, f.store, before, 1)
		report := check(t, f)
		if report.SealFault != "" || len(report.Unexpected()) != 1 {
			t.Errorf("report = seal fault %q, %d unexpected cells; want no fault and the change unexpected under an empty expectation", report.SealFault, len(report.Unexpected()))
		}

		amend(t, f, AmendRequest{By: AmendedByOperator, Entries: expectsY})

		if unexpected := check(t, f).Unexpected(); len(unexpected) != 0 {
			t.Errorf("%d unexpected cells after an entries amendment; want the amendments alone to cover the change", len(unexpected))
		}
	})

	t.Run("discard clears an expected.yaml no commit sealed", func(t *testing.T) {
		t.Parallel()
		f := newVerifyFixture(t)
		f.seedChanged("")
		writeTree(t, filepath.Dir(f.paths.Expected), map[string]string{expectedFileName: expectsY})
		if sealFault(t, f) == "" {
			t.Fatalf("seal fault = none beside an unsealed file; want one")
		}

		amend(t, f, AmendRequest{By: AmendedByParent, Discard: true})

		if fault := sealFault(t, f); fault != "" {
			t.Errorf("seal fault after the discard = %q; want none", fault)
		}
	})

	t.Run("accept takes a path's current state into the judge snapshot, so the guard passes it", func(t *testing.T) {
		t.Parallel()
		f := newVerifyFixture(t)
		f.seedChanged(expectsY)
		filekit.WriteIn(t, f.codeCheckout.Root, "u.txt", "kept")
		f.codeCheckout.Untracked = []string{"u.txt"}
		f.badJudgement = true
		if outcome, pointer, err := f.call(); err != nil || outcome != shedengine.Stuck || !f.scope().JudgeSession.Open {
			t.Fatalf("Call() = %q, %v (%s); want the shed's Stuck with the session left open", outcome, err, pointer.Reason)
		}
		removeTestFile(t, f.codeCheckout.Root, "u.txt")
		f.codeCheckout.Untracked = nil
		f.badJudgement = false
		outcome, pointer, err := f.call()
		requireStuck(t, outcome, pointer, err, true, "code: u.txt was deleted", "lym drift amend <slug> --accept <checkout>:<path>")
		before := len(f.store.commits)

		amend(t, f, AmendRequest{By: AmendedByParent, Accept: []string{"code: u.txt"}})

		requireRecordsCommits(t, f.store, before, 1)
		want := []Amendment{{By: AmendedByParent, At: amendedAt, Kind: amendmentKindAccept, Accepted: "code: u.txt"}}
		if got := f.scope().Amendments; !slices.Equal(got, want) {
			t.Errorf("amendments = %+v; want %+v", got, want)
		}
		if _, err := os.Stat(filepath.Join(f.deps.JudgeSnapshotDir, judgeSnapshotUntrackedDir, "code", "u.txt")); !os.IsNotExist(err) {
			t.Errorf("the snapshot's copy of u.txt after accepting its deletion: stat error %v; want it removed", err)
		}
		requireDone(f)
	})

	t.Run("accept is refused at a row without the judge guard, with no open session, over differing records and for a path the halt did not name", func(t *testing.T) {
		t.Parallel()
		halted := []string{"code: a.go was changed"}
		tests := []struct {
			name    string
			st      VerbStatus
			session bool
			// halted is what the session's last guard halt named.
			halted []string
			// mismatch hand-edits the scope record.
			mismatch bool
			spec     string
			want     []string
		}{
			{"AtABlockedWriterRow", statusAt(darnWriteRow, shedengine.StateBlocked, ""), true, halted, false, "code:a.go", []string{"Darn-Write", "--accept", "Drift-Verify", "Drift-Recheck"}},
			{"WithNoOpenJudgeSession", blocked, false, nil, false, "code:a.go", []string{"no judge session is open", "lym loom status"}},
			{"OverRecordsThatDifferFromTheirCommit", blocked, true, halted, true, "code:a.go", []string{"so --accept would record nothing", "--restore, then run --accept again"}},
			{"ForAPathOfAnotherForm", blocked, true, halted, false, "a.go", []string{`"a.go"`, "code:<path>, records:<path> or scratch:<path>"}},
			{"ForAHaltLinePastedWhole", blocked, true, halted, false, "code: a.go was changed", []string{`"code: a.go was changed"`, "names no change", "leave out the words after the path"}},
			{"ForAMovedHead", blocked, true, []string{`code: HEAD moved from "code-1" to "code-2"`}, false, "code:HEAD", []string{`"code:HEAD"`, "names no change"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newVerifyFixture(t)
				f.seedChanged(expectsY)
				if tt.session {
					f.seedMark("judge-1", true)
					err := WriteRecords(f.deps, func(scope *ScopeRecord, _ *JudgedRecord) error {
						scope.JudgeSession.GuardHalt = &GuardHalt{Changes: tt.halted}
						return nil
					})
					if err != nil {
						t.Fatalf("WriteRecords() = %v; want nil", err)
					}
				}
				if tt.mismatch {
					if err := os.WriteFile(f.paths.Scope, []byte(`{"scope":"full"}`), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				snapshotBefore, _, err := ReadJudgeSnapshot(f.deps)
				if err != nil {
					t.Fatalf("ReadJudgeSnapshot() = _, _, %v; want nil", err)
				}
				before := len(f.store.commits)

				err = Amend(f.deps, tt.st, AmendRequest{By: AmendedByParent, Accept: []string{tt.spec}})

				if err == nil {
					t.Fatalf("Amend() = nil; want a refusal naming %q", tt.want)
				}
				for _, fragment := range tt.want {
					if !strings.Contains(err.Error(), fragment) {
						t.Errorf("refusal %q does not name %q", err.Error(), fragment)
					}
				}
				if len(f.store.commits) != before {
					t.Errorf("%d commits after a refused amendment; want none", len(f.store.commits)-before)
				}
				if snapshotAfter, _, err := ReadJudgeSnapshot(f.deps); err != nil || !reflect.DeepEqual(snapshotAfter, snapshotBefore) {
					t.Errorf("judge snapshot after a refused accept = %+v, %v; want it unchanged from %+v", snapshotAfter, err, snapshotBefore)
				}
			})
		}
	})

	t.Run("an amendment is admitted at a blocked writer row, Drift-Verify and Drift-Recheck only, and at Drift-Await and Drift-Expect for restore alone", func(t *testing.T) {
		t.Parallel()
		discard := AmendRequest{By: AmendedByParent, Discard: true}
		tests := []struct {
			name    string
			st      VerbStatus
			req     AmendRequest
			wantErr []string
		}{
			{"ABlockedDriftExpectForDiscard", statusAt(expectRow, shedengine.StateBlocked, ""), discard, []string{"Drift-Expect", "--restore"}},
			{"ABlockedDarnWrite", statusAt(darnWriteRow, shedengine.StateBlocked, ""), discard, nil},
			{"ABlockedWeave", statusAt(weaveRow, shedengine.StateBlocked, ""), discard, nil},
			{"ABlockedWeaveForDiscardBesideABlankReject", statusAt(weaveRow, shedengine.StateBlocked, ""), AmendRequest{By: AmendedByParent, Discard: true, Reject: " "}, nil},
			{"ABlockedDriftRecheck", statusAt(recheckRow, shedengine.StateBlocked, ""), discard, nil},
			{"ARunningDriftVerify", statusAt(verifyRow, shedengine.StateRunning, ""), discard, []string{"running", "lym loom status", "halt"}},
			{"ABlockedFinalize", statusAt("Finalize", shedengine.StateBlocked, ""), discard, []string{"Finalize", "Darn-Write", "Weave", "Drift-Verify", "Drift-Recheck"}},
			{"ABlockedDriftAwaitForDiscard", statusAt("Drift-Await", shedengine.StateBlocked, ""), discard, []string{"Drift-Await", "--restore", "lym loom status"}},
			{"ARowBeforeDriftAwait", statusAt("Drift-Baseline", shedengine.StateBlocked, ""), discard, []string{"Drift-Baseline", "Darn-Write", "lym loom status"}},
			{"ABlockedDriftVerifyForReject", blocked, AmendRequest{By: AmendedByParent, Reject: "y must stay at 2"}, []string{"Drift-Verify", "--reject", "Weave", "lym loom decision add", "lym loom status"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newVerifyFixture(t)
				f.seedChanged(expectsY)
				before := len(f.store.commits)

				err := Amend(f.deps, tt.st, tt.req)

				if tt.wantErr == nil {
					if err != nil {
						t.Fatalf("Amend() = %v; want nil", err)
					}
					requireRecordsCommits(t, f.store, before, 1)
					records, err := ReadRecords(f.deps)
					if err != nil {
						t.Fatal(err)
					}
					if got := records.Scope.Amendments; len(got) != 1 || got[0].Kind != amendmentKindDiscard {
						t.Errorf("amendments = %+v; want one discard", got)
					}
					return
				}
				if err == nil {
					t.Fatalf("Amend() = nil; want a refusal naming %q", tt.wantErr)
				}
				for _, fragment := range tt.wantErr {
					if !strings.Contains(err.Error(), fragment) {
						t.Errorf("refusal %q does not name %q", err.Error(), fragment)
					}
				}
				if len(f.store.commits) != before {
					t.Errorf("%d commits after a refused amendment; want none", len(f.store.commits)-before)
				}
			})
		}
	})
}
