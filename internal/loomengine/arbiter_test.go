// arbiter_test.go — untagged Tier-1 tests for the arbiter's record readers and writers, over temp directories.

package loomengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// arbiterRow is one test case: a call of the function it names and what that call must answer.
type arbiterRow struct {
	name string
	// strand, when non-nil, is set as the process's strand name, so the row does not run in parallel.
	strand *string
	// call reads and writes under dir, an empty temp directory of the row's own.
	call func(t *testing.T, dir string) (any, error)
	want any
	// wantErr, when set, is what the call's error must hold; want is then compared only when non-nil.
	wantErr string
}

// TestArbiterRecords does not run in parallel: its rows with a strand set the process environment.
func TestArbiterRecords(t *testing.T) {
	tiergate.Require(t, 0)
	rows := slices.Concat(arbiterStrandRows(), arbiterEventRows(), arbiterAttemptRows(), arbiterVerdictRows())
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			if row.strand != nil {
				t.Setenv(agentname.StrandNameEnv, *row.strand)
			} else {
				t.Parallel()
			}
			got, err := row.call(t, t.TempDir())
			if row.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), row.wantErr) {
					t.Fatalf("error = %v; want one holding %q", err, row.wantErr)
				}
				if row.want == nil {
					return
				}
			} else if err != nil {
				t.Fatalf("error = %v; want nil", err)
			}
			if !reflect.DeepEqual(got, row.want) {
				t.Errorf("answer = %#v; want %#v", got, row.want)
			}
		})
	}
}

// arbiterStrandRows covers which strand names are an arbiter's.
func arbiterStrandRows() []arbiterRow {
	var rows []arbiterRow
	for _, tt := range []struct {
		name string
		want bool
	}{
		{"lym:slug:arbiter", true},
		{"lym:slug:arbiter-2", true},
		{"lym:arbiter", true},
		{"lym:slug:driver", false},
		{"lym:slug:arbiter-x", false},
		{"arbiter", false},
		{"", false},
	} {
		rows = append(rows, arbiterRow{
			name: fmt.Sprintf("IsArbiterStrand %q", tt.name),
			call: func(*testing.T, string) (any, error) { return IsArbiterStrand(tt.name), nil },
			want: tt.want,
		})
	}
	return rows
}

// arbiterEventRows covers which actor and class a settlement's event carries:
// only the arbiter's own re-step, its strand's call and lym's landing re-run take the lym-settle class.
func arbiterEventRows() []arbiterRow {
	var rows []arbiterRow
	for _, tt := range []struct {
		name      string
		record    sheddriver.SettleRecord
		wantActor string
		wantClass string
	}{
		{"arbiter re-step", sheddriver.SettleRecord{Settler: shedrun.SettlerArbiter, Action: shedrun.SettleRestep}, "arbiter", hubevents.ClassLymSettle},
		{"arbiter spawn", sheddriver.SettleRecord{Settler: shedrun.SettlerArbiter, Action: shedrun.SettleSpawn}, "arbiter", ""},
		{"tackler re-step", sheddriver.SettleRecord{Settler: shedrun.SettlerTackler, Action: shedrun.SettleRestep}, "tackler", ""},
		{"go-rule re-step", sheddriver.SettleRecord{Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep}, "go-rule", ""},
		{"landing re-run", sheddriver.SettleRecord{Settler: shedrun.SettlerGoRule, Action: shedrun.SettleLandingRerun}, "lym", hubevents.ClassLymSettle},
	} {
		rows = append(rows, arbiterRow{
			name: "SettlementEventDraft " + tt.name,
			call: func(*testing.T, string) (any, error) {
				draft := SettlementEventDraft("task-a", tt.record)
				return []string{draft.Actor, draft.Class}, nil
			},
			want: []string{tt.wantActor, tt.wantClass},
		})
	}
	for _, tt := range []struct {
		strand    string
		wantActor string
		wantClass string
	}{
		{"lym:slug:arbiter", "arbiter", hubevents.ClassLymSettle},
		{"lym:slug:arbiter-2", "arbiter", hubevents.ClassLymSettle},
		{"lym:slug:driver", "lym:slug:driver", ""},
		{"", "operator", ""},
	} {
		rows = append(rows, arbiterRow{
			name:   fmt.Sprintf("SettleEventDraft from strand %q", tt.strand),
			strand: &tt.strand,
			call: func(*testing.T, string) (any, error) {
				draft := SettleEventDraft("task-a", "circling accept", "the finding is wrong")
				return []string{draft.Actor, draft.Class}, nil
			},
			want: []string{tt.wantActor, tt.wantClass},
		})
	}
	return rows
}

