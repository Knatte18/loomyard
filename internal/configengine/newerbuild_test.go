// newerbuild_test.go covers how a config refusal is classed against the config writer file a hub's reconcile left.

package configengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestConfigWriterIsNewer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	running := buildvcs.Identity{Revision: "aaaaaaaaaaaaaaaa", Time: time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)}
	tests := []struct {
		name string
		// writer is the config writer file's content; empty writes no file.
		writer string
		want   bool
	}{
		{name: "NewerBuildWrote", writer: `{"vcs_revision":"bbbbbbbbbbbbbbbb","vcs_time":"2026-12-01T19:00:00Z"}`, want: true},
		{name: "RunningBuildWrote", writer: `{"vcs_revision":"aaaaaaaaaaaaaaaa","vcs_time":"2026-12-01T19:00:00Z"}`},
		{name: "OlderBuildWrote", writer: `{"vcs_revision":"bbbbbbbbbbbbbbbb","vcs_time":"2026-12-01T17:00:00Z"}`},
		{name: "NoWriterFile"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			board := t.TempDir()
			if tt.writer != "" {
				path := configengine.ConfigWriterPath(board)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tt.writer), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			if got := configengine.ConfigWriterIsNewer(board, running); got != tt.want {
				t.Errorf("ConfigWriterIsNewer() = %t; want %t", got, tt.want)
			}
		})
	}
}

func TestRefusalOfNewerBuild(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	running := buildvcs.Identity{Revision: "aaaaaaaaaaaaaaaa", Time: time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)}
	tests := []struct {
		name string
		// stamp is the config writer file's content; empty writes no file.
		stamp   string
		running buildvcs.Identity
		noBoard bool
		want    bool
	}{
		{name: "NewerBuildReconciled", stamp: `{"build_key":"k","vcs_revision":"bbbbbbbbbbbbbbbb","vcs_modified":false,"vcs_time":"2026-12-01T19:00:00Z"}`, running: running, want: true},
		{name: "RunningBuildReconciled", stamp: `{"vcs_revision":"aaaaaaaaaaaaaaaa","vcs_time":"2026-12-01T19:00:00Z"}`, running: running},
		{name: "OlderBuildReconciled", stamp: `{"vcs_revision":"bbbbbbbbbbbbbbbb","vcs_time":"2026-12-01T17:00:00Z"}`, running: running},
		{name: "NoStamp", running: running},
		{name: "StampDoesNotParse", stamp: "{", running: running},
		{name: "RunningBuildHasNoCommitTime", stamp: `{"vcs_revision":"bbbbbbbbbbbbbbbb","vcs_time":"2026-12-01T19:00:00Z"}`, running: buildvcs.Identity{Revision: "aaaaaaaaaaaaaaaa"}},
		{name: "NoBoard", stamp: `{"vcs_revision":"bbbbbbbbbbbbbbbb","vcs_time":"2026-12-01T19:00:00Z"}`, running: running, noBoard: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			board := t.TempDir()
			if tt.stamp != "" {
				path := configengine.ConfigWriterPath(board)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tt.stamp), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			dirs := configengine.Dirs{Board: board}
			if tt.noBoard {
				dirs.Board = ""
			}
			refusal := errors.New(`config key "gate.gates.x": scope "newer"`)

			got := configengine.RefusalOfNewerBuild(dirs, tt.running, refusal)

			var newer *configengine.NewerBuildError
			if errors.As(got, &newer) != tt.want {
				t.Fatalf("RefusalOfNewerBuild() = %v; want a NewerBuildError %t", got, tt.want)
			}
			if !errors.Is(got, refusal) {
				t.Errorf("RefusalOfNewerBuild() = %v; want the refusal kept in its chain", got)
			}
			if tt.want && (newer.ReconciledBy != "bbbbbbbbbbbb" || newer.Running != "aaaaaaaaaaaa") {
				t.Errorf("NewerBuildError builds = (%q, %q); want (%q, %q)", newer.ReconciledBy, newer.Running, "bbbbbbbbbbbb", "aaaaaaaaaaaa")
			}
		})
	}
}
