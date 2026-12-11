// arbiter_test.go — untagged Tier-1 tests for the arbiter's record readers and writers, over temp directories.

package loomengine

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestIsArbiterStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := IsArbiterStrand(tt.name); got != tt.want {
				t.Errorf("IsArbiterStrand(%q) = %v; want %v", tt.name, got, tt.want)
			}
		})
	}
}

// TestSettlementEventDraft pins that only the arbiter's own re-step and lym's landing re-run carry the lym-settle class.
func TestSettlementEventDraft(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name          string
		record        sheddriver.SettleRecord
		wantActor     string
		wantLymSettle bool
	}{
		{"ArbiterRestep", sheddriver.SettleRecord{Settler: shedrun.SettlerArbiter, Action: shedrun.SettleRestep}, "arbiter", true},
		{"ArbiterSpawn", sheddriver.SettleRecord{Settler: shedrun.SettlerArbiter, Action: shedrun.SettleSpawn}, "arbiter", false},
		{"TacklerRestep", sheddriver.SettleRecord{Settler: shedrun.SettlerTackler, Action: shedrun.SettleRestep}, "tackler", false},
		{"GoRuleRestep", sheddriver.SettleRecord{Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep}, "go-rule", false},
		{"LandingRerun", sheddriver.SettleRecord{Settler: shedrun.SettlerGoRule, Action: shedrun.SettleLandingRerun}, "lym", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			draft := SettlementEventDraft("task-a", tt.record)
			if draft.Actor != tt.wantActor {
				t.Errorf("SettlementEventDraft().Actor = %q; want %q", draft.Actor, tt.wantActor)
			}
			if tt.wantLymSettle && draft.Class != hubevents.ClassLymSettle {
				t.Errorf("SettlementEventDraft().Class = %q; want %q", draft.Class, hubevents.ClassLymSettle)
			}
			if !tt.wantLymSettle && draft.Class != "" {
				t.Errorf("SettlementEventDraft().Class = %q; want none", draft.Class)
			}
		})
	}
}

// TestSettleEventDraft pins that a call from an arbiter strand names the arbiter as its actor with the lym-settle class.
// Any other caller keeps its own name and takes no class.
// It sets the strand name in the process environment, so it does not run in parallel.
func TestSettleEventDraft(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name          string
		strand        string
		wantActor     string
		wantLymSettle bool
	}{
		{"ArbiterStrand", "lym:slug:arbiter", ArbiterRole, true},
		{"NumberedArbiterStrand", "lym:slug:arbiter-2", ArbiterRole, true},
		{"DriverStrand", "lym:slug:driver", "lym:slug:driver", false},
		{"NoStrand", "", hubevents.ActorOperator, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(agentname.StrandNameEnv, tt.strand)
			draft := SettleEventDraft("task-a", "circling accept", "the finding is wrong")
			if draft.Actor != tt.wantActor {
				t.Errorf("SettleEventDraft().Actor = %q; want %q", draft.Actor, tt.wantActor)
			}
			if tt.wantLymSettle && draft.Class != hubevents.ClassLymSettle {
				t.Errorf("SettleEventDraft().Class = %q; want %q", draft.Class, hubevents.ClassLymSettle)
			}
			if !tt.wantLymSettle && draft.Class != "" {
				t.Errorf("SettleEventDraft().Class = %q; want none", draft.Class)
			}
		})
	}
}