// parsedAttempt is the compared summary of a parsed attempt directory;
// verdict is "none" when the directory holds none.
type parsedAttempt struct {
	number  int
	applied bool
	verdict string
}

// arbiterAttemptRows covers how an attempt directory is parsed from a git tree.
func arbiterAttemptRows() []arbiterRow {
	var rows []arbiterRow
	for _, tt := range []struct {
		name    string
		files   map[string][]byte
		want    parsedAttempt
		wantErr string
	}{
		{
			name: "resume verdict with an unknown key and the applied mark",
			files: map[string][]byte{
				"attempt.json": []byte(`{"number":2}`),
				"verdict.yaml": []byte("verdict: resume\nreason: r\nbogus: x\n"),
				"applied":      nil,
				"prompt.md":    []byte("ignored"),
			},
			want: parsedAttempt{number: 2, applied: true, verdict: "resume"},
		},
		{name: "no verdict", files: map[string][]byte{"attempt.json": []byte(`{"number":3}`)}, want: parsedAttempt{number: 3, verdict: "none"}},
		{name: "attempt.json with an unknown key", files: map[string][]byte{"attempt.json": []byte(`{"number":4,"bogus":true}`)}, want: parsedAttempt{number: 4, verdict: "none"}},
		{name: "missing attempt.json", files: map[string][]byte{}, wantErr: "attempt.json"},
		{name: "undecodable attempt.json", files: map[string][]byte{"attempt.json": []byte("{")}, wantErr: "attempt.json"},
		{name: "undecodable verdict.yaml", files: map[string][]byte{"attempt.json": []byte(`{"number":1}`), "verdict.yaml": []byte("verdict: [")}, wantErr: "verdict.yaml"},
	} {
		row := arbiterRow{
			name:    "ParseArbiterAttemptDir " + tt.name,
			wantErr: tt.wantErr,
			call: func(*testing.T, string) (any, error) {
				got, err := ParseArbiterAttemptDir(tt.files)
				if err != nil {
					return nil, err
				}
				parsed := parsedAttempt{number: got.Attempt.Number, applied: got.Applied, verdict: "none"}
				if got.Verdict != nil {
					parsed.verdict = got.Verdict.Verdict
				}
				return parsed, nil
			},
		}
		if tt.wantErr == "" {
			row.want = tt.want
		}
		rows = append(rows, row)
	}
	return rows
}

