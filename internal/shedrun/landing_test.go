// landing_test.go round-trips the landing record and the index row through their writers, reader and parser.

package shedrun

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLandingRecords pins the kept landing records.
// A landing record reads back as written, and an absent one reads as not found.
// The index row parses back to the row written, and a second identical write leaves the same bytes.
// A row with an unknown key parses.
func TestLandingRecords(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	row := IndexRow{
		Slug: "keep-runs", Handle: "h12", Title: "Keep runs", Recipe: "beam", ParentBranch: "main",
		LandingCommit: "abc123", LandingTime: "2026-12-02T10:00:00Z", PullRequestURL: "https://example.test/pr/7",
		DriftVerdict: "pass", KeptRecords: []string{"_lym/kept/landing.json"},
	}
	noLanding := IndexRow{Slug: "empty", Recipe: "beam", ParentBranch: "main", NoLanding: "no net change", KeptRecords: []string{}}

	tests := []struct {
		name string
		run  func(t *testing.T, dir string)
	}{
		{"LandingRecord_RoundTrips", func(t *testing.T, dir string) {
			want := LandingRecord{KeptTip: "tip2", FirstTip: "tip1", LandingCommit: "land1"}
			if err := WriteLandingRecord(dir, want); err != nil {
				t.Fatalf("WriteLandingRecord() error: %v", err)
			}
			got, found, err := ReadLandingRecord(dir)
			if err != nil || !found || got != want {
				t.Errorf("ReadLandingRecord() = %+v, %v, %v; want %+v, true, nil", got, found, err, want)
			}
		}},
		{"LandingRecord_AbsentIsNotFound", func(t *testing.T, dir string) {
			got, found, err := ReadLandingRecord(dir)
			if err != nil || found || got != (LandingRecord{}) {
				t.Errorf("ReadLandingRecord() = %+v, %v, %v; want zero, false, nil", got, found, err)
			}
		}},
		{"IndexRow_ParsesWhatWasWritten", func(t *testing.T, dir string) {
			for _, want := range []IndexRow{row, noLanding} {
				if err := WriteIndexRow(dir, want); err != nil {
					t.Fatalf("WriteIndexRow() error: %v", err)
				}
				data, err := os.ReadFile(filepath.Join(dir, "index-row.json"))
				if err != nil {
					t.Fatalf("read index row: %v", err)
				}
				got, err := ParseIndexRow(data)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("ParseIndexRow() = %+v, %v; want %+v", got, err, want)
				}
			}
		}},
		{"IndexRow_SecondIdenticalWriteKeepsBytes", func(t *testing.T, dir string) {
			file := filepath.Join(dir, "index-row.json")
			if err := WriteIndexRow(dir, row); err != nil {
				t.Fatalf("WriteIndexRow() error: %v", err)
			}
			first, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("read index row: %v", err)
			}
			if err := WriteIndexRow(dir, row); err != nil {
				t.Fatalf("second WriteIndexRow() error: %v", err)
			}
			second, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("read index row again: %v", err)
			}
			if string(first) != string(second) {
				t.Errorf("rewritten index row = %s; want the bytes %s", second, first)
			}
		}},
		{"IndexRow_UnknownKeyIsAccepted", func(t *testing.T, dir string) {
			data := `{"slug":"s","handle":"h","title":"t","recipe":"beam","parent_branch":"main","future_key":"x","kept_records":[]}`
			got, err := ParseIndexRow([]byte(data))
			want := IndexRow{Slug: "s", Handle: "h", Title: "t", Recipe: "beam", ParentBranch: "main", KeptRecords: []string{}}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("ParseIndexRow() = %+v, %v; want %+v", got, err, want)
			}
		}},
		{"Rels_AreSlashSeparated", func(t *testing.T, dir string) {
			if got := LandingRecordRel(); got != "_lym/kept/landing.json" {
				t.Errorf("LandingRecordRel() = %q; want %q", got, "_lym/kept/landing.json")
			}
			if got := IndexRowRel(); got != "_lym/kept/index-row.json" {
				t.Errorf("IndexRowRel() = %q; want %q", got, "_lym/kept/index-row.json")
			}
			if _, err := ParseIndexRow([]byte("{")); err == nil || !strings.Contains(err.Error(), "index row") {
				t.Errorf("ParseIndexRow(bad) error = %v; want one naming the index row", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t, filepath.Join(t.TempDir(), "kept"))
		})
	}
}
