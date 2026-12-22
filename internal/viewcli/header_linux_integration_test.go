//go:build linux

// header_linux_integration_test.go drives the header and its autonomy switch of the built `lym view serve`.

package viewcli

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
)

// pollUntil calls done every 50ms until it answers true, and fails the test after a minute.
func pollUntil(t *testing.T, what string, done func() bool) {
	t.Helper()
	if !pollkit.Until(time.Minute, 50*time.Millisecond, done) {
		t.Fatalf("no %s within a minute", what)
	}
}

// checkHeaderSwitches flips the autonomy switch of the header of a server of its own, handed hub.
// It then replaces the server's binary while the switch's write waits on the hub's board lock.
// hub's shortname is halts, its autonomy level halts, and it holds one halt the operator settles and one others do.
// It leaves the level at halts.
func checkHeaderSwitches(t *testing.T, hub *hubforge.Hub) {
	t.Helper()

	built := lymbin.Build(t)
	bin := filepath.Join(t.TempDir(), "lym")
	// A running binary takes no write, so a fresh copy is renamed over it.
	replaceBinary := func() {
		t.Helper()
		lymbin.CopyExecutable(t, built, bin+".new")
		if err := os.Rename(bin+".new", bin); err != nil {
			t.Fatal(err)
		}
	}
	replaceBinary()

	lockPath, err := fabricengine.BoltLockPath(fabriclayout.BoardDir(hub.Path), fabriclayout.BoardWriteLockFile)
	if err != nil {
		t.Fatal(err)
	}
	holdBoardLock := func() func() {
		t.Helper()
		held, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatal(err)
		}
		released := false
		release := func() {
			if released {
				return
			}
			released = true
			if err := held.Release(); err != nil {
				t.Error(err)
			}
		}
		// Registered after the server's stop, so it runs before it, which waits on the write the lock holds.
		t.Cleanup(release)
		return release
	}

	stateHome := t.TempDir()
	st, log := startBuiltServer(t, bin, stateHome, nil, "--action-wait", "1s")
	if status, body := postAction(t, st, hubview.HubsRoute, url.Values{hubview.HubsPathField: {hub.Path}}); status != http.StatusNoContent {
		t.Fatalf("hand the hub = %d, %s", status, body)
	}
	record := func() hubview.State {
		t.Helper()
		state, _, err := hubview.ReadState(hubview.Paths(filepath.Join(stateHome, "lym")))
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	header := func() string {
		t.Helper()
		status, body := postAction(t, st, "/h/halts/header", nil)
		if status != http.StatusOK {
			t.Fatalf("header = %d, %s", status, body)
		}
		return body
	}
	setLevel := func(level string) (int, string) {
		t.Helper()
		return postAction(t, st, "/h/halts/autonomy", url.Values{"level": {level}})
	}
	// settled waits for a header that holds want with no write running.
	settled := func(want string) {
		t.Helper()
		pollUntil(t, "settled header with "+want, func() bool {
			body := header()
			return strings.Contains(body, want) && !strings.Contains(body, "running since")
		})
	}
	serves := func() int { return strings.Count(log.String(), "lym view serve pid ") }

	if body := header(); !strings.Contains(body, `href="/h/halts/l/now">1</a>`) {
		t.Errorf("header = %s; want an inbox count of 1, the operator's halt alone", body)
	}

	if status, body := setLevel("full"); status != http.StatusOK {
		t.Fatalf("level full = %d, %s", status, body)
	}
	settled(`value="full" class="current"`)
	if got := hubgeom.Autonomy(hub.Location, hub.Location.WorktreeName); got != stopclass.LevelFull {
		t.Errorf("Autonomy() = %s; want full", got)
	}
	span, err := hubevents.ReadSpan(fabriclayout.BoltDir(hub.Path), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(span.Events, func(event hubevents.Event) bool {
		return event.Kind == hubevents.KindConfigChange && event.Why == "the hub view" && strings.Contains(event.What, "autonomy")
	}) {
		t.Errorf("events = %+v; want the autonomy write with the why the hub view", span.Events)
	}

	// sameServer waits for the replaced server's start line, and checks that it kept the port and token.
	sameServer := func(count int) {
		t.Helper()
		pollUntil(t, "re-exec", func() bool { return serves() == count })
		if got := record(); got.Port != st.Port || got.Token != st.Token {
			t.Errorf("state after the re-exec has port %d; want the port %d and the same token", got.Port, st.Port)
		}
	}
	// heldAcrossWakes checks that the closing server stays for several of its watch wakes, which no signal marks.
	heldAcrossWakes := func(count int) {
		t.Helper()
		for range 3 {
			time.Sleep(time.Second)
			header()
		}
		if got := serves(); got != count {
			t.Fatalf("serve lines while a write is in flight = %d; want %d", got, count)
		}
	}

	started := serves()
	release := holdBoardLock()
	status, body := setLevel("halts")
	named := regexp.MustCompile(`as pid (\d+)`).FindStringSubmatch(body)
	if status != http.StatusOK || named == nil {
		t.Fatalf("level halts under the held lock = %d, %s; want 200, still running with its pid", status, body)
	}
	pid := "pid " + named[1]
	cmdline, err := os.ReadFile("/proc/" + named[1] + "/cmdline")
	if err != nil || !strings.Contains(string(cmdline), "autonomy=halts") {
		t.Errorf("process %s = %q, %v; want the autonomy write", named[1], cmdline, err)
	}
	if status, body := setLevel("full"); status != http.StatusUnprocessableEntity || !strings.Contains(body, pid) {
		t.Errorf("second level post = %d, %s; want 422 naming %s", status, body, pid)
	}
	replaceBinary()
	pollUntil(t, "closing refusal naming the write", func() bool {
		status, body := setLevel("full")
		return status == http.StatusConflict && strings.Contains(body, pid)
	})
	heldAcrossWakes(started)
	release()
	sameServer(started + 1)
	if got := hubgeom.Autonomy(hub.Location, hub.Location.WorktreeName); got != stopclass.LevelHalts {
		t.Errorf("Autonomy() = %s; want halts", got)
	}
}
