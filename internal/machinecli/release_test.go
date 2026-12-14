// release_test.go covers `lym machine release key` and `trust` through the command built over temporary directories.

package machinecli

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// otherKey is another machine's public key, as `lym machine release key` prints one.
var otherKey = lymrelease.EncodeKey(bytes.Repeat([]byte{7}, ed25519.PublicKeySize))

// releaseRun runs `lym machine release <args>` over the release directories under root.
// It returns the exit code and output.
func releaseRun(t *testing.T, root string, inTent bool, args ...string) (int, string) {
	t.Helper()
	d := deps{
		inTent:      func() bool { return inTent },
		releaseDirs: func() (lymrelease.Dirs, error) { return releaseDirsUnder(root), nil },
	}
	var out bytes.Buffer
	code := clihelp.ExecuteIn(newCommand(d), root, &out, append([]string{"release"}, args...))
	return code, out.String()
}

func releaseDirsUnder(root string) lymrelease.Dirs {
	return lymrelease.Dirs{State: root, Credential: filepath.Join(root, "credential")}
}

// printedKey runs `release key` under root and returns the key it prints.
func printedKey(t *testing.T, root string) string {
	t.Helper()
	code, out := releaseRun(t, root, false, "key")
	var envelope struct {
		Release string `json:"release"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil || code != 0 {
		t.Fatalf("release key exit = %d, output %q, decode error %v; want a key", code, out, err)
	}
	return envelope.Release
}

// wantPin fails the test unless the pin under root is that of machine with key, or absent when machine is empty.
func wantPin(t *testing.T, root, machine, key string) {
	t.Helper()
	pin, found, err := lymrelease.ReadPin(releaseDirsUnder(root))
	if err != nil {
		t.Fatalf("ReadPin() error = %v", err)
	}
	if found != (machine != "") || pin.Machine != machine || (found && lymrelease.EncodeKey(pin.PublicKey) != key) {
		t.Errorf("ReadPin() = %q %q, found %v; want %q %q", pin.Machine, lymrelease.EncodeKey(pin.PublicKey), found, machine, key)
	}
}

func TestRelease(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("RefusedInATentWithNothingWritten", func(t *testing.T) {
		t.Parallel()
		for _, args := range [][]string{{"key"}, {"trust", "osl46", otherKey}, {"trust", "--clear"}} {
			root := t.TempDir()
			code, out := releaseRun(t, root, true, args...)
			if code == 0 || !strings.Contains(out, "outside any agent session") {
				t.Errorf("release %q in a tent exit = %d, output %q; want a refusal naming the way forward", args, code, out)
			}
			if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
				t.Errorf("release %q in a tent left %v (error %v); want nothing", args, entries, err)
			}
		}
	})

	t.Run("KeyCreatesOneKeyAndRepeatsIt", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		first := printedKey(t, root)
		if _, err := lymrelease.ParseKey(first); err != nil {
			t.Errorf("ParseKey(%q) error = %v", first, err)
		}
		if second := printedKey(t, root); second != first {
			t.Errorf("second release key = %q; want %q", second, first)
		}
	})

	t.Run("TrustPinsAndClears", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		if code, out := releaseRun(t, root, false, "trust", "osl46", otherKey); code != 0 {
			t.Fatalf("release trust exit = %d, output %q", code, out)
		}
		wantPin(t, root, "osl46", otherKey)
		refusals := []struct {
			args []string
			want string
		}{
			{[]string{"key"}, "trust --clear"},
			{[]string{"trust", "osl46", "not-a-key"}, "lym machine release key"},
			{[]string{"trust", "--clear", "osl46"}, "--clear alone"},
		}
		for _, refusal := range refusals {
			if code, out := releaseRun(t, root, false, refusal.args...); code == 0 || !strings.Contains(out, refusal.want) {
				t.Errorf("release %q exit = %d, output %q; want a refusal holding %q", refusal.args, code, out, refusal.want)
			}
		}
		wantPin(t, root, "osl46", otherKey)
		if _, found, err := lymrelease.PrivateKey(releaseDirsUnder(root)); found || err != nil {
			t.Errorf("PrivateKey() after a refused release key found %v, error %v; want none", found, err)
		}

		if code, out := releaseRun(t, root, false, "trust", "--clear"); code != 0 {
			t.Fatalf("release trust --clear exit = %d, output %q", code, out)
		}
		wantPin(t, root, "", "")
	})
}