// TestArbiterAttempts pins attempt write and read, where the directory is filled in and never serialized.
// It also pins listing in attempt order and that an absent directory lists none.
// A subdirectory with no attempt.json is refused by name.
// A rewrite replaces attempt.json with a new file instead of rewriting it in place.
func TestArbiterAttempts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	attempt := func(n int) ArbiterAttempt {
		return ArbiterAttempt{
			Number:       n,
			StopKey:      sheddriver.StopKey{CurrentProducer: "B", HistoryLength: n, State: "blocked"},
			PauseBefore:  "C",
			PauseAfter:   "A",
			SpawnedAt:    time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
			Deadline:     time.Date(2026, 1, 2, 3, 34, 5, 0, time.UTC),
			StrandGUID:   "guid",
			EnvelopePath: "/e",
			ReportPath:   "/r",
		}
	}

	t.Run("round trip fills Dir and serializes no Dir", func(t *testing.T) {
		t.Parallel()
		dir := filepath.Join(t.TempDir(), "attempt-1")
		if err := WriteArbiterAttempt(dir, attempt(1)); err != nil {
			t.Fatalf("WriteArbiterAttempt = %v; want nil", err)
		}
		got, err := ReadArbiterAttempt(dir)
		if err != nil {
			t.Fatalf("ReadArbiterAttempt = _, %v; want nil", err)
		}
		want := attempt(1)
		want.Dir = dir
		if !reflect.DeepEqual(got, want) {
			t.Errorf("ReadArbiterAttempt = %+v; want %+v", got, want)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "attempt.json"))
		if err != nil || strings.Contains(string(raw), dir) {
			t.Errorf("attempt.json = %q, %v; want a file that does not carry the directory", raw, err)
		}
	})

	t.Run("a rewrite swaps in a new attempt.json and reads back the new deadline", func(t *testing.T) {
		t.Parallel()
		dir := filepath.Join(t.TempDir(), "attempt-1")
		path := filepath.Join(dir, "attempt.json")
		if err := WriteArbiterAttempt(dir, attempt(1)); err != nil {
			t.Fatalf("WriteArbiterAttempt = %v; want nil", err)
		}
		// A path stat on Windows reads the file ID only when compared, after the swap,
		// so the ID is read through a handle, closed before the swap.
		record, err := os.Open(path)
		if err != nil {
			t.Fatalf("open attempt.json: %v", err)
		}
		before, err := record.Stat()
		record.Close()
		if err != nil {
			t.Fatalf("stat attempt.json: %v", err)
		}
		extended := attempt(1)
		extended.Deadline = extended.Deadline.Add(time.Hour)
		if err := WriteArbiterAttempt(dir, extended); err != nil {
			t.Fatalf("WriteArbiterAttempt(extended) = %v; want nil", err)
		}
		after, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat rewritten attempt.json: %v", err)
		}
		if os.SameFile(before, after) {
			t.Errorf("WriteArbiterAttempt rewrote attempt.json in place; want a new file swapped in")
		}
		got, err := ReadArbiterAttempt(dir)
		if err != nil || !got.Deadline.Equal(extended.Deadline) {
			t.Errorf("ReadArbiterAttempt deadline = %v, %v; want %v", got.Deadline, err, extended.Deadline)
		}
	})

	t.Run("list sorts by number, ignores files and lists none for an absent directory", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "arbiter")
		if got, err := ListArbiterAttempts(root); err != nil || got != nil {
			t.Errorf("ListArbiterAttempts(absent) = %v, %v; want nil, nil", got, err)
		}
		for _, n := range []int{10, 2, 1} {
			if err := WriteArbiterAttempt(filepath.Join(root, "attempt-"+strconv.Itoa(n)), attempt(n)); err != nil {
				t.Fatalf("WriteArbiterAttempt(%d) = %v", n, err)
			}
		}
		if err := os.WriteFile(filepath.Join(root, "stray.txt"), nil, 0o644); err != nil {
			t.Fatalf("write stray file: %v", err)
		}
		got, err := ListArbiterAttempts(root)
		if err != nil {
			t.Fatalf("ListArbiterAttempts = _, %v; want nil", err)
		}
		var numbers []int
		for _, a := range got {
			numbers = append(numbers, a.Number)
		}
		if !reflect.DeepEqual(numbers, []int{1, 2, 10}) {
			t.Errorf("ListArbiterAttempts numbers = %v; want [1 2 10]", numbers)
		}
	})

	t.Run("a subdirectory without attempt.json is refused by name", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "arbiter")
		if err := os.MkdirAll(filepath.Join(root, "attempt-1"), 0o755); err != nil {
			t.Fatalf("create attempt directory: %v", err)
		}
		if _, err := ListArbiterAttempts(root); err == nil || !strings.Contains(err.Error(), "attempt-1") {
			t.Errorf("ListArbiterAttempts = _, %v; want an error naming attempt-1", err)
		}
	})

	t.Run("ParseArbiterAttemptDir reads tolerantly and names the failing file", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name         string
			files        map[string][]byte
			wantNumber   int
			wantVerdict  string
			wantNoVerdct bool
			wantApplied  bool
			wantErr      string
		}{
			{
				name: "resume verdict with an unknown key and the applied mark",
				files: map[string][]byte{
					"attempt.json": []byte(`{"number":2}`),
					"verdict.yaml": []byte("verdict: resume\nreason: r\nbogus: x\n"),
					"applied":      nil,
					"prompt.md":    []byte("ignored"),
				},
				wantNumber:  2,
				wantVerdict: ArbiterVerdictResume,
				wantApplied: true,
			},
			{
				name:         "no verdict",
				files:        map[string][]byte{"attempt.json": []byte(`{"number":3}`)},
				wantNumber:   3,
				wantNoVerdct: true,
			},
			{
				name:         "attempt.json with an unknown key",
				files:        map[string][]byte{"attempt.json": []byte(`{"number":4,"bogus":true}`)},
				wantNumber:   4,
				wantNoVerdct: true,
			},
			{name: "missing attempt.json", files: map[string][]byte{}, wantErr: "attempt.json"},
			{name: "undecodable attempt.json", files: map[string][]byte{"attempt.json": []byte("{")}, wantErr: "attempt.json"},
			{
				name:    "undecodable verdict.yaml",
				files:   map[string][]byte{"attempt.json": []byte(`{"number":1}`), "verdict.yaml": []byte("verdict: [")},
				wantErr: "verdict.yaml",
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				got, err := ParseArbiterAttemptDir(tc.files)
				if tc.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Fatalf("ParseArbiterAttemptDir = _, %v; want an error naming %s", err, tc.wantErr)
					}
					return
				}
				if err != nil {
					t.Fatalf("ParseArbiterAttemptDir = _, %v; want nil", err)
				}
				if got.Attempt.Number != tc.wantNumber || got.Applied != tc.wantApplied {
					t.Errorf("ParseArbiterAttemptDir = %+v; want number %d, applied %v", got, tc.wantNumber, tc.wantApplied)
				}
				if tc.wantNoVerdct != (got.Verdict == nil) || (got.Verdict != nil && got.Verdict.Verdict != tc.wantVerdict) {
					t.Errorf("ParseArbiterAttemptDir verdict = %+v; want %q (nil %v)", got.Verdict, tc.wantVerdict, tc.wantNoVerdct)
				}
			})
		}
	})
}

