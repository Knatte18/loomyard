// dossierfile_test.go covers the Dossier-File producer over a temp report and fake seams:
// the report it files, and each stop that files none.

package loomshed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDossierFile_FilesTheWholeReportOrHaltsWithItKept(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const report = "# Report\n\nIt can be built.\n"
	boom := errors.New("the disk is full")
	tests := []struct {
		name string
		// report is the report's file, absent when empty.
		report    string
		changed   []string
		boardErr  error
		wantFiled []string
		// wantReason lists what a Stuck's reason holds; nil wants Done or wantErr.
		wantReason []string
		wantErr    error
	}{
		{name: "AReportOnAnUnchangedBranchIsFiledWhole", report: report, wantFiled: []string{report}},
		{name: "NoReport", wantReason: []string{"dossier.md", "way forward:", "--to Darn-Write"}},
		{name: "ABlankReport", report: " \n", wantReason: []string{"dossier.md", "way forward:", "--to Darn-Write"}},
		{name: "ABranchThatChangesCode", report: report, changed: []string{"a.go", "b.go"}, wantReason: []string{"a.go, b.go", "way forward:"}},
		{name: "ABoardRefusal", report: report, boardErr: fmt.Errorf("%w: gone", boardengine.ErrDossierRefused), wantFiled: []string{report}, wantReason: []string{"gone", "dossier.md", "way forward:", "only the orch or the operator restores"}},
		{name: "AFailedBoardWrite", report: report, boardErr: boom, wantFiled: []string{report}, wantErr: boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "dossier.md")
			if tt.report != "" {
				if err := os.WriteFile(path, []byte(tt.report), 0o644); err != nil {
					t.Fatalf("write the report: %v", err)
				}
			}
			var filed []string
			producer := NewDossierFile(NameDossierFile, DossierFileDeps{
				ReportPath:   path,
				ChangedPaths: func() ([]string, error) { return tt.changed, nil },
				MakeDossier: func(report string) error {
					filed = append(filed, report)
					return tt.boardErr
				},
			})

			outcome, pointer, err := producer.Call(context.Background())
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Call() error = %v; want %v", err, tt.wantErr)
			}
			if !slices.Equal(filed, tt.wantFiled) {
				t.Errorf("filed reports = %q; want %q", filed, tt.wantFiled)
			}
			if tt.wantErr != nil {
				return
			}
			if tt.wantReason == nil {
				if outcome != shedengine.Done || pointer.Path != path {
					t.Errorf("Call() = %q, %+v; want Done naming %s", outcome, pointer, path)
				}
				return
			}
			if outcome != shedengine.Stuck || !pointer.Halt {
				t.Errorf("Call() = %q, halt %v; want Stuck with a halt", outcome, pointer.Halt)
			}
			for _, want := range tt.wantReason {
				if !strings.Contains(pointer.Reason, want) {
					t.Errorf("reason = %q; want it to hold %q", pointer.Reason, want)
				}
			}
		})
	}
}
