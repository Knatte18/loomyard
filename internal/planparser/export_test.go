// export_test.go exposes to the external tests the parse that takes its language table.

package planparser

import (
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// ParsePlanIn parses the plan in planDir with its language resolved against languages.
func ParsePlanIn(languages langtable.Table, planDir string) (*Plan, error) {
	return parsePlanIn(languages, langtable.HubWithLanguages, planDir, func(name string) ([]byte, error) {
		return os.ReadFile(filepath.Join(planDir, name))
	})
}
