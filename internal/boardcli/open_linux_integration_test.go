//go:build linux

// open_linux_integration_test.go drives the built `lym board open` in a hubforge hub:
// the hub view server's real start, the Board layout it opens on, and its reuse.
// A stub xdg-open records the launcher path it is handed, so no browser starts.

package boardcli_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// openVerbWait bounds each lym call of the test.
const openVerbWait = 2 * time.Minute

// launcherAddress matches the address a launcher page sends the browser to.
var launcherAddress = regexp.MustCompile(`location\.replace\((".*")\)`)

// TestBoardOpen_StartsTheServerFromThePrimeAndReusesIt runs open twice against one hub from the pair's worktree.
// The first open starts the hub view server and hands the opener a launcher that lands on the Board layout;
// the second, under the hub's orch, reuses the server that runs.
func TestBoardOpen_StartsTheServerFromThePrimeAndReusesIt(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	bin := lymbin.Build(t)
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, hub, "serve-pair")
	if err := fabricengine.WriteShortname(fabriclayout.BoltDir(hub.Path), "opened"); err != nil {
		t.Fatal(err)
	}
	pair := hub.PairCodeWorktree("serve-pair")
	stateHome := t.TempDir()
	paths := hubview.Paths(filepath.Join(stateHome, "lym"))

	stubDir := t.TempDir()
	recorded := filepath.Join(stubDir, "opened.txt")
	stub := "#!/bin/sh\nprintf '%s' \"$1\" > '" + recorded + "'\n"
	if err := os.WriteFile(filepath.Join(stubDir, "xdg-open"), []byte(stub), 0o755); err != nil {
		t.Fatalf("write the xdg-open stub: %v", err)
	}
	// The empty strand name runs the first call as the operator's unnamed shell, whatever session runs this test.
	envUnder := func(strand string) []string {
		return []string{
			standalonestate.StateHomeEnv + "=" + stateHome,
			"FABRIC_SKIP_PUSH=1",
			"BOARD_SKIP_GIT=1",
			agentname.StrandNameEnv + "=" + strand,
			"PATH=" + stubDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		}
	}

	t.Cleanup(func() {
		st, found, _ := hubview.ReadState(paths)
		if !found {
			return
		}
		_ = syscall.Kill(st.PID, syscall.SIGTERM)
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if live, err := hubview.Live(paths); err == nil && !live {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	})

	run := func(strand string) envelope.Envelope {
		t.Helper()
		out, code, err := lymbin.RunWithEnv(bin, pair, envUnder(strand), openVerbWait, "board", "open")
		if err != nil || code != 0 {
			t.Fatalf("lym board open as %q = exit %d, %v:\n%s", strand, code, err, out)
		}
		return envelope.Decode(t, out)
	}

	first := run("")
	st, found, err := hubview.ReadState(paths)
	if err != nil || !found {
		t.Fatalf("ReadState after open = %+v, %v, %v; want the server's state", st, found, err)
	}
	address, _ := first.Raw["address"].(string)
	if started, _ := first.Raw["started"].(bool); !started {
		t.Errorf("first open: started = %v; want true", first.Raw["started"])
	}
	if want := hubview.Origin(st.ServingPort()) + "/"; address != want {
		t.Errorf("first open: address = %q; want %q with no token", address, want)
	}
	if opened, _ := os.ReadFile(recorded); string(opened) != paths.Launcher {
		t.Errorf("the opener was handed %q; want the launcher %s", opened, paths.Launcher)
	}

	page, err := os.ReadFile(paths.Launcher)
	if err != nil {
		t.Fatalf("read the launcher: %v", err)
	}
	match := launcherAddress.FindSubmatch(page)
	if match == nil {
		t.Fatalf("launcher = %s; want a page that sends the browser to an address", page)
	}
	var authAddress string
	if err := json.Unmarshal(match[1], &authAddress); err != nil {
		t.Fatalf("decode the launcher's address %s: %v", match[1], err)
	}
	if !strings.Contains(authAddress, "layout=board") {
		t.Errorf("launcher address = %q; want it to name layout=board", authAddress)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: time.Minute}
	get := func(target string) (int, string) {
		t.Helper()
		response, err := client.Get(target)
		if err != nil {
			t.Fatalf("GET %s: %v", target, err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatalf("GET %s: read the body: %v", target, err)
		}
		return response.StatusCode, string(body)
	}
	if status, body := get(authAddress); status != http.StatusOK || !strings.Contains(body, "/h/opened/l/board") {
		t.Fatalf("GET the launcher address = %d, %s; want 200 sending the page on to /h/opened/l/board", status, body)
	}
	status, body := get(hubview.Origin(st.ServingPort()) + "/h/opened/l/board")
	if status != http.StatusOK || !strings.Contains(body, "/h/opened/p/board?") {
		t.Errorf("GET the Board layout = %d, %s; want 200 with a board tile", status, body)
	}

	second := run("ly:orch")
	if started, _ := second.Raw["started"].(bool); started {
		t.Errorf("second open: started = true; want false for the server that runs")
	}
	if again, _ := second.Raw["address"].(string); again != address {
		t.Errorf("second open: address = %q; want the running server's %q", again, address)
	}
}
