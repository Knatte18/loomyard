// requiredseams_test.go checks the status codec the seam installer installs against run records the shed module writes.

package fabriccli_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestInstallRequiredSeams(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	codec := fabriccli.StatusCodecForTest()
	path := filepath.Join(t.TempDir(), "status.json")
	var written []byte
	for _, tt := range []struct {
		state shedengine.State
		want  bool
	}{{shedengine.StateRunning, true}, {shedengine.StateDone, false}, {shedengine.StateCancelled, false}} {
		err := state.UpdateJSON(path, path+".lock", func(shedengine.Status, bool) (shedengine.Status, error) {
			return shedengine.Status{State: tt.state}, nil
		})
		if err != nil {
			t.Fatalf("UpdateJSON(%s): %v", path, err)
		}
		if written, err = os.ReadFile(path); err != nil {
			t.Fatalf("ReadFile(%s): %v", path, err)
		}
		if got, err := codec.Unfinished(written); err != nil || got != tt.want {
			t.Errorf("Unfinished() of a %s run = %v, %v; want %v, nil", tt.state, got, err, tt.want)
		}
	}

	notJSON := []byte("{not json")
	if _, err := codec.Unfinished(notJSON); err == nil {
		t.Error("Unfinished() of bytes that are not JSON = nil error; want one")
	}
	if parseErr, writeErr := codec.Rewind(notJSON, path, path+".lock"); parseErr == nil || writeErr != nil {
		t.Errorf("Rewind() of bytes that are not JSON = %v, %v; want a parse error alone", parseErr, writeErr)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(written) {
		t.Errorf("status file after the refused Rewind() = %q, %v; want %q", got, err, written)
	}
}
