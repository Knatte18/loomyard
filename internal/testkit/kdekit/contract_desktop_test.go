// contract_desktop_test.go compares the recorded session with the live desktop session the test runs in.
// It needs a Plasma 6 Wayland desktop and is run by hand.

package kdekit_test

import (
	"os"
	"os/exec"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/kdekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestContract_RecordingMatchesTheLiveSession(t *testing.T) {
	tiergate.Require(t, 3)
	t.Parallel()

	rec, err := kdekit.Embedded(kdekit.PlasmaWayland)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range rec.Env {
		if got := os.Getenv(key); got != want {
			t.Errorf("os.Getenv(%s) = %q; want %q, as recorded", key, got, want)
		}
	}
	for program := range rec.Programs {
		if _, err := exec.LookPath(program); err != nil {
			t.Errorf("exec.LookPath(%s) = %v; want it on PATH, as recorded", program, err)
		}
	}
}
