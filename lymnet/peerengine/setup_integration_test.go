// setup_integration_test.go has the shell check the peer setup script's syntax and run the farm window's script.
// WriteRootSteps writes both.

package peerengine_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// countingSleep is a `sleep` that returns at once, so the farm window's script runs without its waits.
// It appends the wait asked for to the file $WAITS names and interrupts the script as Ctrl-C does.
// At the sixth wait it kills the script, which never ends by itself.
const countingSleep = `#!/bin/sh
echo "$1" >>"$WAITS"
kill -INT "$PPID"
[ "$(wc -l <"$WAITS")" -lt 6 ] || kill -KILL "$PPID"
`

func TestTheRootStepsShellScriptsParseAndTheFarmWindowOutlivesAFailingWatch(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()

	dirs := machineDirs(t, trustedSeed, true)
	// The quote in the path pins the quoting of a word the script runs as root.
	// No lym lies there, so every watch the farm window starts fails.
	dirs.Lym = "/opt/operator's/lym"
	scripts, err := peerengine.WriteRootSteps(dirs, peerengine.RootSteps{
		Port: "2222", FarmUser: true, WSL: true, Farm: true, Distro: "Ubuntu", User: "operator", Packages: []string{"libicu-dev"}, Slots: 1,
	})
	if err != nil {
		t.Fatalf("WriteRootSteps() failed: %v", err)
	}

	if out, err := exec.Command("sh", "-n", scripts.Peer).CombinedOutput(); err != nil {
		t.Errorf("sh -n rejects the script: %v\n%s", err, out)
	}

	bin, waits := t.TempDir(), filepath.Join(t.TempDir(), "waits")
	if err := os.WriteFile(filepath.Join(bin, "sleep"), []byte(countingSleep), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	window := exec.CommandContext(ctx, "sh", dirs.FarmWindowScriptPath())
	window.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "WAITS="+waits)
	// The script ends only by the kill, so its error says nothing.
	shown, _ := window.CombinedOutput()
	waited, err := os.ReadFile(waits)
	if err != nil {
		t.Fatalf("the farm window's script waited for no new try: %v\n%s", err, shown)
	}
	if got := strings.Fields(string(waited)); strings.Join(got, " ") != "5 10 20 40 60 60" {
		t.Errorf("the farm window's waits after failed watches = %q; want 5 10 20 40 60 60\n%s", got, shown)
	}
	const opening = "\x1b[H\x1b[2JThe farm's state is not shown yet. Keep this window open: closing it stops the farm.\n"
	if got := strings.Count(string(shown), opening); got != 6 {
		t.Errorf("the farm window opened %d tries with %q; want all 6\n%s", got, opening, shown)
	}
}
