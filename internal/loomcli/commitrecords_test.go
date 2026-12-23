// commitrecords_test.go drives commitRecordsVerb over stub commitStatusDeps closures, spawning no git.

package loomcli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/samplerengine"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// stubRecordsDeps builds commitStatusDeps from stub outcomes and returns pointers to its Commit and StartPush counts.
// StartPush reads pusherStarts.
func stubRecordsDeps(active bool, probeErr, commitErr error, pusherStarts bool) (commitStatusDeps, *int, *int) {
	commits, starts := 0, 0
	return commitStatusDeps{
		MergeActive: func() (bool, error) { return active, probeErr },
		Commit:      func(string) (bool, error) { commits++; return commitErr == nil, commitErr },
		StartPush:   func() bool { starts++; return pusherStarts },
	}, &commits, &starts
}

// TestCommitRecordsVerb asserts that a clean tree commits then starts the pusher once each,
// and that the envelope carries the value StartPush returned.
// A mid-merge tree commits and starts nothing and reports a skipped reason.
// A failed probe or commit starts no pusher and names the way forward.
func TestCommitRecordsVerb(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	boom := errors.New("boom")
	tests := []struct {
		name                    string
		midMerge                bool
		probeErr, commitErr     error
		pusherStarts            bool
		wantFail                bool
		wantCommits, wantStarts int
		wantOutput              []string
	}{
		{"commit then a pusher started", false, nil, nil, true, false, 1, 1, []string{`"committed":true`, `"pusher_started":true`}},
		{"commit then no pusher started", false, nil, nil, false, false, 1, 1, []string{`"committed":true`, `"pusher_started":false`}},
		{"mid-merge skips", true, nil, nil, true, false, 0, 0, []string{`"committed":false`, "mid-merge"}},
		{"probe", false, boom, nil, true, true, 0, 0, []string{"probe merge state", "way forward: "}},
		{"commit", false, nil, boom, true, true, 1, 0, []string{"commit failed", "way forward: "}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, commits, starts := stubRecordsDeps(tt.midMerge, tt.probeErr, tt.commitErr, tt.pusherStarts)
			var out bytes.Buffer
			if code := commitRecordsVerb(&out, deps); (code != 0) != tt.wantFail {
				t.Fatalf("exit = %d; want failure %v; output %s", code, tt.wantFail, out.String())
			}
			if *commits != tt.wantCommits || *starts != tt.wantStarts {
				t.Errorf("Commit/StartPush calls = %d/%d; want %d/%d", *commits, *starts, tt.wantCommits, tt.wantStarts)
			}
			for _, want := range tt.wantOutput {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output = %s; want it to contain %q", out.String(), want)
				}
			}
		})
	}

	// A park hands a halted run's stop to the parent, and a running run's park records nothing.
	// The park stamps its record with the wall clock, so any time in the past reads it.
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, halt := range []shedengine.State{shedengine.StateBlocked, shedengine.StateRunning} {
		location := hubLocationAt(t, filepath.Join(t.TempDir(), "task"), "")
		statusFile := shedrun.StatusFile(location, shedrun.SelfRunID)
		if err := os.MkdirAll(filepath.Dir(statusFile), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v", filepath.Dir(statusFile), err)
		}
		status := shedengine.Status{CurrentProducer: "Plan-Write", State: halt}
		if err := state.WriteJSON(statusFile, shedrun.StatusLock(location, shedrun.SelfRunID), status); err != nil {
			t.Fatalf("write status: %v", err)
		}

		c := &loomCLI{location: location, runID: shedrun.SelfRunID}
		// The temporary directory is no worktree, so the commit is refused after the park has recorded.
		var out bytes.Buffer
		clihelp.Execute(c.commitRecordsCmd(), &out, []string{"--park", "report.md"})

		got, err := sheddriver.HandedBackSince(shedrun.SettleRecords(location, shedrun.SelfRunID), sheddriver.StopKeyOf(status), at)
		if want := halt == shedengine.StateBlocked; err != nil || got != want {
			t.Errorf("handed back after a park of a %s run = %v, %v; want %v, nil", halt, got, err, want)
		}
	}
}

