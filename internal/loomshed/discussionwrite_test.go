// discussionwrite_test.go covers the rows that write and commit an artifact:
// each one to Done and to Stuck, and the errors of the two rows that wrap a session producer.

package loomshed

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeRowCase is one built write row and what its Call is to leave behind.
type writeRowCase struct {
	producer    shedengine.ShedProducer
	wantOutcome shedengine.Outcome
	wantPath    string
	// wantReason is a substring of the pointer's reason, empty for a pointer with none.
	wantReason string
	// wantErr is a substring of the Call's error, empty for none.
	wantErr string
	// commits counts the row's commits so far.
	commits     func() int
	wantCommits int
	// wantRecordPath is a record the row writes, holding wantRecord; empty for a row that writes none.
	wantRecordPath string
	wantRecord     string
}

// writeRow is one named case of the write rows' table.
type writeRow struct {
	name  string
	build func(*testing.T) writeRowCase
}

// TestWriteRows drives each row that writes and commits an artifact once to Done and once to Stuck.
// The rows that wrap a session producer also take each way their commit is skipped or fails.
func TestWriteRows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	type newWrapper func(name string, inner shedengine.ShedProducer, commit func() error) shedengine.ShedProducer
	wrapped := func(newRow newWrapper, path string, outcome shedengine.Outcome, reason string) func(*testing.T) writeRowCase {
		return func(*testing.T) writeRowCase {
			inner := &planInnerProducer{outcome: outcome, pointer: shedengine.OutputPointer{Path: path, Reason: reason}}
			commit := &planCommitRecorder{}
			wantCommits := 1
			if path == "" {
				wantCommits = 0
			}
			return writeRowCase{
				producer:    newRow("row", inner, commit.Commit),
				wantOutcome: outcome, wantPath: path, wantReason: reason,
				commits: func() int { return commit.calls }, wantCommits: wantCommits,
			}
		}
	}
	failing := func(newRow newWrapper, inner planInnerProducer, commitErr error, unwired bool, wantErr string, wantCommits int) func(*testing.T) writeRowCase {
		return func(*testing.T) writeRowCase {
			recorder := &planCommitRecorder{commitErr: commitErr}
			commit := recorder.Commit
			if unwired {
				commit = nil
			}
			session := inner
			return writeRowCase{
				producer: newRow("row", &session, commit),
				wantErr:  wantErr,
				commits:  func() int { return recorder.calls }, wantCommits: wantCommits,
			}
		}
	}
	darn := func(outcome shedengine.Outcome, reason, wantReason string) func(*testing.T) writeRowCase {
		return func(t *testing.T) writeRowCase {
			f := newDarnFixture(t)
			f.outcome, f.pointer.Reason = outcome, reason
			return writeRowCase{
				producer:    NewDarnWrite("Darn-Write", f.session, f.deps),
				wantOutcome: outcome, wantPath: f.pointer.Path, wantReason: wantReason,
				commits: func() int { return strings.Count(strings.Join(f.events, ","), "commit") }, wantCommits: 1,
			}
		}
	}
	const stored = "## Goal\n\nthe Sketch's own record\n"

	tests := []writeRow{
		{"Darn-Write done", darn(shedengine.Done, "", "")},
		{"Darn-Write stuck", darn(shedengine.Stuck, "verify gate failed", "verify gate failed; "+darnResumeWayForward)},
		{"Record-Write done", func(t *testing.T) writeRowCase {
			f := newRecordWriteFixture(t, "body", true)
			return writeRowCase{
				producer:    f.producer,
				wantOutcome: shedengine.Done, wantPath: f.deps.RecordPath,
				commits: func() int { return f.commits }, wantCommits: 1,
				wantRecordPath: f.deps.RecordPath, wantRecord: string(BoardRecord("body")),
			}
		}},
		{"Record-Write stuck", func(t *testing.T) writeRowCase {
			f := newRecordWriteFixture(t, "", false)
			return writeRowCase{
				producer:    f.producer,
				wantOutcome: shedengine.Stuck, wantReason: "lym board upsert",
				commits: func() int { return f.commits },
			}
		}},
		{"Record-Seed done", func(t *testing.T) writeRowCase {
			f := newRecordSeedFixture(t, []byte(stored), "")
			return writeRowCase{
				producer:    NewRecordSeed(NameRecordSeed, f.deps),
				wantOutcome: shedengine.Done, wantPath: f.deps.RecordPath,
				commits: func() int { return f.commits }, wantCommits: 1,
				wantRecordPath: f.deps.RecordPath, wantRecord: stored,
			}
		}},
		{"Record-Seed stuck", func(t *testing.T) writeRowCase {
			f := newRecordSeedFixture(t, nil, NameDiscussionWrite)
			return writeRowCase{
				producer:    NewRecordSeed(NameRecordSeed, f.deps),
				wantOutcome: shedengine.Stuck, wantReason: "there is no record to seed",
				commits: func() int { return f.commits },
			}
		}},
	}

	done := planInnerProducer{outcome: shedengine.Done, pointer: shedengine.OutputPointer{Path: "out.md"}}
	sessionErr, commitErr := errors.New("inner producer failed"), errors.New("git commit failed")
	for _, row := range []struct {
		name string
		new  newWrapper
	}{{"Discussion-Write", NewDiscussionWrite}, {"Plan-Write", NewPlanWrite}} {
		tests = append(tests,
			writeRow{row.name + " done", wrapped(row.new, "out.md", shedengine.Done, "")},
			writeRow{row.name + " stuck", wrapped(row.new, "out.md", shedengine.Stuck, "the gate failed")},
			writeRow{row.name + " stuck with no output", wrapped(row.new, "", shedengine.Stuck, "nothing written")},
			writeRow{row.name + " session error", failing(row.new, planInnerProducer{err: sessionErr}, nil, false, "inner producer failed", 0)},
			writeRow{row.name + " commit error", failing(row.new, done, commitErr, false, "row: commit produced artifacts: git commit failed", 1)},
			writeRow{row.name + " no commit seam", failing(row.new, done, nil, true, "no commit seam wired", 0)},
		)
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			row := tt.build(t)

			outcome, pointer, err := row.producer.Call(context.Background())

			if row.wantErr == "" && err != nil || row.wantErr != "" && (err == nil || !strings.Contains(err.Error(), row.wantErr)) {
				t.Fatalf("Call() error = %v; want %q", err, row.wantErr)
			}
			if outcome != row.wantOutcome || pointer.Path != row.wantPath {
				t.Fatalf("Call() = %q, %q; want %q, %q", outcome, pointer.Path, row.wantOutcome, row.wantPath)
			}
			if !strings.Contains(pointer.Reason, row.wantReason) || (row.wantReason == "" && pointer.Reason != "") {
				t.Errorf("Call() reason = %q; want %q", pointer.Reason, row.wantReason)
			}
			if got := row.commits(); got != row.wantCommits {
				t.Errorf("commits = %d; want %d", got, row.wantCommits)
			}
			if row.wantRecordPath != "" && mustRead(t, row.wantRecordPath) != row.wantRecord {
				t.Errorf("record = %q; want %q", mustRead(t, row.wantRecordPath), row.wantRecord)
			}
		})
	}
}
