// save_test.go pins what a failed save of a recording names.

package tmuxrec_test

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxrec"
)

func TestSave_FailedWriteNamesTheHostItRanOn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	host, err := machinename.Hostname()
	if err != nil {
		t.Fatalf("Hostname() error = %v", err)
	}
	path := tmuxrec.Path(filepath.Join(t.TempDir(), "absent"), "session-start-stop")

	err = tmuxrec.Save(path, tmuxrec.Recording{})

	// The cause's text differs between operating systems, so it is matched by identity.
	wantPrefix := fmt.Sprintf("tmuxrec: write recording on host %s: open %s: ", host, path)
	if err == nil || !strings.HasPrefix(err.Error(), wantPrefix) || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Save(%q) error = %v; want prefix %q wrapping %v", path, err, wantPrefix, fs.ErrNotExist)
	}
}