// TestPRContinueVerb pins who may end a pull request's review and what the verb leaves in the record.
// A call that succeeds names the pull request's URL, and a repeat call rewrites nothing.
func TestPRContinueVerb(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const url = "https://github.com/o/r/pull/7"
	const refusedStrand = "lymhub:task:darn"
	const agentRefusal = "loom: pr-continue: this call runs in the lym agent session lymhub:task:darn, " +
		"and only the operator, the run's PR-Review session or an orch ends a pull request's review; " +
		"way forward: tell the operator the run's pull request waits for their review, which they end by approving or merging it on GitHub, " +
		"or by telling the PR-Review session in the task's window to continue"
	const noRecordWayForward = "way forward: wait until the PR-Review row has opened the pull request, then run lym loom pr-continue again"
	type prContinueCase struct {
		name   string
		strand string
		// seed is the record written before the call, nil for none; corrupt writes an undecodable one instead.
		seed     *pullrequest.Record
		corrupt  bool
		wantCode int
		wantOut  string
		// want is the record after the call, nil to check none; wantAbsent wants no record file.
		want       *pullrequest.Record
		wantAbsent bool
	}
	tests := []prContinueCase{
		{name: "SetsContinueAndNamesTheURL", seed: &pullrequest.Record{Number: 7, URL: url}, wantOut: url,
			want: &pullrequest.Record{Number: 7, URL: url, Continue: true}},
		{name: "AMailedHeadIsClearedAndContinueStaysSet", seed: &pullrequest.Record{Number: 7, URL: url, Continue: true, MailedHead: "abc123"}, wantOut: url,
			want: &pullrequest.Record{Number: 7, URL: url, Continue: true}},
		{name: "AnEndedReviewAnswersOkWithoutAWrite", seed: &pullrequest.Record{Number: 7, URL: url, ReviewEnded: true}, wantOut: url,
			want: &pullrequest.Record{Number: 7, URL: url, ReviewEnded: true}},
		{name: "ACallerWithAnotherStrandNameIsRefusedBeforeTheRecordIsRead", strand: refusedStrand, wantCode: 1, wantOut: agentRefusal, wantAbsent: true},
		{name: "AbsentRecordIsRefused", wantCode: 1, wantOut: noRecordWayForward},
		{name: "UndecodableRecordIsAnError", corrupt: true, wantCode: 1, wantOut: "decode failed"},
	}
	// The record names the strand, which a PR-Review session needs and an orch does not.
	for _, strand := range []string{"lymhub:task:pr-reviewer", "lymhub:task:pr-reviewer-2", "lymhub:orch", "lymhub:task:orch", "lymhub:task:orch-2"} {
		tests = append(tests, prContinueCase{name: "APRReviewOrOrchStrandSetsContinue/" + strand, strand: strand,
			seed: &pullrequest.Record{Number: 7, URL: url, StrandName: strand}, wantOut: url,
			want: &pullrequest.Record{Number: 7, URL: url, StrandName: strand, Continue: true}})
	}
	// Another role, another run's PR-Review session, another hub's and a name that does not parse.
	for _, strand := range []string{refusedStrand, "lymhub:other:pr-reviewer", "otherh:task:pr-reviewer", "notastrand"} {
		seed := pullrequest.Record{Number: 7, URL: url, StrandName: "lymhub:task:pr-reviewer"}
		tests = append(tests, prContinueCase{name: "ACallerWithAnotherStrandNameIsRefusedAndWritesNothing/" + strand, strand: strand,
			seed: &seed, wantCode: 1, wantOut: "this call runs in the lym agent session " + strand + ", and only the operator", want: &seed})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			record, lock := filepath.Join(dir, "pull-request.json"), filepath.Join(dir, "pull-request.json.lock")
			switch {
			case tt.corrupt:
				if err := os.WriteFile(record, []byte("not json"), 0o644); err != nil {
					t.Fatalf("write record: %v", err)
				}
			case tt.seed != nil:
				if err := pullrequest.WriteRecord(record, lock, *tt.seed); err != nil {
					t.Fatalf("WriteRecord() error: %v", err)
				}
			}

			var out bytes.Buffer
			if code := prContinueVerb(&out, tt.strand, record, lock); code != tt.wantCode || !strings.Contains(out.String(), tt.wantOut) {
				t.Fatalf("prContinueVerb(%q) = %d, %s; want %d with %q", tt.strand, code, out.String(), tt.wantCode, tt.wantOut)
			}
			if tt.want != nil {
				if got, _, err := pullrequest.ReadRecord(record, lock); err != nil || !reflect.DeepEqual(got, *tt.want) {
					t.Errorf("record after prContinueVerb(%q) = %+v, %v; want %+v", tt.strand, got, err, *tt.want)
				}
			}
			if _, err := os.Stat(record); tt.wantAbsent && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("stat record after the refusal = %v; want it absent", err)
			}
			if tt.wantCode != 0 {
				return
			}
			before, err := os.Stat(record)
			if err != nil {
				t.Fatalf("stat record: %v", err)
			}
			out.Reset()
			if code := prContinueVerb(&out, tt.strand, record, lock); code != 0 {
				t.Errorf("second prContinueVerb(%q) = %d, %s; want 0", tt.strand, code, out.String())
			}
			if after, err := os.Stat(record); err != nil || !after.ModTime().Equal(before.ModTime()) {
				t.Errorf("second prContinueVerb(%q) rewrote the record (stat error %v); want it untouched", tt.strand, err)
			}
		})
	}
}

