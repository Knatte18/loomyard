// smoke_tmux_test.go proves creel's delivery in a real tmux pane running a stand-in provider script.

package creelcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	// fakeProviderReady is the marker the script draws above its input box line.
	fakeProviderReady = "READY>"
	// fakeProviderBox is the input box line the script draws, left empty while the script is idle.
	fakeProviderBox = "[ input ]"
)

// fakeProviderScript is the shell script that runs as the fake provider.
// It shows the ready marker and the input box, and echoes each input line as `GOT: <line>`.
const fakeProviderScript = `#!/bin/sh
draw() { printf 'READY>\n[ input ] '; }
draw
while IFS= read -r line; do
  printf 'GOT: %s\n' "$line"
  draw
done
`

// scriptProviderEngine reports the fake provider's frames as ready once the ready marker is drawn,
// and as idle while the last line is the empty input box.
type scriptProviderEngine struct {
	shuttlefake.Engine
}

var _ shuttleengine.SessionCycler = (*scriptProviderEngine)(nil)

func (e *scriptProviderEngine) Startup(capture string) shuttleengine.StartupState {
	if strings.Contains(capture, fakeProviderReady) {
		return shuttleengine.StartupReady
	}
	return shuttleengine.StartupPending
}

func (e *scriptProviderEngine) ComposeSend(text string) []shuttleengine.PaneInput {
	return []shuttleengine.PaneInput{{Text: text, Submit: true}}
}

func (e *scriptProviderEngine) IdleSession(capture string) bool {
	lines := strings.Split(strings.TrimRight(capture, " \n"), "\n")
	return strings.TrimSpace(lines[len(lines)-1]) == fakeProviderBox
}

func (e *scriptProviderEngine) PaneTooShort(string) bool { return false }

func (e *scriptProviderEngine) ContextTokens(shuttleengine.Event) shuttleengine.ContextReading {
	return shuttleengine.ContextReading{}
}

func (e *scriptProviderEngine) CompactedSince(shuttleengine.Event, time.Time) (shuttleengine.CompactionBoundary, bool) {
	return shuttleengine.CompactionBoundary{}, false
}

func (e *scriptProviderEngine) ClearSessionSequence() []shuttleengine.PaneInput { return nil }

func (e *scriptProviderEngine) CompactSessionSequence(string) []shuttleengine.PaneInput { return nil }

func (e *scriptProviderEngine) ReloadPluginsSequence() []shuttleengine.PaneInput { return nil }

func TestSmokeCreelFakeProviderPane(t *testing.T) {
	tiergate.Require(t, 2)
	// The strand name in the environment is process-global state, set by newSmokeHub.
	smoke := newSmokeHub(t)
	scriptPath := filepath.Join(t.TempDir(), "fake-provider.sh")
	if err := os.WriteFile(scriptPath, []byte(fakeProviderScript), 0o755); err != nil {
		t.Fatalf("WriteFile(%q) = %v", scriptPath, err)
	}
	name, guid := smoke.addProviderStrand(t, "fakeprovider", "sh "+scriptPath, "script")
	if capture, ok := smoke.awaitPane(t, guid, fakeProviderBox); !ok {
		t.Fatalf("the fake provider drew no input box; pane:\n%s", capture)
	}
	smoke.startDaemon(t, func(shuttleengine.Config, configengine.Dirs) (shuttleengine.EngineSet, error) {
		return shuttleengine.NewEngineSet("script", map[string]shuttleengine.Engine{"script": &scriptProviderEngine{}}), nil
	})

	code, posted := smoke.creel("post", name, "hello from creel")
	if code != 0 {
		t.Fatalf("lym creel post = %d; output: %s", code, posted)
	}
	// The test process posts as EXTERNAL, so its mail is awaited as a carried line.
	if capture, ok := smoke.awaitPane(t, guid, "[creel] #1 from "); !ok {
		t.Fatalf("the carried line was not typed into the pane; pane:\n%s", capture)
	}

	const injected = "creel-injected-line"
	code, out := smoke.creel("inject", "--wait", "--timeout", "60s", name, injected)
	if code != 0 || !strings.Contains(out, `"outcome":"injected"`) {
		t.Fatalf("lym creel inject --wait = %d, %s; want exit 0 injected", code, out)
	}
	want := "GOT: [creel] inject #2 from \"" + smoke.geometry.Shortname + ":EXTERNAL\": " + injected
	if capture, ok := smoke.awaitPane(t, guid, want); !ok {
		t.Fatalf("the fake provider did not echo the injected line %q; pane:\n%s", want, capture)
	}

	code, logged := smoke.creel("log")
	if code != 0 || !strings.Contains(logged, `"event":"posted"`) {
		t.Errorf("lym creel log = %d, %s; want exit 0 with the posted event", code, logged)
	}
}
