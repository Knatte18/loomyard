// hermetic_test.go holds the tier0 tests of the hermetic git environment, which spawn no git.

package gitkit

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDropTransportKeysFromConfigEnvList_KeepsOnlyNonTransportEntries checks an inherited GIT_CONFIG_COUNT list.
// The list loses its protocol.* and url.* entries, in any case, and keeps the rest renumbered from zero.
// It is not parallel: it sets the process's GIT_CONFIG_* variables, which t.Setenv restores after it.
func TestDropTransportKeysFromConfigEnvList_KeepsOnlyNonTransportEntries(t *testing.T) {
	tiergate.Require(t, 0)

	inherited := map[string]string{
		"GIT_CONFIG_COUNT":   "4",
		"GIT_CONFIG_KEY_0":   "url.http://127.0.0.1:8080/github/.insteadOf",
		"GIT_CONFIG_VALUE_0": "https://github.com/",
		"GIT_CONFIG_KEY_1":   "gitkit.kept",
		"GIT_CONFIG_VALUE_1": "yes",
		"GIT_CONFIG_KEY_2":   "Protocol.http.allow",
		"GIT_CONFIG_VALUE_2": "always",
		"GIT_CONFIG_KEY_3":   "URL.ssh://example.invalid/.pushInsteadOf",
		"GIT_CONFIG_VALUE_3": "https://example.invalid/",
	}
	for name, value := range inherited {
		t.Setenv(name, value)
	}

	if err := dropTransportKeysFromConfigEnvList(); err != nil {
		t.Fatalf("dropTransportKeysFromConfigEnvList() = %v; want nil", err)
	}

	want := map[string]string{
		"GIT_CONFIG_COUNT":   "1",
		"GIT_CONFIG_KEY_0":   "gitkit.kept",
		"GIT_CONFIG_VALUE_0": "yes",
	}
	for name := range inherited {
		got, set := os.LookupEnv(name)
		wantValue, wantSet := want[name]
		if got != wantValue || set != wantSet {
			t.Errorf("os.LookupEnv(%q) = %q, %v; want %q, %v", name, got, set, wantValue, wantSet)
		}
	}
}
