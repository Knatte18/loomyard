// lifecycle_test.go covers what the actions in flight refuse and hold back, and the order in which an action ends.

package hubview

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLifecycle(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	note := func() string { return "cancel of alpha (pid 7)" }
	wantRefusal := func(t *testing.T, l *lifecycle, key string, status int) {
		t.Helper()
		_, err := l.begin(key, note)
		var refusal *actionRefusal
		if !errors.As(err, &refusal) || refusal.status != status || !strings.Contains(refusal.text, note()) && status == http.StatusUnprocessableEntity {
			t.Errorf("begin(%s) = %v; want a %d refusal", key, err, status)
		}
	}
	wantCheck := func(t *testing.T, l *lifecycle, replaced, idle, stopped, wantClosing, wantExit bool) {
		t.Helper()
		if closing, exit := l.check(replaced, idle, stopped); closing != wantClosing || exit != wantExit {
			t.Errorf("check(%v, %v, %v) = %v, %v; want %v, %v", replaced, idle, stopped, closing, exit, wantClosing, wantExit)
		}
	}
	mustBegin := func(t *testing.T, l *lifecycle) func() {
		t.Helper()
		end, err := l.begin("aa/one", note)
		if err != nil {
			t.Fatalf("begin() = %v", err)
		}
		return end
	}

	t.Run("OneActionPerKey", func(t *testing.T) {
		t.Parallel()
		var l lifecycle
		end := mustBegin(t, &l)
		wantRefusal(t, &l, "aa/one", http.StatusUnprocessableEntity)
		end()
		mustBegin(t, &l)
	})

	t.Run("AReplacedBinaryWaitsForTheActionAndRefusesNewOnes", func(t *testing.T) {
		t.Parallel()
		var l lifecycle
		end := mustBegin(t, &l)
		wantCheck(t, &l, true, false, false, true, false)
		_, err := l.begin("bb/two", note)
		var refusal *actionRefusal
		if !errors.As(err, &refusal) || refusal.status != http.StatusConflict || !strings.Contains(refusal.text, note()) {
			t.Errorf("begin() while closing = %v; want a 409 naming the action", err)
		}
		end()
		wantCheck(t, &l, false, false, false, true, true)
	})

	t.Run("AnIdleExitWaitsForTheActionAndStartsNoneBehindIt", func(t *testing.T) {
		t.Parallel()
		var l lifecycle
		end := mustBegin(t, &l)
		wantCheck(t, &l, false, true, false, false, false)
		end()
		wantCheck(t, &l, false, true, false, true, true)
		wantRefusal(t, &l, "aa/one", http.StatusConflict)
	})

	t.Run("AStopWaitsForTheAction", func(t *testing.T) {
		t.Parallel()
		var l lifecycle
		end := mustBegin(t, &l)
		wantCheck(t, &l, false, false, true, true, false)
		end()
		wantCheck(t, &l, false, false, true, true, true)
	})

	t.Run("AnActionShowsAsEndedOnlyOnceTheNextOneIsTaken", func(t *testing.T) {
		t.Parallel()
		const key = "aa/one"
		wantRunning := func(t *testing.T, s *Server, when string) {
			t.Helper()
			if run, _ := s.flight(key); run.done {
				t.Errorf("flight %s = done; want it running", when)
			}
		}
		var server *Server
		server = NewServer(ServerConfig{OutcomesChanged: func([]ActionOutcome) error {
			wantRunning(t, server, "before the outcome is kept")
			wantRefusal(t, &server.life, key, http.StatusUnprocessableEntity)
			return nil
		}})
		end := mustBegin(t, &server.life)
		run := &flight{action: autonomyAction, ended: make(chan struct{})}
		server.flights[key] = run
		// This runs under the lifecycle's lock, so it calls no lifecycle method.
		server.life.changed = func([]string) { wantRunning(t, server, "when the entry ends") }
		server.finish(run, "", end)
		server.life.changed = nil
		if got, _ := server.flight(key); !got.done {
			t.Error("flight after its end = running; want it done")
		}
		mustBegin(t, &server.life)
	})
}
