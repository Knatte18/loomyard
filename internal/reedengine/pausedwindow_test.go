// pausedwindow_test.go covers the paused window's command line and its read-back against the scripted multiplexer fake.
// What a real tmux does with the opened window is proven by windowflow_integration_test.go.

package reedengine

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shell"
)

func testOpenPausedWindow(t *testing.T) {
	sh := shell.ForGOOS()
	wantCommand := sh.Chain(paneBinPrelude(sh, "/opt/lym/bin/lym"), sh.Invoke("lym")+" "+sh.Quote("batten")+" "+sh.Quote("run")+" "+sh.Quote("my slug"))
	args := []string{"batten", "run", "my slug"}

	tests := []struct {
		name         string
		script       func(f *fakeTmux)
		wantErr      error
		wantCapErr   bool
		wantNewCalls int
		wantKilled   []string
	}{
		{
			name: "AMultiplexerWithoutNewWindowIsACapabilityError",
			script: func(f *fakeTmux) {
				f.answer("list-commands", strings.ReplaceAll(fakeFullCommandsOutput(), "new-window", "new-wind0w"), nil)
			},
			wantCapErr: true,
		},
		{
			name:         "TheCommandLineOpensTheWindow",
			script:       func(*fakeTmux) {},
			wantNewCalls: 1,
		},
		{
			name:         "AFailedNewWindowReturnsItsSentinel",
			script:       func(f *fakeTmux) { f.answer("new-window", "", errors.New("no space")) },
			wantErr:      ErrNewWindowFailed,
			wantNewCalls: 1,
		},
		{
			name:         "AReadBackOtherThanOffKillsTheWindowByIdAndReturnsItsSentinel",
			script:       func(f *fakeTmux) { f.answerFormat(windowReadBackFormat, "@7 on\n", nil) },
			wantErr:      ErrWindowReadBack,
			wantNewCalls: 1,
			wantKilled:   []string{"@7"},
		},
		{
			name: "AWindowGoneBeforeItsReadBackIsStillOpened",
			script: func(f *fakeTmux) {
				f.answerFormat(windowReadBackFormat, "", errors.New("can't find window @7"))
			},
			wantNewCalls: 1,
		},
		{
			name:         "AWindowGoneBeforeItsReadBackIsStillOpenedWhenTmuxAnswersFromTheGlobalScope",
			script:       func(f *fakeTmux) { f.answerFormat(windowReadBackFormat, " on\n", nil) },
			wantNewCalls: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			e.executablePath = func() (string, error) { return "/opt/lym/bin/lym", nil }
			fake := installFakeTmux(t, e)
			fake.answer("-V", fakeVersionOutput, nil)
			fake.answer("list-commands", fakeFullCommandsOutput(), nil)
			fake.answer("new-window", "@7\n", nil)
			fake.answerFormat(windowReadBackFormat, "@7 off\n", nil)
			tt.script(fake)

			opened, err := e.OpenPausedWindow(args)

			switch {
			case tt.wantCapErr:
				var capErr *CapabilityError
				if !errors.As(err, &capErr) {
					t.Fatalf("OpenPausedWindow() error = %v, want *CapabilityError", err)
				}
			case !errors.Is(err, tt.wantErr):
				t.Fatalf("OpenPausedWindow() error = %v, want it to wrap %v", err, tt.wantErr)
			}
			if want := !tt.wantCapErr && tt.wantErr == nil; opened != want {
				t.Errorf("OpenPausedWindow() = %v, want %v", opened, want)
			}
			newCalls := fake.ArgvFor("new-window")
			if len(newCalls) != tt.wantNewCalls {
				t.Fatalf("new-window calls = %d, want %d: %v", len(newCalls), tt.wantNewCalls, fake.Calls())
			}
			var killed []string
			for _, argv := range fake.ArgvFor("kill-pane") {
				killed = append(killed, argv[len(argv)-1])
			}
			if !slices.Equal(killed, tt.wantKilled) {
				t.Errorf("kill-pane targets = %v, want %v", killed, tt.wantKilled)
			}
			if tt.wantNewCalls == 0 {
				return
			}
			nameFlag := slices.Index(newCalls[0], "-n")
			if nameFlag < 0 || nameFlag+1 >= len(newCalls[0]) || !strings.HasPrefix(newCalls[0][nameFlag+1], temporaryWindowNamePrefix) {
				t.Fatalf("new-window argv = %v, want a temporary window name after -n", newCalls[0])
			}
			temporaryName := newCalls[0][nameFlag+1]
			temporaryTarget := exactSessionWindowTarget(e.SessionName()) + "=" + temporaryName
			wantArgv := []string{"new-window", "-d", "-t", exactSessionWindowTarget(e.SessionName()),
				"-P", "-F", "#{window_id}", "-n", temporaryName, "-c", e.geom.PaneCwd, wantCommand,
				";", "set-option", "-w", "-t", temporaryTarget, "remain-on-exit", "off",
				";", "set-option", "-w", "-t", temporaryTarget, "@lym_paused", "1",
				";", "rename-window", "-t", temporaryTarget, "paused"}
			if !slices.Equal(newCalls[0], wantArgv) {
				t.Errorf("new-window argv = %v, want %v", newCalls[0], wantArgv)
			}
		})
	}
}
