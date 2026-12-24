// seamchild_linux_test.go covers a Seed-Child record write that fails part-way, under a file size limit only Linux sets.
// A child of the test binary makes the limited write, so the limit binds no other write of the test process.

package battenshed

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/fsizekit"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeOverridesRecordOperation names the child operation that rewrites the record of written local overrides.
const writeOverridesRecordOperation = "write-seedchild-overrides-record"

// init registers the child operation that rewrites the record of written local overrides.
func init() {
	fsizekit.Register(writeOverridesRecordOperation, func(scratchDir string) error {
		producer := &seedChildProducer{name: "seedchild", scratchDir: scratchDir}
		return producer.writeRecord(writtenOverridesRecord, []string{"beam", "darn", "loom"})
	})
}

// TestSeedChild_AFailedRecordWriteKeepsTheFilesItMadeItsOwn fails a rewrite of the record of written overrides part-way.
// The next Call, whose settings no longer name the module, still removes the file an earlier Call made.
func TestSeedChild_AFailedRecordWriteKeepsTheFilesItMadeItsOwn(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	scratchDir := t.TempDir()
	layer := map[string][]byte{}
	current := map[string]any{"loom": map[string]any{"a": 1}}
	_, deps := newSeedChildDeps("tapestry", nil, "claude", nil, nil, nil, nil)
	deps.ReadRunSettings = func(context.Context) (RunSettings, error) { return RunSettings{Settings: current}, nil }
	deps.PrepareRunSettings = func(settings RunSettings) (map[string][]byte, error) {
		documents := map[string][]byte{}
		for module := range settings.Settings {
			documents[module] = []byte(module + ": doc\n")
		}
		return documents, nil
	}
	deps.LayLocalOverride = fakeLay(layer)
	deps.WriteLocalOverride = func(_ context.Context, module string, document []byte) error {
		layer[module] = document
		return nil
	}
	deps.RemoveLocalOverrides = func(_ context.Context, modules []string) ([]string, error) {
		for _, module := range modules {
			delete(layer, module)
		}
		return modules, nil
	}
	producer := NewSeedChild("seedchild", "myslug", deps, scratchDir)
	shedfake.RequireOutcome(t, producer, shedengine.Done)

	if got := runUnderFileSizeLimit(t, writeOverridesRecordOperation, 4, scratchDir); got == "" {
		t.Fatal("writeRecord() under the file size limit = nil; want an error")
	}
	current = nil
	shedfake.RequireOutcome(t, producer, shedengine.Done)

	if len(layer) != 0 {
		t.Errorf("local layer = %q; want the loom file the first Call made removed", layer)
	}
}

// runUnderFileSizeLimit runs the operation registered as name on dir in a child of the test binary.
// The child runs under a file size limit of limitBytes.
// It returns the text of the error the operation returned, empty for nil.
func runUnderFileSizeLimit(t *testing.T, name string, limitBytes uint64, dir string) string {
	t.Helper()
	cmd := execkit.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), fsizekit.ChildEnviron(name, limitBytes, dir)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("child running %s under a %d-byte file size limit: %v\n%s", name, limitBytes, err, stderr.String())
	}
	return string(out)
}
