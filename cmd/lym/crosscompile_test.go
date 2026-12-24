// crosscompile_test.go gates Linux support: every package of the root and network modules builds with GOOS=linux,
// `_linux.go` files included, which a native `go test` on Windows never compiles.
// It is tier1, never offline tier0 (Test Tier Purity Invariant), and needs cgo for quarry's tree-sitter C grammars.

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/costkit"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//lym:watch *_linux.go *_unix.go
//lym:guard
//lym:only darn-guards finalize
func TestCrossCompileLinux(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	// A minimal CI image without the go toolchain on PATH must not fail the gate.
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not on PATH")
	}

	// The build needs a C compiler that targets linux/amd64: a linux/amd64 host's own "cc", elsewhere a cross-toolchain.
	// This repo neither provides nor assumes that any developer has configured one,
	// so its absence must not fail the gate; a set CC signals that one has been deliberately wired up.
	if (runtime.GOOS != "linux" || runtime.GOARCH != "amd64") && os.Getenv("CC") == "" {
		t.Skip("host is not linux/amd64 and CC is unset: no linux/amd64 C cross-toolchain is configured, and quarry hard-requires CGO_ENABLED=1")
	}

	// The build links every main package of the module, each link holding much memory.
	// The binaries are discarded, so the links write no DWARF, which lowers each link's peak.
	heavyMemoryTurn.Lock()
	defer heavyMemoryTurn.Unlock()

	// quarry's internal/cgoguard refuses CGO_ENABLED=0, so the build sets CGO_ENABLED=1.
	// The root's ./... holds only the network module packages a root package imports, so that module is built on its own.
	root := scankit.Root(t)
	for _, directory := range []string{root, filepath.Join(root, scankit.NetworkModuleDir)} {
		cmd := execkit.Command("go", "build", "-ldflags=-w", "-o", os.DevNull, "./...")
		cmd.Dir = directory
		cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=1")
		buildOut, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("GOOS=linux go build ./... in %s failed:\n%s", directory, buildOut)
		}
		costkit.DiscountBuild(cmd.ProcessState)
	}
}
