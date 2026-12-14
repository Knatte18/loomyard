// build_test.go runs the deploy's go build of the farm server and reads the built binary's settings.

package main

import (
	"debug/buildinfo"
	"path/filepath"
	"runtime/debug"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/tools/internal/devbin"
)

// TestBuildCommand_FarmIsStatic verifies the farm server is built without cgo.
func TestBuildCommand_FarmIsStatic(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	root, err := devbin.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	farm := programs(false)[0]
	out := filepath.Join(t.TempDir(), farm.name)

	if output, err := buildCommand(root, out, "", farm).CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", farm.pkg, err, output)
	}

	info, err := buildinfo.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(info.Settings, debug.BuildSetting{Key: "CGO_ENABLED", Value: "0"}) {
		t.Errorf("settings of %s = %v; want CGO_ENABLED=0", info.Path, info.Settings)
	}
}
