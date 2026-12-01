// provision_caller_go_test.go covers finding the Go distribution of this machine that a farm is sent.

package farmlisten_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCallerGo(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	version, root, err := farmlisten.CallerGo(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^go[0-9]`).MatchString(version) {
		t.Errorf("CallerGo() version = %q; want a Go release name", version)
	}
	binary := "go"
	if runtime.GOOS == "windows" {
		binary = "go.exe"
	}
	if info, err := os.Stat(filepath.Join(root, "bin", binary)); err != nil || !info.Mode().IsRegular() {
		t.Errorf("CallerGo() root = %q; want a directory holding bin/%s: %v", root, binary, err)
	}
}
