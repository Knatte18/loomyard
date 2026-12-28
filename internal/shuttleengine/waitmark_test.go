// waitmark_test.go covers ReadWaitMarker over hand-written run directories.
// The test captures the process-global logger, so it does not run in parallel.

package shuttleengine

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeWaitMarkerFile writes body as the wait marker of the run directory named name under root.
func writeWaitMarkerFile(t *testing.T, root, name, body string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, waitMarkerFileName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadWaitMarker(t *testing.T) {
	tiergate.Require(t, 0)
	livePID := os.Getpid()

	started := time.Date(2026, 10, 3, 9, 15, 0, 0, time.UTC)
	liveBody := fmt.Sprintf("kind: gate review\nstarted: 2026-10-03T09:15:00Z\npid: %d\n", livePID)
	deadBody := fmt.Sprintf("kind: background shells\nstarted: 2026-10-03T09:00:00Z\npid: %d\n", deadPID)
	laterBody := fmt.Sprintf("kind: background shells\nstarted: 2026-10-03T09:00:00Z\npid: %d\nstart_time: \"1\"\n", livePID)
	heldBody := fmt.Sprintf("kind: held\nstarted: 2026-10-03T09:10:00Z\npid: %d\n", livePID)
	tests := []struct {
		name  string
		runs  map[string]string
		want  WaitMarker
		found bool
		// kinds is the kind of every live marker ReadWaitMarkers returns, in directory order.
		kinds []string
	}{
		{name: "no runs"},
		{name: "a run directory with no marker", runs: map[string]string{"run-a": ""}},
		{
			name:  "a live marker",
			runs:  map[string]string{"run-a": liveBody},
			want:  WaitMarker{Kind: "gate review", Started: started, PID: livePID},
			found: true,
			kinds: []string{"gate review"},
		},
		{
			name:  "a dead-pid marker is skipped in favour of a live one in another run",
			runs:  map[string]string{"run-a": deadBody, "run-b": liveBody},
			want:  WaitMarker{Kind: "gate review", Started: started, PID: livePID},
			found: true,
			kinds: []string{"gate review"},
		},
		{name: "only a dead-pid marker reads as absent", runs: map[string]string{"run-a": deadBody}},
		{name: "a marker whose pid a later process holds reads as absent", runs: map[string]string{"run-a": laterBody}},
		{
			name:  "a torn marker is skipped",
			runs:  map[string]string{"run-a": "kind: [unterminated", "run-b": liveBody},
			want:  WaitMarker{Kind: "gate review", Started: started, PID: livePID},
			found: true,
			kinds: []string{"gate review"},
		},
		{
			name:  "every live marker is returned, the first as the single reading, and only the held label is held",
			runs:  map[string]string{"run-a": heldBody, "run-b": deadBody, "run-c": liveBody},
			want:  WaitMarker{Kind: "held", Started: started.Add(-5 * time.Minute), PID: livePID},
			found: true,
			kinds: []string{"held", "gate review"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for name, body := range tt.runs {
				if body == "" {
					if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
						t.Fatal(err)
					}
					continue
				}
				writeWaitMarkerFile(t, root, name, body)
			}

			got, found, err := ReadWaitMarker(Config{RunDir: root}, t.TempDir())

			if err != nil || found != tt.found {
				t.Fatalf("ReadWaitMarker = (_, %v, %v); want (_, %v, nil)", found, err, tt.found)
			}
			if found && (got.Kind != tt.want.Kind || !got.Started.Equal(tt.want.Started) || got.PID != tt.want.PID) {
				t.Errorf("ReadWaitMarker = %+v; want %+v", got, tt.want)
			}

			all, err := ReadWaitMarkers(Config{RunDir: root}, t.TempDir())
			if err != nil {
				t.Fatalf("ReadWaitMarkers: %v", err)
			}
			var kinds []string
			for _, marker := range all {
				kinds = append(kinds, marker.Kind)
				if marker.Held() != (marker.Kind == "held") {
					t.Errorf("Held() of %q = %v; want true only for the held label", marker.Kind, marker.Held())
				}
			}
			if !reflect.DeepEqual(kinds, tt.kinds) {
				t.Errorf("ReadWaitMarkers kinds = %v; want %v", kinds, tt.kinds)
			}
		})
	}

	// It captures the process-global logger at Debug, so it runs serially like the test.
	t.Run("a marker that stays undecodable logs once per episode", func(t *testing.T) {
		buf := logcapture.CaptureVerbose(t)
		logger.SetVerbosity(2)
		root := t.TempDir()
		writeWaitMarkerFile(t, root, "run-a", "kind: [unterminated")

		for range 3 {
			if _, err := ReadWaitMarkers(Config{RunDir: root}, t.TempDir()); err != nil {
				t.Fatal(err)
			}
		}
		writeWaitMarkerFile(t, root, "run-a", heldBody)
		if _, err := ReadWaitMarkers(Config{RunDir: root}, t.TempDir()); err != nil {
			t.Fatal(err)
		}

		requireFailureEpisode(t, buf.String(), "skipping an unreadable wait marker", 2, "wait marker readable again")
	})
}

func TestReadWaitMarker_AbsentRunDirectoryRootReadsAsNone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	_, found, err := ReadWaitMarker(Config{RunDir: filepath.Join(t.TempDir(), "absent")}, t.TempDir())
	if found || err != nil {
		t.Errorf("ReadWaitMarker = (_, %v, %v); want (_, false, nil)", found, err)
	}
}