// TestReadArbiterVerdict pins both valid shapes, an absent file, and each refusal.
func TestReadArbiterVerdict(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "verdict.yaml")
			if err := os.WriteFile(path, []byte(tt.content), 0o644); err != nil {
				t.Fatalf("write verdict: %v", err)
			}
			got, found, err := ReadArbiterVerdict(path)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || found {
					t.Errorf("ReadArbiterVerdict = _, %v, %v; want a refusal containing %q", found, err, tt.wantErr)
				}
				return
			}
			if err != nil || !found || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ReadArbiterVerdict = %+v, %v, %v; want %+v, true, nil", got, found, err, tt.want)
			}
		})
	}

	t.Run("absent file", func(t *testing.T) {
		t.Parallel()
		if _, found, err := ReadArbiterVerdict(filepath.Join(t.TempDir(), "verdict.yaml")); found || err != nil {
			t.Errorf("ReadArbiterVerdict(absent) = _, %v, %v; want false, nil", found, err)
		}
	})
}

// TestArbiterJSONRecords pins the envelope and marker round trip, and that an absent file reports found false.
// It also pins that an unparseable file is an error.
func TestArbiterJSONRecords(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	envelope := ArbiterEnvelope{Verdict: "resume", Reason: "r", Goto: "B", Verbs: []string{"v"}, Attempt: 2, AttemptDir: "/d", VerdictPath: "/d/verdict.yaml", Relaunch: "lym loom ..."}
	marker := ArbiterMarker{Attempt: 2, StrandGUID: "guid", Deadline: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	tests := []struct {
		name  string
		write func(path string) error
		read  func(path string) (any, bool, error)
		want  any
	}{
		{
			name:  "envelope",
			write: func(path string) error { return WriteArbiterEnvelope(path, envelope) },
			read:  func(path string) (any, bool, error) { return ReadArbiterEnvelope(path) },
			want:  envelope,
		},
		{
			name:  "marker",
			write: func(path string) error { return WriteArbiterMarker(path, marker) },
			read:  func(path string) (any, bool, error) { return ReadArbiterMarker(path) },
			want:  marker,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "nested", "record.json")
			if _, found, err := tt.read(path); found || err != nil {
				t.Errorf("read(absent) = _, %v, %v; want false, nil", found, err)
			}
			if err := tt.write(path); err != nil {
				t.Fatalf("write = %v; want nil", err)
			}
			if got, found, err := tt.read(path); err != nil || !found || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("read = %+v, %v, %v; want %+v, true, nil", got, found, err, tt.want)
			}
			if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
				t.Fatalf("corrupt record: %v", err)
			}
			if _, _, err := tt.read(path); err == nil {
				t.Error("read(unparseable) = nil error; want an error")
			}
		})
	}
}

