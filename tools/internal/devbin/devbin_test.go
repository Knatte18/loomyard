// devbin_test.go covers RepoRoot, Dir and BinPath.
// Its tests are Tier-1 pure: they spawn no process,
// and they only inspect derived paths and the local filesystem layout of this checkout.

package devbin

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDevBinPaths_DeriveFromRepoRoot(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root, err := RepoRoot()
	if err != nil {
		t.Fatalf("RepoRoot() error: %v", err)
	}

	wantSelfDir := filepath.Join(root, "tools", "internal", "devbin")
	gotSelfDir, err := filepath.Abs(".")
	if err != nil {
		t.Fatalf("filepath.Abs(.): %v", err)
	}
	if wantSelfDir != gotSelfDir {
		t.Errorf("RepoRoot() = %q; tools/internal/devbin beneath it = %q, want %q", root, wantSelfDir, gotSelfDir)
	}

	wantDir := filepath.Join(root, ".dev-bin")
	dir, err := Dir()
	if err != nil {
		t.Fatalf("Dir() error: %v", err)
	}
	if dir != wantDir {
		t.Errorf("Dir() = %q; want %q", dir, wantDir)
	}

	name := "lym"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	wantBin := filepath.Join(dir, name)
	got, err := BinPath()
	if err != nil {
		t.Fatalf("BinPath() error: %v", err)
	}
	if got != wantBin {
		t.Errorf("BinPath() = %q; want %q", got, wantBin)
	}
}
