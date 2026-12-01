// ownerset_test.go tests the owner write's refusals that need no git: the beam flag over an entry's own settings.

package boardengine

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWriteOwners_BeamFlagOverAnAccount pins that the beam flag refuses a project holding an account, writing nothing.
// It also pins that the flag is set on a project holding none.
func TestWriteOwners_BeamFlagOverAnAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		slug string
		// wantErr lists the texts the refusal holds; empty means the flag is set.
		wantErr []string
	}{
		{name: "AProjectHoldingAnAccountIsRefusedAndNothingIsWritten", slug: "held", wantErr: []string{`"held"`, "account", "lym board upsert", "beam.yaml"}},
		{name: "AProjectHoldingNoneBecomesABeam", slug: "plain"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			boardDir := t.TempDir()
			seeded := NewStore(boardDir)
			for _, fields := range []map[string]any{
				{"slug": "held", "kind": KindProject, "account": "2"},
				{"slug": "plain", "kind": KindProject},
			} {
				if _, err := seeded.UpsertTask(fields); err != nil {
					t.Fatalf("seed %v: %v", fields["slug"], err)
				}
			}
			if err := seeded.Save(); err != nil {
				t.Fatalf("save the seeded board: %v", err)
			}

			_, _, err := writeOwners(boardDir, OwnerRequest{Machine: "neve", Slugs: []string{tt.slug}, Beam: true}, map[string]string{})
			for _, want := range tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("writeOwners(%s) error = %v; want it to hold %q", tt.slug, err, want)
				}
			}
			if len(tt.wantErr) == 0 && err != nil {
				t.Fatalf("writeOwners(%s) error: %v", tt.slug, err)
			}

			stored := NewStore(boardDir)
			if err := stored.Load(); err != nil {
				t.Fatalf("load the board: %v", err)
			}
			entry, _ := stored.GetTask(tt.slug)
			if entry.Beam != (len(tt.wantErr) == 0) {
				t.Errorf("entry %s beam = %v; want %v", tt.slug, entry.Beam, len(tt.wantErr) == 0)
			}
		})
	}
}
