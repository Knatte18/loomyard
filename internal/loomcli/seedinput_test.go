package loomcli

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestResolveParentBranch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		recorded    fabriclayout.Origin
		found       bool
		parentFlag  string
		wantParent  string
		wantWrite   bool
		wantErr     bool
		wantErrText []string
	}{
		{
			name:       "RecordPresent_NonEmpty_NoFlag",
			recorded:   fabriclayout.Origin{ParentBranch: "main"},
			found:      true,
			parentFlag: "",
			wantParent: "main",
			wantWrite:  false,
		},
		{
			name:       "RecordPresent_MatchesFlag",
			recorded:   fabriclayout.Origin{ParentBranch: "main"},
			found:      true,
			parentFlag: "main",
			wantParent: "main",
			wantWrite:  false,
		},
		{
			name:        "RecordPresent_DisagreesWithFlag",
			recorded:    fabriclayout.Origin{ParentBranch: "main"},
			found:       true,
			parentFlag:  "develop",
			wantErr:     true,
			wantErrText: []string{"main", "develop"},
		},
		{
			name:       "NoRecord_WithFlag",
			recorded:   fabriclayout.Origin{},
			found:      false,
			parentFlag: "main",
			wantParent: "main",
			wantWrite:  true,
		},
		{
			name:        "NoRecord_NoFlag",
			recorded:    fabriclayout.Origin{},
			found:       false,
			parentFlag:  "",
			wantErr:     true,
			wantErrText: []string{"--parent"},
		},
		{
			name:       "RecordPresentButEmpty_WithFlag",
			recorded:   fabriclayout.Origin{ParentBranch: ""},
			found:      true,
			parentFlag: "main",
			wantParent: "main",
			wantWrite:  true,
		},
		{
			name:        "RecordPresentButEmpty_NoFlag",
			recorded:    fabriclayout.Origin{ParentBranch: ""},
			found:       true,
			parentFlag:  "",
			wantErr:     true,
			wantErrText: []string{"--parent"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotParent, gotWrite, err := resolveParentBranch(tt.recorded, tt.found, tt.parentFlag)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("resolveParentBranch(%+v, %v, %q) = nil error; want error", tt.recorded, tt.found, tt.parentFlag)
				}
				for _, want := range tt.wantErrText {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("resolveParentBranch(%+v, %v, %q) error = %q; want it to contain %q", tt.recorded, tt.found, tt.parentFlag, err.Error(), want)
					}
				}
				return
			}

			if err != nil {
				t.Fatalf("resolveParentBranch(%+v, %v, %q) unexpected error: %v", tt.recorded, tt.found, tt.parentFlag, err)
			}
			if gotParent != tt.wantParent {
				t.Errorf("resolveParentBranch(%+v, %v, %q) parent = %q; want %q", tt.recorded, tt.found, tt.parentFlag, gotParent, tt.wantParent)
			}
			if gotWrite != tt.wantWrite {
				t.Errorf("resolveParentBranch(%+v, %v, %q) write = %v; want %v", tt.recorded, tt.found, tt.parentFlag, gotWrite, tt.wantWrite)
			}
		})
	}
}

func TestResolveLandingParent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		recorded    fabriclayout.Origin
		found       bool
		taskBranch  string
		wantParent  string
		wantErr     bool
		wantErrText []string
	}{
		{
			name:        "Unrecorded",
			recorded:    fabriclayout.Origin{},
			found:       false,
			taskBranch:  "task/foo",
			wantErr:     true,
			wantErrText: []string{"--parent"},
		},
		{
			name:        "RecordedParentEqualsTaskBranch",
			recorded:    fabriclayout.Origin{ParentBranch: "task/foo"},
			found:       true,
			taskBranch:  "task/foo",
			wantErr:     true,
			wantErrText: []string{"task/foo", "own branch"},
		},
		{
			name:       "OrdinaryRecordedParent",
			recorded:   fabriclayout.Origin{ParentBranch: "main"},
			found:      true,
			taskBranch: "task/foo",
			wantParent: "main",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotParent, err := resolveLandingParent(tt.recorded, tt.found, tt.taskBranch)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("resolveLandingParent(%+v, %v, %q) = nil error; want error", tt.recorded, tt.found, tt.taskBranch)
				}
				for _, want := range tt.wantErrText {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("resolveLandingParent(%+v, %v, %q) error = %q; want it to contain %q", tt.recorded, tt.found, tt.taskBranch, err.Error(), want)
					}
				}
				return
			}

			if err != nil {
				t.Fatalf("resolveLandingParent(%+v, %v, %q) unexpected error: %v", tt.recorded, tt.found, tt.taskBranch, err)
			}
			if gotParent != tt.wantParent {
				t.Errorf("resolveLandingParent(%+v, %v, %q) parent = %q; want %q", tt.recorded, tt.found, tt.taskBranch, gotParent, tt.wantParent)
			}
		})
	}
}

//testtiming:keep pins seedSlug returning the worktree name unchanged and empty for an empty name; the covering test reaches it without asserting the result
func TestSeedSlug(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name         string
		worktreeName string
		wantSlug     string
	}{
		{"OrdinarySlug", "loom-session-bootstrap", "loom-session-bootstrap"},
		{"Empty", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := seedSlug(tt.worktreeName)
			if got != tt.wantSlug {
				t.Errorf("seedSlug(%q) = %q; want %q", tt.worktreeName, got, tt.wantSlug)
			}
		})
	}
}
