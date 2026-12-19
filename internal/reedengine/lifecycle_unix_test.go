// lifecycle_unix_test.go holds the lifecycle tests for tmux behavior that psmux on Windows lacks.
// The function here is a subtest of a verb-family test in verbfamilies_test.go.

package reedengine

import "testing"

// testPinBootOptionsLeavesResizedHook pins the fresh boot's hooks.
// It issues no set-hook naming window-resized, whatever the watchdog value.
func testPinBootOptionsLeavesResizedHook(t *testing.T) {
	for _, watchdog := range []string{"on", "off"} {
		t.Run("Watchdog_"+watchdog, func(t *testing.T) {
			e := newTestEngine(t)
			e.cfg.Watchdog = watchdog
			fake := installFakeTmux(t, e)
			if err := e.pinBootOptionsLocked("off", ""); err != nil {
				t.Fatalf("pinBootOptionsLocked() = %v, want nil", err)
			}

			if got := fake.SetHookCalls(windowResizedHookName); len(got) != 0 {
				t.Errorf("set-hook calls naming %s = %v, want none", windowResizedHookName, got)
			}
			assertUnseenClearHookPinned(t, e, fake)
		})
	}
}
