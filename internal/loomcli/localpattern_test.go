// localpattern_test.go covers which PATTERN changes a decision record declares for the heddle store.

package loomcli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDeclaredLocalPatternChanges(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const section = "# Record\n\n## PATTERN changes\n\n"
	tests := []struct {
		name string
		// record is the decision record's text, empty for none.
		record string
		// committed is the worktree's PATTERN.md, empty for none.
		committed string
		// local is the worktree's PATTERN.local.md, empty for none.
		local         string
		want          []heddleengine.PatternChange
		wantCommitted bool
		wantErr       string
	}{
		{name: "NoRecord"},
		{name: "NoDeclaredChange", record: "# Record\n"},
		{
			name:   "ChangedAndAddedEntries",
			record: section + "- `PATTERN-a` — changes: New a.\n- `PATTERN-new` — adds: Added. — added after Discussion (parent, 2026-12-16)\n",
			want:   []heddleengine.PatternChange{{ID: "PATTERN-a", Rule: "New a."}, {ID: "PATTERN-new", Rule: "Added."}},
		},
		{
			name:   "EditedBackgroundLeavesTheRuleAlone",
			record: section + "- `PATTERN-a` — background: \"- Old \\\"a\\\".\\n\" → \"- New a.\\n\"\n",
			want:   []heddleengine.PatternChange{{ID: "PATTERN-a", OldBackground: "- Old \"a\".\n", NewBackground: "- New a.\n"}},
		},
		{
			name:   "RemovedEntry",
			record: section + "- `PATTERN-a` — removes\n",
			want:   []heddleengine.PatternChange{{ID: "PATTERN-a", Remove: true}},
		},
		{
			name:          "CommittedFormBesideTheLocalFormKeepsTheChanges",
			record:        section + "- `PATTERN-b` — changes: New b.\n",
			committed:     "- `PATTERN-a` — Old a.\n",
			local:         "# Local PATTERN entries\n\n- `PATTERN-b` — Old b.\n",
			want:          []heddleengine.PatternChange{{ID: "PATTERN-b", Rule: "New b."}},
			wantCommitted: true,
		},
		{
			name:          "CommittedFormAloneDeclaresNothing",
			record:        section + "- `PATTERN-a` — changes: New a.\n",
			committed:     "- `PATTERN-a` — Old a.\n",
			wantCommitted: true,
		},
		{name: "MalformedSection", record: section + "- nonsense\n", wantErr: "malformed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
			if err := os.MkdirAll(l.AnchorPath(), 0o755); err != nil {
				t.Fatal(err)
			}
			recordPath := filepath.Join(t.TempDir(), "decision-record.md")
			files := map[string]string{
				recordPath:                   tt.record,
				pattern.File(l.AnchorPath()): tt.committed,
				filepath.Join(l.AnchorPath(), pattern.LocalFileName): tt.local,
			}
			for path, content := range files {
				if content == "" {
					continue
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			got, committed, err := declaredLocalPatternChanges(l, recordPath)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("declaredLocalPatternChanges() error = %v; want one naming %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("declaredLocalPatternChanges() error = %v; want nil", err)
			}
			if !slices.Equal(got, tt.want) || committed != tt.wantCommitted {
				t.Errorf("declaredLocalPatternChanges() = %+v, %v; want %+v, %v", got, committed, tt.want, tt.wantCommitted)
			}
		})
	}
}
