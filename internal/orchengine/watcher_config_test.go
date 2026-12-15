// watcher_config_test.go drives a running watcher over an orch.yaml that changes on disk.

package orchengine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWatcher_FollowsAConfigChangedWhileItRuns changes the hard cap under one live watcher.
// The contents differ in length, so each write reads as a change whatever the file system's time resolution.
func TestWatcher_FollowsAConfigChangedWhileItRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	anchor := t.TempDir()
	path := configengine.ConfigFile(anchor, "orch")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e := newWatchEnv(t)
	assertInForce := func(step string, wantHard int) {
		t.Helper()
		if st := e.state(); st.WatcherThresholdTokens != wantHard || st.WatcherSoftThresholdTokens != 700000 {
			t.Errorf("%s: recorded soft, hard = %d, %d; want 700000, %d", step, st.WatcherSoftThresholdTokens, st.WatcherThresholdTokens, wantHard)
		}
	}

	write("soft_threshold_tokens: 700000\nidle_grace_s: 10\nthreshold_tokens: 120000\n")
	e.w.WatchConfig(ConfigReader(configengine.Dirs{Anchor: anchor}))
	e.s.usage["a"] = 185712
	e.s.events = []shuttleengine.Event{stop("a")}
	e.tick()
	assertInForce("at start", 120000)

	write("soft_threshold_tokens: 700000\nidle_grace_s: 10\nthreshold_tokens: 1250000\n")
	e.clock.advance(11 * time.Second)
	e.tick()
	e.assertNoCalls()
	assertInForce("after the cap was raised", 1250000)

	write("threshold_tokens: [unterminated\n")
	e.tick()
	e.assertNoCalls()
	assertInForce("under a file that does not load", 1250000)

	write("soft_threshold_tokens: 700000\nidle_grace_s: 10\nthreshold_tokens: 90000\n")
	e.tick()
	assertInForce("after the cap was lowered", 90000)
	if st := e.state(); st.Phase != PhaseHandoffRequested || st.CycleTrigger != TriggerHard {
		t.Errorf("phase, trigger = %q, %q; want a hard cycle once the reading is over the lowered cap", st.Phase, st.CycleTrigger)
	}
}
