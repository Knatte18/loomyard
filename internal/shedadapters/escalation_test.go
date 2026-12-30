// escalation_test.go covers the escalation record over a temp run directory.

package shedadapters

import (
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins the escalation record's round trip: cause, notice, brief body, an empty brief, and no notice file for an empty notice
func TestEscalation_RoundTrip(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		cause  EscalationCause
		brief  string
		notice string
		// wantBody is the brief after the frontmatter is stripped.
		wantBody string
	}{
		{"circling", EscalationCircling, "the brief body\n", "parent: read the brief", "the brief body"},
		{"empty brief stays readable", EscalationBudget, "", "notice", ""},
		{"empty notice writes no notice file", EscalationCircling, "brief", "", "brief"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tt.notice == "" {
				// A notice an earlier attempt at the round left behind.
				if err := os.WriteFile(parentNoticePath(dir, 3), []byte("stale"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := writeEscalation(dir, 3, tt.cause, tt.brief, tt.notice, escalationState{}); err != nil {
				t.Fatalf("writeEscalation(%q) = %v; want nil", tt.cause, err)
			}

			gotCause, gotNotice, exists, err := readEscalation(dir, 3)
			if err != nil {
				t.Fatalf("readEscalation(%q) error = %v; want nil", tt.cause, err)
			}
			if !exists {
				t.Errorf("readEscalation(%q) exists = false; want true", tt.cause)
			}
			if gotCause != tt.cause {
				t.Errorf("readEscalation cause = %q; want %q", gotCause, tt.cause)
			}
			if gotNotice != tt.notice {
				t.Errorf("readEscalation notice = %q; want %q", gotNotice, tt.notice)
			}

			raw, err := os.ReadFile(escalationPath(dir, 3))
			if err != nil {
				t.Fatalf("ReadFile(escalation) = %v; want nil", err)
			}
			if got := frontmatterProse(raw); got != tt.wantBody {
				t.Errorf("escalation body = %q; want %q", got, tt.wantBody)
			}
			if tt.notice == "" {
				if _, err := os.Stat(parentNoticePath(dir, 3)); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("Stat(parent notice) error = %v; want fs.ErrNotExist", err)
				}
			}
		})
	}

	t.Run("a failed notice write leaves the round to be escalated again", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.Mkdir(parentNoticePath(dir, 3), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := writeEscalation(dir, 3, EscalationCircling, "brief", "notice", escalationState{}); err == nil {
			t.Fatal("writeEscalation() over an unwritable notice = nil; want an error")
		}
		if _, err := os.Stat(escalationPath(dir, 3)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Stat(escalation) error = %v; want fs.ErrNotExist, since a standing record is never escalated again", err)
		}
	})
}