// TestPRContinueCmd_RefusesTheStrandItsEnvironmentNames does not call t.Parallel:
// it sets the strand name variable with t.Setenv.
func TestPRContinueCmd_RefusesTheStrandItsEnvironmentNames(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv(agentname.StrandNameEnv, "lymhub:task:darn")
	c := &loomCLI{location: hubLocationAt(t, filepath.Join(t.TempDir(), "task"), "")}
	record, lock := shedrun.PullRequestRecord(c.location, shedrun.SelfRunID), shedrun.PullRequestRecordLock(c.location, shedrun.SelfRunID)
	seed := pullrequest.Record{Number: 7, URL: "u7"}
	if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v", filepath.Dir(record), err)
	}
	if err := pullrequest.WriteRecord(record, lock, seed); err != nil {
		t.Fatalf("WriteRecord() error: %v", err)
	}
	var out bytes.Buffer

	code := clihelp.Execute(c.prContinueCmd(), &out, []string{})

	if code != 1 || !strings.Contains(out.String(), "this call runs in the lym agent session lymhub:task:darn") {
		t.Errorf("pr-continue = %d, %s; want 1 with the agent refusal", code, out.String())
	}
	got, _, err := pullrequest.ReadRecord(record, lock)
	if err != nil || !reflect.DeepEqual(got, seed) {
		t.Errorf("record after the refusal = %+v, %v; want the untouched %+v", got, err, seed)
	}
}

