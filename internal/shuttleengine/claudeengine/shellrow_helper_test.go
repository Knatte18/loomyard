// shellrow_helper_test.go holds the test lookup of a shell guard row by its name.
// It carries no build tag, so it compiles into every tag set.

package claudeengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/shellguard"
)

// sampleRefuseRaw is a non-empty sample refuse list for the shell guard rows.
var sampleRefuseRaw = []string{"go test", "dotnet test"}

// shellRow returns the shell guard row named name, with the sample refuse list, no stray root and no language row.
func shellRow(t *testing.T, name string) shellguard.Row {
	t.Helper()
	for _, row := range shellguard.Rows(bashForegroundPhrase, sampleRefuseRaw, shellguard.StrayLymDirs{}, langtable.Shipped(), langtable.Row{}) {
		if row.Name == name {
			return row
		}
	}
	t.Fatalf("shellguard.Rows has no row named %q", name)
	return shellguard.Row{}
}
