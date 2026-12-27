//go:build linux

// header_linux_integration_test.go drives the header and its auto switches of the built `lym view serve`.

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
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
)

// pollUntil waits for done to answer true, and fails the test after a minute.
func pollUntil(t *testing.T, what string, done func() bool) {
	t.Helper()
	if !pollkit.Until(time.Minute, 50*time.Millisecond, done) {
		t.Fatalf("no %s within a minute", what)
	}
}

// checkHeaderSwitches flips the auto switches of the header of a server of its own, handed hub.
// It then replaces the server's binary while the write of the prime's switch waits on the hub's board lock.
// hub's shortname is halts, its autonomy level off, and it holds one halt the operator settles and one others do.
// It adds the beam wide, and leaves the hub with auto off and the operator present.
func checkHeaderSwitches(t *testing.T, hub *hubforge.Hub) {
	t.Helper()

	hubforge.AddPairWith(t, hub, "wide", fabricengine.AddOptions{SkipPush: true, Beam: true})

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

	if status, body := setLevel("on"); status != http.StatusOK {
		t.Fatalf("level on = %d, %s", status, body)
	}
	settled(`value="on" class="current"`)
	if got := hubgeom.Autonomy(hub.Location, hub.Location.WorktreeName); got != stopclass.LevelOn {
		t.Errorf("Autonomy() = %s; want on", got)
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

	// beamSwitch posts setting on the beam's switch and waits for a header whose switch has it chosen, which it returns.
	beamSwitch := func(setting string) string {
		t.Helper()
		status, body := postAction(t, st, "/h/halts/autonomy", url.Values{"worktree": {"wide"}, "level": {setting}})
		if status != http.StatusOK {
			t.Fatalf("auto %s of the beam = %d, %s", setting, status, body)
		}
		var settledHeader string
		pollUntil(t, "beam's switch at "+setting, func() bool {
			settledHeader = header()
			_, form, _ := strings.Cut(settledHeader, `name="worktree" value="wide">`)
			form, _, _ = strings.Cut(form, "</form>")
			return strings.Contains(form, `value="`+setting+`" class="current"`) && !strings.Contains(settledHeader, "running since")
		})
		return settledHeader
	}
	setAway := func(setting slackengine.AwaySetting) {
		t.Helper()
		away, orch, err := hubgeom.OrchAway(hub.Path, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := away.Set(orch, setting, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	setAway(slackengine.AwayOn)
	if body := beamSwitch("off"); strings.Count(body, "<b>full auto</b>") != 1 || strings.Count(body, "<b>manual</b>") != 1 {
		t.Errorf("header = %s; want the prime at full auto and the beam at manual", body)
	}
	if body := beamSwitch("inherit"); strings.Count(body, "<b>full auto</b>") != 2 {
		t.Errorf("header = %s; want the prime and the beam that inherits from it at full auto", body)
	}
	setAway(slackengine.AwayOff)
	status, body := postAction(t, st, "/h/halts/autonomy", url.Values{"worktree": {"mine"}, "level": {"on"}})
	if status != http.StatusUnprocessableEntity {
		t.Errorf("auto on of a worktree that is no beam = %d, %s; want 422", status, body)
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
	status, body = setLevel("off")
	named := regexp.MustCompile(`as pid (\d+)`).FindStringSubmatch(body)
	if status != http.StatusOK || named == nil {
		t.Fatalf("level off under the held lock = %d, %s; want 200, still running with its pid", status, body)
	}
	pid := "pid " + named[1]
	cmdline, err := os.ReadFile("/proc/" + named[1] + "/cmdline")
	if err != nil || !strings.Contains(string(cmdline), "autonomy=off") {
		t.Errorf("process %s = %q, %v; want the autonomy write", named[1], cmdline, err)
	}
	if status, body := setLevel("on"); status != http.StatusUnprocessableEntity || !strings.Contains(body, pid) {
		t.Errorf("second level post = %d, %s; want 422 naming %s", status, body, pid)
	}
	replaceBinary()
	pollUntil(t, "closing refusal naming the write", func() bool {
		status, body := setLevel("on")
		return status == http.StatusConflict && strings.Contains(body, pid)
	})
	heldAcrossWakes(started)
	release()
	sameServer(started + 1)
	if got := hubgeom.Autonomy(hub.Location, hub.Location.WorktreeName); got != stopclass.LevelOff {
		t.Errorf("Autonomy() = %s; want off", got)
	}
}
