// wiring_config_test.go covers the production seams of wiring.go that read slack config from a temp directory.

package slackcli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/locationkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestMentionWindow_ReadsRemindAfterMin pins which key the relay's mention window is read from.
func TestMentionWindow_ReadsRemindAfterMin(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	prime := locationkit.Location(t.TempDir(), "prime", ".")
	path := configengine.ConfigFile(prime.AnchorPath(), "slack")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll = %v", err)
	}
	if err := os.WriteFile(path, []byte("remind_after_min: 7\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v", path, err)
	}

	if got, err := mentionWindow(prime, false); err != nil || got != 7*time.Minute {
		t.Errorf("mentionWindow() = %v, %v; want 7m, nil", got, err)
	}
}
