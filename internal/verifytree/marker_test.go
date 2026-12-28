// marker_test.go covers ReadMarker without spawning anything.

package verifytree

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReadMarker(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	path := filepath.Join(t.TempDir(), "running.yaml")

	t.Run("absent", func(t *testing.T) {
		_, ok, err := ReadMarker(path)
		if ok || err != nil {
			t.Fatalf("ReadMarker = (_, %v, %v); want (_, false, nil)", ok, err)
		}
	})

	t.Run("live pid", func(t *testing.T) {
		want := Marker{Site: "Finalize", Attempt: 1, Command: "go test ./...", Started: time.Now().Round(time.Second), PID: os.Getpid()}
		if err := writeMarker(path, want); err != nil {
			t.Fatal(err)
		}
		start, _ := proc.StartTime(os.Getpid())
		if raw, err := os.ReadFile(path); err != nil || !strings.Contains(string(raw), start) {
			t.Errorf("marker written = %q, %v; want it to hold this process's start time %q", raw, err, start)
		}
		got, ok, err := ReadMarker(path)
		if !ok || err != nil {
			t.Fatalf("ReadMarker = (_, %v, %v); want (_, true, nil)", ok, err)
		}
		if got.Site != want.Site || got.Attempt != want.Attempt || got.Command != want.Command || got.PID != want.PID || !got.Started.Equal(want.Started) {
			t.Errorf("ReadMarker = %+v; want %+v", got, want)
		}
	})

	t.Run("state and wait start round-trip", func(t *testing.T) {
		want := Marker{Site: "Publish", Command: "go test ./...", Started: time.Now().Round(time.Second), PID: os.Getpid(), State: MarkerStateWaiting, WaitStarted: time.Now().Round(time.Second)}
		if err := writeMarker(path, want); err != nil {
			t.Fatal(err)
		}
		got, ok, err := ReadMarker(path)
		if !ok || err != nil || got.State != MarkerStateWaiting || !got.WaitStarted.Equal(want.WaitStarted) {
			t.Fatalf("ReadMarker = (%+v, %v, %v); want state %q with wait start %v", got, ok, err, MarkerStateWaiting, want.WaitStarted)
		}
	})

	t.Run("a marker without a state or a start time reads as running", func(t *testing.T) {
		legacy := fmt.Sprintf("site: Finalize\nattempt: 0\ncommand: go test ./...\nstarted: 2026-01-01T00:00:00Z\npid: %d\n", os.Getpid())
		if err := os.WriteFile(path, []byte(legacy), 0o644); err != nil {
			t.Fatal(err)
		}
		got, ok, err := ReadMarker(path)
		if !ok || err != nil || got.State != MarkerStateRunning {
			t.Fatalf("ReadMarker = (%+v, %v, %v); want state %q", got, ok, err, MarkerStateRunning)
		}
	})

	t.Run("dead pid or a later process under the pid", func(t *testing.T) {
		for _, body := range []string{
			// A pid beyond any pid_max is never alive.
			"site: Publish\npid: 2147483000\n",
			fmt.Sprintf("site: Publish\npid: %d\nstart_time: \"1\"\n", os.Getpid()),
		} {
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, ok, err := ReadMarker(path); ok || err != nil {
				t.Errorf("ReadMarker of %q = (_, %v, %v); want (_, false, nil)", body, ok, err)
			}
		}
	})

	t.Run("malformed", func(t *testing.T) {
		if err := os.WriteFile(path, []byte("site: [unterminated"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := ReadMarker(path); ok || err == nil {
			t.Fatalf("ReadMarker = (_, %v, %v); want (_, false, error)", ok, err)
		}
	})
}