// TestArbiterAppliedAndMarkerRemoval pins the applied mark's absence and presence.
// It also pins that removing an absent marker is not an error.
func TestArbiterAppliedAndMarkerRemoval(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "attempt-1")
	if applied, err := ArbiterApplied(dir); applied || err != nil {
		t.Errorf("ArbiterApplied(absent) = %v, %v; want false, nil", applied, err)
	}
	if err := MarkArbiterApplied(dir); err != nil {
		t.Fatalf("MarkArbiterApplied = %v; want nil", err)
	}
	if applied, err := ArbiterApplied(dir); !applied || err != nil {
		t.Errorf("ArbiterApplied = %v, %v; want true, nil", applied, err)
	}

	path := filepath.Join(t.TempDir(), "arbiter-inflight.json")
	if err := RemoveArbiterMarker(path); err != nil {
		t.Errorf("RemoveArbiterMarker(absent) = %v; want nil", err)
	}
	if err := WriteArbiterMarker(path, ArbiterMarker{Attempt: 1}); err != nil {
		t.Fatalf("WriteArbiterMarker = %v; want nil", err)
	}
	if err := RemoveArbiterMarker(path); err != nil {
		t.Fatalf("RemoveArbiterMarker = %v; want nil", err)
	}
	if _, found, err := ReadArbiterMarker(path); found || err != nil {
		t.Errorf("ReadArbiterMarker after removal = _, %v, %v; want false, nil", found, err)
	}
}

// TestArbiterPaths pins the four file names inside an attempt directory.
func TestArbiterPaths(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := filepath.Join("a", "attempt-1")
	for got, want := range map[string]string{
		ArbiterPromptPath(dir):   "prompt.md",
		ArbiterVerdictPath(dir):  "verdict.yaml",
		ArbiterEnvelopePath(dir): "envelope.json",
		ArbiterAppliedPath(dir):  "applied",
	} {
		if got != filepath.Join(dir, want) {
			t.Errorf("path = %q; want %q under the attempt directory", got, want)
		}
	}
}