// arbiterVerdictRows covers which verdict files are read, which are refused and what an absent one answers.
func arbiterVerdictRows() []arbiterRow {
	var rows []arbiterRow
	for _, tt := range []struct {
		name    string
		content string
		want    ArbiterVerdict
		wantErr string
	}{
		{name: "resume", content: "verdict: resume\nreason: the stop is a flake\n", want: ArbiterVerdict{Verdict: "resume", Reason: "the stop is a flake"}},
		{
			name:    "resume with a goto and verbs",
			content: "verdict: resume\nreason: bounce back\nverbs:\n  - lym loom decision add\ngoto: Plan-Write\n",
			want:    ArbiterVerdict{Verdict: "resume", Reason: "bounce back", Verbs: []string{"lym loom decision add"}, Goto: "Plan-Write"},
		},
		{name: "hand-on", content: "verdict: hand-on\nreason: a design call\nquestion: which scope?\n", want: ArbiterVerdict{Verdict: "hand-on", Reason: "a design call", Question: "which scope?"}},
		{name: "unparseable", content: "verdict: [", wantErr: "parse arbiter verdict"},
		{name: "unknown key", content: "verdict: resume\nreason: r\nbogus: 1\n", wantErr: "parse arbiter verdict"},
		{name: "unknown verdict word", content: "verdict: shrug\nreason: r\n", wantErr: `verdict "shrug"`},
		{name: "empty reason", content: "verdict: resume\nreason: \"\"\n", wantErr: "reason is empty"},
		{name: "hand-on without a question", content: "verdict: hand-on\nreason: r\n", wantErr: "needs a question"},
		{name: "goto on a hand-on", content: "verdict: hand-on\nreason: r\nquestion: q\ngoto: B\n", wantErr: "carries no goto"},
		{
			name:    "resume with rulings",
			content: "verdict: resume\nreason: r\nrulings:\n  - finding: D1\n    call: keep the guard\n    follow_up:\n      title: Set the hub key\n      body: the guard needs the key\n      labels: [config]\n",
			want: ArbiterVerdict{Verdict: "resume", Reason: "r", Rulings: []ArbiterRuling{{
				Finding: "D1", Call: "keep the guard",
				FollowUp: &ArbiterFollowUp{Title: "Set the hub key", Body: "the guard needs the key", Labels: []string{"config"}},
			}}},
		},
		{name: "rulings on a hand-on", content: "verdict: hand-on\nreason: r\nquestion: q\nrulings:\n  - finding: D1\n    call: keep\n", wantErr: "carries no rulings"},
		{name: "a ruling with no call", content: "verdict: resume\nreason: r\nrulings:\n  - finding: D1\n", wantErr: "ruling 1 needs both a finding and a call"},
		{
			name:    "a follow-up with no label",
			content: "verdict: resume\nreason: r\nrulings:\n  - finding: D1\n    call: keep\n    follow_up:\n      title: Set the hub key\n      body: b\n",
			wantErr: "the follow-up of ruling 1 needs a title, a body and at least one module label",
		},
		{
			name:    "a follow-up with a blank label",
			content: "verdict: resume\nreason: r\nrulings:\n  - finding: D1\n    call: keep\n    follow_up:\n      title: Set the hub key\n      body: b\n      labels: [\"\"]\n",
			wantErr: "the follow-up of ruling 1 lists a blank label",
		},
		{
			name:    "two rulings on one finding",
			content: "verdict: resume\nreason: r\nrulings:\n  - finding: D1\n    call: keep\n  - finding: \" D1\"\n    call: drop\n",
			wantErr: `rulings 1 and 2 both name finding "D1"`,
		},
	} {
		row := arbiterRow{
			name:    "ReadArbiterVerdict " + tt.name,
			wantErr: tt.wantErr,
			// A refusal answers whether it reported the file found, which it must not.
			call: func(_ *testing.T, dir string) (any, error) {
				path := filepath.Join(dir, "verdict.yaml")
				if err := os.WriteFile(path, []byte(tt.content), 0o644); err != nil {
					return nil, err
				}
				got, found, err := ReadArbiterVerdict(path)
				if err != nil {
					return found, err
				}
				if !found {
					return found, errors.New("verdict reported absent")
				}
				return got, nil
			},
			want: tt.want,
		}
		if tt.wantErr != "" {
			row.want = false
		}
		rows = append(rows, row)
	}
	return append(rows, arbiterRow{
		name: "ReadArbiterVerdict of an absent file",
		call: func(_ *testing.T, dir string) (any, error) {
			_, found, err := ReadArbiterVerdict(filepath.Join(dir, "verdict.yaml"))
			return found, err
		},
		want: false,
	})
}
