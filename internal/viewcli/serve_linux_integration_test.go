//go:build linux

// serve_linux_integration_test.go drives the built `lym view serve` and `lym view open` against a hubforge hub.
// A stub xdg-open records the launcher path it is handed, so no browser starts.

package viewcli_test

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// verbWait bounds each lym call of the test.
const verbWait = 2 * time.Minute

// serveExit is how one `lym view serve` call ended.
type serveExit struct {
	output string
	code   int
	err    error
}

// TestViewServe_HoldsOneServerAndEndsIdle runs one server, has open reuse it and a second serve refused.
// It then leaves the server unused until it exits.
func TestViewServe_HoldsOneServerAndEndsIdle(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	bin := lymbin.Build(t)
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	if err := fabricengine.WriteShortname(fabriclayout.BoltDir(hub.Path), "viewed"); err != nil {
		t.Fatal(err)
	}
	stateHome := t.TempDir()
	paths := hubview.Paths(filepath.Join(stateHome, "lym"))

	stubDir := t.TempDir()
	recorded := filepath.Join(stubDir, "opened.txt")
	stub := "#!/bin/sh\nprintf '%s' \"$1\" > '" + recorded + "'\n"
	if err := os.WriteFile(filepath.Join(stubDir, "xdg-open"), []byte(stub), 0o755); err != nil {
		t.Fatalf("write the xdg-open stub: %v", err)
	}
	// The empty strand name runs each call as the operator's unnamed shell, whatever session runs this test.
	env := []string{
		standalonestate.StateHomeEnv + "=" + stateHome,
		agentname.StrandNameEnv + "=",
		"PATH=" + stubDir + string(os.PathListSeparator) + os.Getenv("PATH"),
	}

	serveDir := t.TempDir()
	var first serveExit
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		first.output, first.code, first.err = lymbin.RunWithEnv(bin, serveDir, env, verbWait, "view", "serve", "--idle-bound", "10s")
	}()
	t.Cleanup(func() {
		if live, err := hubview.Live(paths); err == nil && live {
			if st, found, err := hubview.ReadState(paths); err == nil && found {
				_ = syscall.Kill(st.PID, syscall.SIGTERM)
			}
		}
		<-ended
	})

	var st hubview.State
	if !pollkit.Until(time.Minute, 20*time.Millisecond, func() bool {
		select {
		case <-ended:
			t.Fatalf("lym view serve ended before it wrote its state: exit %d, %v:\n%s", first.code, first.err, first.output)
		default:
		}
		var found bool
		var err error
		st, found, err = hubview.ReadState(paths)
		if err != nil {
			t.Fatalf("ReadState: %v", err)
		}
		return found
	}) {
		t.Fatal("lym view serve wrote no state within a minute")
	}

	// An authorized request every second keeps the server busy while the next two calls run.
	stopRequests := make(chan struct{})
	requestsStopped := make(chan struct{})
	go func() {
		defer close(requestsStopped)
		client := &http.Client{Timeout: 5 * time.Second}
		request, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(st.Port)+"/", nil)
		if err != nil {
			t.Errorf("build the request: %v", err)
			return
		}
		request.AddCookie(&http.Cookie{Name: hubview.CookieName(st.Port), Value: st.Token})
		for {
			// A request that fails leaves the server to idle out, which the assertions after it report.
			if response, err := client.Do(request); err == nil {
				_ = response.Body.Close()
			}
			select {
			case <-stopRequests:
				return
			case <-time.After(time.Second):
			}
		}
	}()
	defer func() {
		select {
		case <-requestsStopped:
		default:
			close(stopRequests)
			<-requestsStopped
		}
	}()

	out, code, err := lymbin.RunWithEnv(bin, hub.PrimeWorktree(), env, verbWait, "view", "open")
	if err != nil || code != 0 {
		t.Fatalf("lym view open = exit %d, %v:\n%s", code, err, out)
	}
	if opened := envelope.Decode(t, out); opened.Raw["started"] != false {
		t.Errorf("lym view open: started = %v; want false for the server that runs", opened.Raw["started"])
	}
	hubPath, err := filepath.EvalSymlinks(hub.Path)
	if err != nil {
		t.Fatal(err)
	}
	handed, _, err := hubview.ReadState(paths)
	if err != nil || !slices.Contains(handed.Hubs, hubview.HandedHub{Path: hubPath}) {
		t.Errorf("state hubs = %v, %v; want the hub %s", handed.Hubs, err, hubPath)
	}
	launcher, err := os.ReadFile(recorded)
	if err != nil || string(launcher) != paths.Launcher {
		t.Fatalf("the opener was handed %q, %v; want the launcher %s", launcher, err, paths.Launcher)
	}
	if info, err := os.Stat(paths.Launcher); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("launcher mode = %v, %v; want 0600", info, err)
	}

	out, code, err = lymbin.RunWithEnv(bin, serveDir, env, verbWait, "view", "serve", "--lock-wait", "100ms")
	if err != nil || code == 0 {
		t.Fatalf("second lym view serve = exit %d, %v; want a refusal:\n%s", code, err, out)
	}
	if refusal := envelope.Decode(t, out); !strings.Contains(refusal.Error, "pid "+strconv.Itoa(st.PID)) {
		t.Errorf("second lym view serve: error = %q; want it to name pid %d", refusal.Error, st.PID)
	}

	close(stopRequests)
	<-requestsStopped
	select {
	case <-ended:
	case <-time.After(time.Minute):
		t.Fatal("the idle server did not exit within a minute")
	}
	if first.err != nil || first.code != 0 {
		t.Errorf("lym view serve = exit %d, %v; want 0:\n%s", first.code, first.err, first.output)
	}
	if live, err := hubview.Live(paths); err != nil || live {
		t.Errorf("Live after the exit = %v, %v; want the lock free", live, err)
	}
}
