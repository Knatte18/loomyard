// tree_test.go tests the plugin tree hash over a listing and over a directory.

package lymrelease_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTreeHash(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The SHA-256 of this listing's text, the three lines ordered a, bin/x, l.
	const want = "5b18611149be9002c014b4681de66d0041a544de3a51a40490f45c829cb141f6"
	listed := []lymrelease.TreeFile{
		{Path: "l", Mode: "120000", SHA256: "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb"},
		{Path: "a", Mode: "100644", SHA256: "b6a98d9ce9a2d9149288fa3df42d377c3e42737afdcdaf714e33c0a100b51060"},
		{Path: "bin/x", Mode: "100755", SHA256: "a8076d3d28d21e02012b20eaf7dbf75409a6277134439025f282e368e3305abf"},
	}
	if got := lymrelease.TreeHash(listed); got != want {
		t.Errorf("TreeHash(listing) = %s; want %s", got, want)
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a"), []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "x"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The link text "a" differs from the target's bytes, so following the link changes the digest.
	if err := os.Symlink("a", filepath.Join(dir, "l")); err != nil {
		t.Fatal(err)
	}
	files, err := lymrelease.DiskTree(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := lymrelease.TreeHash(files); got != want {
		t.Errorf("TreeHash(DiskTree()) = %s; want %s, files %+v", got, want, files)
	}
}
