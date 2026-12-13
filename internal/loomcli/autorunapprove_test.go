// autorunapprove_test.go covers the autorun-approve verb's refusals and the approval record it writes.

package loomcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAutorunApproveVerb pins the verb's outcomes.
// It is refused inside a tent, in an agent session and over uncommitted paths.
// It approves the autorun files the worktree holds at the head, and records nothing for none.
func TestAutorunApproveVerb(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		tented   bool
		strand   string
		dirty    []string
		changed  []string
		wantCode int
		// wantRecord is the approval the record holds afterwards, nil for no record.
		wantRecord *landingshed.AutorunApproval
		wantError  string
	}{
		{name: "RefusedInsideATent", tented: true, changed: []string{".envrc"}, wantCode: 1, wantError: autorunApproveRefusedInTent},
		{name: "RefusedInAnAgentSession", strand: "loom:orch", changed: []string{".envrc"}, wantCode: 1, wantError: fmt.Sprintf(autorunApproveRefusedInAgentSession, "loom:orch")},
		{name: "RefusedWithUncommittedPaths", dirty: []string{".envrc"}, changed: []string{".envrc"}, wantCode: 1, wantError: "loom: autorun-approve: the task worktree has uncommitted paths: .envrc, and the approval covers the committed head; way forward: commit or discard them in the task worktree, then run lym loom autorun-approve again"},
		{name: "ApprovesThePresentAutorunFiles", changed: []string{".envrc", ".idea/gone.xml", "main.go"}, wantRecord: &landingshed.AutorunApproval{TaskHead: "head1", Paths: []string{".envrc"}}},
		{name: "NoAutorunFileRecordsNothing", changed: []string{"main.go"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			worktree := t.TempDir()
			if err := os.WriteFile(filepath.Join(worktree, ".envrc"), []byte("run\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			recordDir := t.TempDir()
			recordPath, lockPath := filepath.Join(recordDir, "approval.json"), filepath.Join(recordDir, "approval.lock")
			var out bytes.Buffer
			code := autorunApproveVerb(&out, autorunApproveSeams{
				tented:       tt.tented,
				strand:       tt.strand,
				worktreeRoot: worktree,
				dirty:        func() ([]string, error) { return tt.dirty, nil },
				taskHead:     func() (string, error) { return "head1", nil },
				branchPoint:  func() (string, error) { return "base1", nil },
				changed: func(from, to string) ([]string, error) {
					if from != "base1" || to != "head1" {
						t.Errorf("changed(%q, %q); want the change from base1 to head1", from, to)
					}
					return tt.changed, nil
				},
				record: func() (string, string, error) { return recordPath, lockPath, nil },
			})
			if code != tt.wantCode {
				t.Errorf("autorunApproveVerb() = %d; want %d; output %s", code, tt.wantCode, out.String())
			}
			if tt.wantError != "" {
				var envelope struct {
					Error string `json:"error"`
				}
				if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
					t.Fatalf("decode %q: %v", out.String(), err)
				}
				if envelope.Error != tt.wantError {
					t.Errorf("error = %q; want %q", envelope.Error, tt.wantError)
				}
			}
			got, found, err := landingshed.ReadAutorunApproval(recordPath, lockPath)
			if err != nil {
				t.Fatalf("ReadAutorunApproval: %v", err)
			}
			switch {
			case tt.wantRecord == nil && found:
				t.Errorf("approval record = %+v; want none", got)
			case tt.wantRecord != nil && !reflect.DeepEqual(got, *tt.wantRecord):
				t.Errorf("approval record = %+v (found %v); want %+v", got, found, *tt.wantRecord)
			}
		})
	}
}