// TestSamplerDoneVerb pins the refusals of the sampler-done verb.
// Each refusal names its way forward and leaves the record unchanged.
// The verb writes the done flag at the row's entry stamp, and a seam that cannot be read yields the error envelope.
func TestSamplerDoneVerb(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const row = "Sampler-Session"
	readFailure := errors.New("seam unavailable")
	withStrand := &samplerengine.Record{StrandGUID: "guid", StrandName: "hub:slug:sampler"}
	tests := []struct {
		name          string
		hasRow        bool
		current       string
		record        *samplerengine.Record
		corruptRecord bool
		dirty         []string
		stamp         int
		rowErr        error
		repeat        bool
		wantCode      int
		wantOutput    []string
		wantDoneStamp int
	}{
		{name: "a recipe with no session row is refused", hasRow: false, current: "Describe", record: withStrand, wantCode: 1,
			wantOutput: []string{"has no Sampler-Session row", "way forward: none is needed"}},
		{name: "a run at another row is refused naming it", hasRow: true, current: "Describe", record: withStrand, wantCode: 1,
			wantOutput: []string{"current row is Describe", "way forward: run lym loom sampler-done while the run stands at Sampler-Session"}},
		{name: "a run with no status file is refused", hasRow: true, current: "", record: withStrand, wantCode: 1,
			wantOutput: []string{"current row is none", "way forward"}},
		{name: "an absent record is refused", hasRow: true, current: row, record: nil, wantCode: 1,
			wantOutput: []string{"way forward: wait until the Sampler-Session row has started its session"}},
		{name: "a record with no strand is refused", hasRow: true, current: row, record: &samplerengine.Record{DoneStamp: 0}, wantCode: 1,
			wantOutput: []string{"way forward: wait until the Sampler-Session row has started its session", "lym loom resume", "lym batten cancel"}},
		{name: "a dirty worktree is refused naming the path", hasRow: true, current: row, record: withStrand, dirty: []string{"notes/draft.md"}, stamp: 3, wantCode: 1,
			wantOutput: []string{"notes/draft.md", "way forward: commit the work"}},
		{name: "a clean worktree writes the done flag at the entry stamp", hasRow: true, current: row, record: withStrand, stamp: 3, wantCode: 0,
			wantOutput: []string{`"done":true`, `"stamp":3`}, wantDoneStamp: 3},
		{name: "a repeat call writes the same stamp again", hasRow: true, current: row, record: withStrand, stamp: 3, repeat: true, wantCode: 0,
			wantOutput: []string{`"stamp":3`}, wantDoneStamp: 3},
		{name: "a row read failure is an error envelope", hasRow: true, current: row, record: withStrand, rowErr: readFailure, wantCode: 1,
			wantOutput: []string{"seam unavailable", "run lym loom sampler-done again"}},
		{name: "an undecodable record is an error envelope", hasRow: true, current: row, corruptRecord: true, wantCode: 1,
			wantOutput: []string{"read the sampler record", "run lym loom sampler-done again"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			recordPath, lockPath := filepath.Join(dir, "sampler.json"), filepath.Join(dir, "sampler.json.lock")
			switch {
			case tt.corruptRecord:
				if err := os.WriteFile(recordPath, []byte("not json"), 0o644); err != nil {
					t.Fatalf("write record: %v", err)
				}
			case tt.record != nil:
				seed := *tt.record
				if err := samplerengine.UpdateRecord(recordPath, lockPath, func(stored *samplerengine.Record) { *stored = seed }); err != nil {
					t.Fatalf("seed the record: %v", err)
				}
			}
			deps := samplerDoneDeps{
				row:            func() (string, bool, error) { return row, tt.hasRow, tt.rowErr },
				currentRow:     func() (string, error) { return tt.current, nil },
				recordPath:     recordPath,
				recordLockPath: lockPath,
				stamp:          func() (int, error) { return tt.stamp, nil },
				dirty:          func() ([]string, error) { return tt.dirty, nil },
			}

			var out bytes.Buffer
			code := samplerDoneVerb(&out, deps)
			if tt.repeat {
				out.Reset()
				code = samplerDoneVerb(&out, deps)
			}
			if code != tt.wantCode {
				t.Errorf("samplerDoneVerb() = %d, %s; want exit %d", code, out.String(), tt.wantCode)
			}
			for _, want := range tt.wantOutput {
				if !strings.Contains(out.String(), want) {
					t.Errorf("samplerDoneVerb() output = %s; want it to contain %q", out.String(), want)
				}
			}
			if tt.corruptRecord {
				return
			}
			got, found, err := samplerengine.ReadRecord(recordPath, lockPath)
			if err != nil || found != (tt.record != nil) {
				t.Fatalf("ReadRecord() = %+v, %v, %v; want found %v, nil", got, found, err, tt.record != nil)
			}
			if got.DoneStamp != tt.wantDoneStamp {
				t.Errorf("record DoneStamp = %d; want %d", got.DoneStamp, tt.wantDoneStamp)
			}
		})
	}
}
