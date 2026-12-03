// removefields_test.go covers removeFields, the pure mapping from a RemoveResult and the composite's SessionResult.
// The checks cover the `lym fabric remove` envelope fields it produces:
// the warp-branch keys, the teardown keys, the conditional keys absent when empty, and the unchanged existing ones.

package fabriccli

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRemoveFields(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		result  fabriclayout.RemoveResult
		session pairteardown.SessionResult
		warning string
		// wantFields are keys that must be present with exactly this value.
		wantFields map[string]any
		// wantAbsent are keys that must not be present.
		wantAbsent []string
		// wantKeyCount, when non-zero, is the exact number of keys.
		wantKeyCount int
		// wantEnded is the exact ended_processes list; nil means an empty list.
		wantEnded []map[string]any
	}{
		{
			name:       "CodeBranchDeleted",
			result:     fabriclayout.RemoveResult{Slug: "s", CodeBranchDeleted: true},
			wantFields: map[string]any{"code_branch_deleted": true},
			wantAbsent: []string{"code_branch_kept_reason"},
		},
		{
			name:   "WarpBranchKept",
			result: fabriclayout.RemoveResult{Slug: "s", CodeBranchKeptReason: "unmerged commits"},
			wantFields: map[string]any{
				"code_branch_deleted":     false,
				"code_branch_kept_reason": "unmerged commits",
			},
		},
		{
			name: "ExistingKeysUnchanged",
			result: fabriclayout.RemoveResult{
				Slug:                "s",
				Path:                "/p",
				LinksRemoved:        2,
				RemoteBranchDeleted: true,
				RemoteBranchError:   "boom",
				RemoteSkippedReason: "no origin",
			},
			wantFields: map[string]any{
				"slug":                  "s",
				"path":                  "/p",
				"links_removed":         2,
				"remote_branch_deleted": true,
				"remote_branch_error":   "boom",
				"remote_skipped_reason": "no origin",
			},
		},
		{
			name: "TeardownKeys",
			result: fabriclayout.RemoveResult{
				Slug:                       "s",
				Steps:                      []string{"a", "b"},
				Finished:                   true,
				StrayPath:                  "/stray",
				StrayPathDeleted:           true,
				RemoteCodeBranchDeleted:    true,
				RemoteCodeBranchKeptReason: "not landed",
			},
			session: pairteardown.SessionResult{Ended: true, AbandonedSession: "other"},
			wantFields: map[string]any{
				"finished":                       true,
				"stray_path":                     "/stray",
				"stray_path_deleted":             true,
				"remote_code_branch_deleted":     true,
				"remote_code_branch_kept_reason": "not landed",
				"session_ended":                  true,
				"abandoned_session":              "other",
			},
		},
		{
			name:   "OwnBranchKeys",
			result: fabriclayout.RemoveResult{Slug: "s", OwnBranch: "s", OwnBranchKeptReason: "unlanded", OwnSiblingBranchKeptReason: "checked out"},
			wantFields: map[string]any{
				"own_branch":                     "s",
				"own_branch_kept_reason":         "unlanded",
				"own_sibling_branch_kept_reason": "checked out",
			},
		},
		{
			name:       "RemoteBranchKeptReason",
			result:     fabriclayout.RemoveResult{Slug: "s", RemoteBranchKeptReason: "kept: moved"},
			wantFields: map[string]any{"remote_branch_kept_reason": "kept: moved"},
		},
		{
			name:       "OriginArchiveTag",
			result:     fabriclayout.RemoveResult{Slug: "s", OriginArchiveTag: "archive/s/abc123"},
			wantFields: map[string]any{"origin_archive_tag": "archive/s/abc123"},
		},
		{
			name:       "RemoteHandedOff",
			result:     fabriclayout.RemoveResult{Slug: "s", RemoteHandedOff: true},
			wantFields: map[string]any{"remote_handed_off": true},
		},
		{
			name:       "WarningNamesTheBattenFollowUp",
			result:     fabriclayout.RemoveResult{Slug: "s"},
			warning:    "the batten run of s still stands; then run `lym batten cancel s --remove`",
			wantFields: map[string]any{"warning": "the batten run of s still stands; then run `lym batten cancel s --remove`"},
		},
		{
			name:   "EndedProcessesListed",
			result: fabriclayout.RemoveResult{Slug: "s"},
			session: pairteardown.SessionResult{EndedProcesses: []runproc.Ended{
				{PID: 11, Role: runproc.RoleDriver},
				{PID: 12, Role: "descendant of " + runproc.RoleLoop},
			}},
			wantEnded: []map[string]any{
				{"pid": 11, "role": runproc.RoleDriver},
				{"pid": 12, "role": "descendant of " + runproc.RoleLoop},
			},
		},
		{
			name:   "ConditionalKeysAbsentWhenEmpty",
			result: fabriclayout.RemoveResult{Slug: "s"},
			wantAbsent: []string{
				"stray_path", "stray_path_deleted", "abandoned_session", "remote_branch_kept_reason", "remote_code_branch_kept_reason", "code_branch_kept_reason",
				"origin_archive_tag", "remote_handed_off", "warning", "own_branch", "own_branch_kept_reason", "own_sibling_branch_kept_reason",
			},
			// The always-present key set: the existing keys plus steps, finished, remote_code_branch_deleted, session_ended and ended_processes.
			wantKeyCount: 7 + 5,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := removeFields(tt.result, tt.session, tt.warning)

			for key, want := range tt.wantFields {
				got, present := f[key]
				if !present || got != want {
					t.Errorf("%s = %v (present %v), want %v", key, got, present, want)
				}
			}
			for _, key := range tt.wantAbsent {
				if _, present := f[key]; present {
					t.Errorf("%s present although empty: %v", key, f)
				}
			}
			steps, ok := f["steps"].([]string)
			if !ok || steps == nil || len(steps) != len(tt.result.Steps) {
				t.Errorf("steps = %#v, want a non-nil array of %d entries", f["steps"], len(tt.result.Steps))
			}
			wantEnded := tt.wantEnded
			if wantEnded == nil {
				wantEnded = []map[string]any{}
			}
			if got := f["ended_processes"]; !reflect.DeepEqual(got, wantEnded) {
				t.Errorf("ended_processes = %#v, want %#v", got, wantEnded)
			}
			if tt.wantKeyCount != 0 && len(f) != tt.wantKeyCount {
				t.Errorf("key count = %d, want %d: %v", len(f), tt.wantKeyCount, f)
			}
		})
	}
}
