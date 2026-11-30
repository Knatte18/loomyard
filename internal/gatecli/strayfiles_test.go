//go:build !windows

// strayfiles_test.go covers a tier run through the green-aware path that leaves a stray file.
// The file shares its helpers with the integration test, so it is left out of the Windows build as that one is.

package gatecli

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunGreenAwareFailsATierThatLeavesAStrayFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := newStrayRepo(t)
	var out, stderr bytes.Buffer
	exe := &execution{
		ctx:       context.Background(),
		out:       &out,
		request:   strayRequest(root, &stderr),
		env:       []string{"PATH=" + os.Getenv("PATH")},
		runLogDir: t.TempDir(),
		callID:    "stray",
	}
	run := strayRun("touch s.lock", root)

	end := exe.runGreenAware(run)

	if end.code != 1 || end.halt || !strings.Contains(stderr.String(), `"s.lock"`) {
		t.Fatalf("runGreenAware() = %+v, stderr %q; want exit 1 and no halt, naming s.lock", end, stderr.String())
	}
	if len(exe.failed) != 1 || !slices.ContainsFunc(exe.failed[0].causes, func(cause string) bool { return strings.Contains(cause, `"s.lock"`) }) {
		t.Errorf("runGreenAware() failed = %+v; want one failed run holding the stray-file line", exe.failed)
	}
}
