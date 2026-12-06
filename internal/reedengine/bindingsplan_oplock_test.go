// bindingsplan_oplock_test.go pins when the op lock re-pins the navigation bindings, and in what order it pins them.
// A server stamped by an older build is re-pinned before the op's step;
// the running build's own stamp and a binary with no VCS stamp leave the bindings alone.
// The scripted tmux fake answers the stamp read and records the calls the lock sends.

package reedengine

import (
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWithOpLock_RepinsBindingsBeforeTheStepOnlyForAStaleStamp(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	running := buildvcs.Identity{Revision: "474fb6680aaaabbbbccccddddeeeeffff0000111", Time: time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)}
	const ownStamp = "2026-10-15T12:00:00Z 474fb6680aaa"
	tests := []struct {
		name      string
		build     buildvcs.Identity
		pinned    string
		wantReads int
		wantRepin bool
	}{
		{"OlderBuildStamp", running, "2026-10-15T11:00:00Z 675728800aaa", 1, true},
		{"OwnStamp", running, ownStamp, 1, false},
		{"BinaryWithNoVCSStamp", buildvcs.Identity{}, "2026-10-15T11:00:00Z 675728800aaa", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			e.build = tt.build
			fake := installFakeTmux(t, e)
			fake.answerFormat("#{"+bindingsBuildOption+"}", tt.pinned, nil)

			bindsBeforeStep := -1
			if err := e.withOpLock(func() error {
				bindsBeforeStep = fake.Count("bind-key")
				return nil
			}); err != nil {
				t.Fatalf("withOpLock() = %v; want nil", err)
			}

			reads := 0
			for _, call := range fake.ArgvFor("display-message") {
				if call[len(call)-1] == "#{"+bindingsBuildOption+"}" {
					reads++
				}
			}
			var stampWrites [][]string
			for _, call := range fake.ArgvFor("set-option") {
				if slices.Contains(call, bindingsBuildOption) {
					stampWrites = append(stampWrites, call)
				}
			}
			binds := fake.Count("bind-key")
			if reads != tt.wantReads {
				t.Errorf("build stamp reads = %d; want %d", reads, tt.wantReads)
			}
			if !tt.wantRepin {
				if binds != 0 || len(stampWrites) != 0 {
					t.Errorf("withOpLock issued %d bind-key calls and wrote the stamp %q; want neither", binds, stampWrites)
				}
				return
			}

			if binds == 0 || bindsBeforeStep != binds {
				t.Errorf("withOpLock issued %d bind-key calls, %d before its step; want a re-pin wholly before it", binds, bindsBeforeStep)
			}
			wantWrite := []string{"set-option", "-g", bindingsBuildOption, ownStamp}
			if len(stampWrites) != 1 || !slices.Equal(stampWrites[0], wantWrite) {
				t.Errorf("build stamp writes = %q; want exactly %q", stampWrites, wantWrite)
			}
			var formatPins [][]string
			stampBeforeBinds := false
			for _, call := range fake.Calls() {
				if call[0] == "bind-key" {
					break
				}
				if slices.Equal(call, wantWrite) {
					stampBeforeBinds = true
				}
				if call[0] == "set-option" && slices.ContainsFunc(statusFormatPinArgvs(), func(pin []string) bool { return slices.Equal(pin, call) }) {
					formatPins = append(formatPins, call)
				}
			}
			if want := statusFormatPinArgvs(); !slices.EqualFunc(formatPins, want, slices.Equal[[]string]) {
				t.Errorf("withOpLock issued the status format pins %q before the first bind-key; want %q", formatPins, want)
			}
			if !stampBeforeBinds {
				t.Errorf("withOpLock wrote the build stamp after its first bind-key; want it ahead of the bindings")
			}
		})
	}
}
