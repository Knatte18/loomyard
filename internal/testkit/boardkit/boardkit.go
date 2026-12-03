// Package boardkit builds board fixtures:
// a hub whose board directory holds only the board config, and a board file holding given entries.
//
// It gives tests that open the hub's board through boardengine.OpenHub a hub with no git and no other fixture.
// It gives tests that read the board's entries a board file without a Board.
// The kit imports only boardengine, configengine, fabricengine, hubevents and the standard library.
package boardkit

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
)

var installReplayOnce sync.Once

// InstallReplay registers boardengine.FabricReplay and hubevents.Replayer as fabricengine Bolt replayers.
// It registers them once per process.
// A test binary never runs the lym root pre-run that registers them,
// so a test that reaches a Bolt replay or the ended-set rule calls this first.
// The registrations are never restored, so parallel tests share the one registration of each value.
func InstallReplay(tb testing.TB) {
	tb.Helper()
	installReplayOnce.Do(func() {
		fabricengine.RegisterBoltReplayer(boardengine.FabricReplay{})
		fabricengine.RegisterBoltReplayer(hubevents.Replayer{})
	})
}

// HubWithBoardConfig makes a temp hub whose Bolt checkout holds the default board config and nothing else.
// It returns the hub path.
// It fails the test on a setup error.
func HubWithBoardConfig(t *testing.T) string {
	t.Helper()
	hub := t.TempDir()
	configFile := configengine.ConfigFile(fabriclayout.BoltDir(hub), "board")
	if err := os.MkdirAll(filepath.Dir(configFile), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(configFile), err)
	}
	if err := os.WriteFile(configFile, []byte(boardengine.ConfigTemplate()), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", configFile, err)
	}
	return hub
}

// BoardFile returns the content of a board file holding entries, each one entry's JSON object.
func BoardFile(entries ...string) string {
	return `{"version":1,"entries":[` + strings.Join(entries, ",") + `]}`
}

// WriteBoard writes the board file under boardDir holding entries, each one entry's JSON object.
// It creates boardDir when it is absent and replaces any board file there.
// It fails the test on a setup error.
func WriteBoard(t *testing.T, boardDir string, entries ...string) {
	t.Helper()
	if err := os.MkdirAll(boardDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", boardDir, err)
	}
	path := filepath.Join(boardDir, boardengine.BoardFileRel())
	if err := os.WriteFile(path, []byte(BoardFile(entries...)), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}
