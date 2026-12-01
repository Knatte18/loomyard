// mergepaths_test.go checks the one part of the conflict-path mapping a run on this host cannot show:
// that the engine passes the OS separator.

package fabricengine

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestMergePaths_WeftPathVisibleUsesTheOSSeparator checks by source inspection that the OS separator is passed.
// On this host os.PathSeparator is '/', so a runtime test cannot tell a hardcoded '/' from the OS separator.
//
// The conversion logic itself is covered at runtime; only this argument needs a source scan.
//
//testtiming:keep the calls of the core's UnifyConflictPaths passing os.PathSeparator, by source inspection; coverage of its blocks by other tests does not show an assertion of this
func TestMergePaths_WeftPathVisibleUsesTheOSSeparator(t *testing.T) {
	tiergate.Require(t, 0)
	for file, wiring := range map[string]string{
		"mergelifecycle.go": "fabriccore.UnifyConflictPaths(warpConflicts, weftConflicts, anchorRel, wiredNames, os.PathSeparator)",
		"midmerge.go":       "fabriccore.UnifyConflictPaths(r.CodeConflicted, r.RecordsConflicted, anchorRel, wiredNames, os.PathSeparator)",
	} {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("ReadFile(%s) error = %v", file, err)
		}
		if !strings.Contains(string(source), wiring) {
			t.Errorf("%s does not contain %q; the call to the core's UnifyConflictPaths must pass os.PathSeparator, never a hardcoded separator — a hardcoded '/' is indistinguishable from the correct wiring at runtime on this host", file, wiring)
		}
	}
}
