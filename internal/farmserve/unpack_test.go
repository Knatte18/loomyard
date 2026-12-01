// unpack_test.go covers the bounds of a tar stream that carries a Go distribution.

package farmserve

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestUnpackFilesRefusesASymlink(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var stream bytes.Buffer
	archive := tar.NewWriter(&stream)
	mustDo(t, archive.WriteHeader(&tar.Header{Name: "bin/", Typeflag: tar.TypeDir, Mode: 0o755}))
	mustDo(t, archive.WriteHeader(&tar.Header{Name: "src", Typeflag: tar.TypeSymlink, Linkname: "../../etc", Mode: 0o777}))
	mustDo(t, archive.Close())
	dir := t.TempDir()

	err := unpackFiles(&stream, dir)

	if err == nil || !strings.Contains(err.Error(), "a symlink, which this stream may not carry") {
		t.Errorf("unpackFiles() error = %v; want a refusal of the symlink", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "src")); !os.IsNotExist(err) {
		t.Errorf("Lstat(src) error = %v; want no link made", err)
	}
}
