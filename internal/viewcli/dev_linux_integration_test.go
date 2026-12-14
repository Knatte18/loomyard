//go:build linux

// dev_linux_integration_test.go drives the built `lym view open` from dev mode back to a server without it.

package viewcli

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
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
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestViewOpen_SwitchesBetweenDevAndPlainServers opens in dev mode and then without it.
// It then posts to the second server from the dev server's origin, as a tab left in dev mode would.
func TestViewOpen_SwitchesBetweenDevAndPlainServers(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	bin := lymbin.Build(t)
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	if err := fabricengine.WriteShortname(fabriclayout.BoltDir(hub.Path), "devsw"); err != nil {
		t.Fatal(err)
	}
	stateHome := t.TempDir()
	paths := hubview.Paths(filepath.Join(stateHome, "lym"))
	stubDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(stubDir, "xdg-open"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write the xdg-open stub: %v", err)
	}
	// The empty strand name runs each call as the operator's unnamed shell, whatever session runs this test.
	env := []string{
		standalonestate.StateHomeEnv + "=" + stateHome,
		agentname.StrandNameEnv + "=",
		"PATH=" + stubDir + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
	t.Cleanup(func() {
		if live, err := hubview.Live(paths); err != nil || !live {
			return
		}
		if st, found, err := hubview.ReadState(paths); err == nil && found {
			_ = syscall.Kill(st.PID, syscall.SIGTERM)
		}
		pollUntil(t, "end of the server", func() bool {
			live, err := hubview.Live(paths)
			return err == nil && !live
		})
	})
	open := func(args ...string) hubview.State {
		t.Helper()
		out, code, err := lymbin.RunWithEnv(bin, hub.PrimeWorktree(), env, 2*time.Minute, append([]string{"view", "open"}, args...)...)
		if err != nil || code != 0 {
			t.Fatalf("lym view open %v = exit %d, %v:\n%s", args, code, err, out)
		}
		st, found, err := hubview.ReadState(paths)
		if err != nil || !found {
			t.Fatalf("ReadState = %v, %v; want a record", found, err)
		}
		return st
	}

	devDir := t.TempDir()
	dev := open("--dev", devDir)
	if dev.DevDir == "" || dev.DevPort == 0 {
		t.Fatalf("state after open --dev = %+v; want a dev directory and a dev port", dev)
	}
	plain := open()
	if plain.DevDir != "" || plain.DevPort != 0 || plain.Port == dev.DevPort {
		t.Errorf("state after open = %+v; want no dev directory and a port other than the dev port %d", plain, dev.DevPort)
	}

	form := url.Values{hubview.HubsPathField: {hub.Path}}.Encode()
	request, err := http.NewRequest(http.MethodPost, hubview.Origin(plain.Port)+hubview.HubsRoute, strings.NewReader(form))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", hubview.Origin(dev.DevPort))
	request.AddCookie(&http.Cookie{Name: hubview.CookieName(plain.Port), Value: plain.Token})
	response, err := (&http.Client{Timeout: time.Minute}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Errorf("POST with the dev server's origin = %d; want 403", response.StatusCode)
	}
}
