// panememory_test.go pins the pane memory cap's size.
// It also pins that a pane the cap cannot reach still launches, logging the cause at the level its cause takes.
// A pane whose strand requires the scope is refused instead.
// The unexported test function is a subtest of a verb-family test in verbfamilies_test.go.

package reedengine

import (
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPaneMemoryMax(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		mib  int
		want int64
	}{
		{"AHubsOwnValue", 1024, 1073741824},
		{"ZeroTakesTheDefault", 0, 8589934592},
		{"NegativeTakesTheDefault", -1, 8589934592},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := paneMemoryMax(Config{PaneMemoryMaxMiB: tt.mib}); got != tt.want {
				t.Errorf("paneMemoryMax(pane_memory_max_mib %d) = %d; want %d", tt.mib, got, tt.want)
			}
		})
	}
}

// testLaunchStrandPaneThatCannotBeCapped pins the degraded launch and the level it logs at.
// A strand whose mark requires the scope is refused instead:
// its pane is killed once, nothing is typed into it, and the strand keeps no binding to it.
// It captures the process-global logger and sets PATH and the user bus variables in some rows,
// so it does not run in parallel.
// With PATH empty the cap's busctl lookup fails on Linux, and Windows has no cap at all;
// either way the cap returns an error wrapping proc.ErrMemoryCap.
// A Linux host with no user bus logs at Info, so no warning lands in a verb's JSON output.
func testLaunchStrandPaneThatCannotBeCapped(t *testing.T) {
	tests := []struct {
		name      string
		answer    string
		err       error
		emptyPath bool
		noUserBus bool
		wantLog   string
		wantCause string
		wantLevel string
		// scopeRequired marks the strand, which the launch then refuses instead of running its pane uncapped.
		scopeRequired bool
	}{
		{"TheShellPidCannotBeRead", "", errors.New("no such pane"), false, false, "its shell's pid could not be read", "", "WARN", false},
		{"TheShellPidIsNotANumber", "not-a-pid\n", nil, false, false, "named no shell pid", "", "WARN", false},
		{"TheShellPidIsZero", "0\n", nil, false, false, "named no shell pid", "", "WARN", false},
		{"TheUserManagerCannotCapThePane", strconv.Itoa(os.Getpid()) + "\n", nil, true, false, "cause=", proc.ErrMemoryCap.Error(), "WARN", false},
		{"TheHostHasNoUserBus", strconv.Itoa(os.Getpid()) + "\n", nil, false, true, "cause=", proc.ErrNoUserBus.Error(), "INFO", false},
		{"ARequiredScope_TheShellPidCannotBeRead", "", errors.New("no such pane"), false, false, "", "", "", true},
		{"ARequiredScope_TheUserManagerCannotCapThePane", strconv.Itoa(os.Getpid()) + "\n", nil, true, false, "", proc.ErrMemoryCap.Error(), "", true},
	}
	for _, tt := range tests {
		if tt.noUserBus && runtime.GOOS != "linux" {
			continue
		}
		t.Run(tt.name, func(t *testing.T) {
			if tt.emptyPath {
				t.Setenv("PATH", "")
			}
			runtimeDir := t.TempDir()
			if tt.noUserBus {
				runtimeDir = ""
			}
			t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
			t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
			e := newTestEngine(t)
			fake := launchFake(t, e, nil)
			fake.answerFormat("#{pane_pid}", tt.answer, tt.err)
			buf := logcapture.CaptureVerbose(t)

			st := &ReedState{SelvagePaneID: "%selvage", Strands: []Strand{{GUID: "guid-c", ScopeRequired: tt.scopeRequired}}}
			err := e.launchStrandLocked(st, &st.Strands[0], "claude")
			if tt.scopeRequired {
				if !errors.Is(err, ErrPaneScopeRequired) || !strings.Contains(err.Error(), "requires its pane to run in a scope of its own") || !strings.Contains(err.Error(), tt.wantCause) {
					t.Fatalf("launchStrandLocked() error = %v; want a refusal wrapping ErrPaneScopeRequired and naming %q", err, tt.wantCause)
				}
				if tt.err != nil && !strings.Contains(err.Error(), tt.err.Error()) {
					t.Errorf("launchStrandLocked() error = %v; want it to name the cause %q", err, tt.err)
				}
				if kills := fake.ArgvFor("kill-pane"); len(kills) != 1 {
					t.Errorf("kill-pane calls %v; want the fresh pane killed once", kills)
				}
				if sends := fake.ArgvFor("send-keys"); len(sends) != 0 {
					t.Errorf("send-keys calls %v; want nothing typed into the pane", sends)
				}
				if st.Strands[0].PaneID != "" {
					t.Errorf("strand PaneID = %q; want no binding to the killed pane", st.Strands[0].PaneID)
				}
				return
			}
			if err != nil {
				t.Fatalf("launchStrandLocked: %v", err)
			}
			log := buf.String()
			if !strings.Contains(log, "the pane runs with no memory cap") || !strings.Contains(log, tt.wantLog) {
				t.Errorf("log %q; want the no-cap warning naming %q", log, tt.wantLog)
			}
			if tt.err != nil && !strings.Contains(log, tt.err.Error()) {
				t.Errorf("log %q; want it to name the cause %q", log, tt.err)
			}
			if !strings.Contains(log, tt.wantCause) {
				t.Errorf("log %q; want it to name the cap's cause %q", log, tt.wantCause)
			}
			if want := "level=" + tt.wantLevel + " msg=\"reed: the pane runs with no memory cap"; !strings.Contains(log, want) {
				t.Errorf("log %q; want the no-cap line at %s", log, tt.wantLevel)
			}
			sends := fake.ArgvFor("send-keys")
			if len(sends) == 0 || sends[len(sends)-1][len(sends[len(sends)-1])-1] != "Enter" {
				t.Errorf("send-keys calls %v; want the launch to still submit its command", sends)
			}
		})
	}
}
