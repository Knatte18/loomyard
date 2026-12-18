// crosscompile_test.go is the in-repo cross-compile gate for Linux support.
// It runs the real `go` toolchain with GOOS=linux and fails if any package of the root or network module does not build.
// That includes every `_linux.go` file, which a native `go test` on Windows never compiles.
// It is the mechanical proof that both modules cross-compile for Linux.
// The test runs at tier1, never in the offline tier0 run.
// A whole-module `GOOS=linux go build ./...` does not belong in the offline loop (Test Tier Purity Invariant).
// The per-batch `GOOS=linux go build` development gates mirror it.
//
// The build requires cgo: `github.com/Knatte18/quarry` links tree-sitter's C grammars.
// The module cannot relax that requirement, since quarry is a separate module.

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

// TestCrossCompileLinux cross-compiles the root module and the network module for GOOS=linux.
// It fails on any non-zero exit and surfaces the compiler's combined output.
// It builds every package of each module, so a Linux-tagged file in any package fails it.
// Only the darn-guards and finalize gate keys run it;
// a darn-guards call, and a finalize call over the whole tree, always does.
// A narrowed call that names one of them runs it only when a file a native Windows build leaves out changes.
//
//lym:watch *_linux.go *_unix.go
//lym:guard
//lym:only darn-guards finalize
func TestCrossCompileLinux(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	// Skip when the go toolchain is not on PATH, so a minimal CI image without it does not fail the gate.
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not on PATH")
	}

	// The build needs a C compiler that targets linux/amd64.
	// On a linux/amd64 host that is the host's own "cc", a native build with no cross-toolchain involved.
	// Anywhere else it needs a linux/amd64 C cross-toolchain.
	// This repo neither provides nor assumes that any developer has configured one.
	// The test skips there rather than fail on infrastructure it was never meant to require;
	// a set CC is its signal that such a toolchain has been deliberately wired up.
	if (runtime.GOOS != "linux" || runtime.GOARCH != "amd64") && os.Getenv("CC") == "" {
		t.Skip("host is not linux/amd64 and CC is unset: no linux/amd64 C cross-toolchain is configured, and quarry hard-requires CGO_ENABLED=1")
	}

	// The build links every main package of the module, each link holding hundreds of megabytes.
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
