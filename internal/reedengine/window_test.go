// window_test.go covers OpenWindow's outcomes and its command line against the scripted multiplexer fake.
// It covers the failures, the reuse and replacement of a window of the same name, and the told directory.
// What a real tmux does with the opened window is proven by window_integration_test.go.

package reedengine

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestOpenWindow drives the outcomes of OpenWindow from scripted answers.
// A hidden window of the requested name with a live pane is returned and nothing starts.
// A dead hidden one is killed by pane id and replaced, and a window without the hidden marker is left alone.
func TestOpenWindow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const name = "batten:slug"
	sh := shell.ForGOOS()
	wantCommand := sh.Chain(paneBinPrelude(sh, "/opt/lym/bin/lym"), sh.Invoke("lym")+" "+sh.Quote("batten")+" "+sh.Quote("run")+" "+sh.Quote("my slug"))
	args := []string{"batten", "run", "my slug"}

	tests := []struct {
		name string
		// dir is the directory told to OpenWindowIn.
		dir          string
		script       func(f *fakeTmux)
		wantErr      error
		wantCapErr   bool
		want         WindowResult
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
			name:   "ASessionThatIsGoneGetsErrNoSessionAndNoWindow",
			script: func(f *fakeTmux) { f.answer("has-session", "", exitCodeErr{code: 1}) },

			wantErr: ErrNoSession,
		},
		{
			name:   "ALiveHiddenWindowOfThatNameIsReturnedAsExistingAndNothingStarts",
			script: func(f *fakeTmux) { f.answer(sessionListVerb, "@3 %5 0 1 "+name+"\n", nil) },
			want:   WindowResult{WindowID: "@3", Name: name, Existing: true},
		},
		{
			name: "ALiveUnhiddenWindowOfThatNameIsNeitherReturnedNorKilledAndANewWindowOpens",
			script: func(f *fakeTmux) {
				f.answer(sessionListVerb, "@3 %5 0 0 "+name+"\n", nil)
				f.answer("new-window", "@7\n", nil)
			},
			want:         WindowResult{WindowID: "@7", Name: name},
			wantNewCalls: 1,
		},
		{
			name: "ADeadUnhiddenWindowOfThatNameIsNeitherReturnedNorKilledAndANewWindowOpens",
			script: func(f *fakeTmux) {
				f.answer(sessionListVerb, "@3 %5 1 0 "+name+"\n", nil)
				f.answer("new-window", "@7\n", nil)
			},
			want:         WindowResult{WindowID: "@7", Name: name},
			wantNewCalls: 1,
		},
		{
			name: "ADeadHiddenWindowOfThatNameIsKilledByPaneIdAndReplaced",
			script: func(f *fakeTmux) {
				f.answer(sessionListVerb, "@3 %5 1 1 "+name+"\n", nil)
				f.answer("new-window", "@7\n", nil)
			},
			want:         WindowResult{WindowID: "@7", Name: name},
			wantNewCalls: 1,
			wantKilled:   []string{"%5"},
		},
		{
			name:         "AWorkingDirectoryReachesTheNewWindowCall",
			dir:          "/work/dir",
			script:       func(f *fakeTmux) { f.answer("new-window", "@7\n", nil) },
			want:         WindowResult{WindowID: "@7", Name: name},
			wantNewCalls: 1,
		},
		{
			name:         "AFailedNewWindowReturnsItsSentinel",
			script:       func(f *fakeTmux) { f.answer("new-window", "", errors.New("no space")) },
			wantErr:      ErrNewWindowFailed,
			wantNewCalls: 1,
		},
		{
			name: "AReadBackOtherThanOffKillsTheWindowByIdAndReturnsItsSentinel",
			script: func(f *fakeTmux) {
				f.answer("new-window", "@7\n", nil)
				f.answerFormat(windowReadBackFormat, "@7 on\n", nil)
			},
			wantErr:      ErrWindowReadBack,
			wantNewCalls: 1,
			wantKilled:   []string{"@7"},
		},
		{
			name: "AWindowGoneBeforeItsReadBackIsStillOpened",
			script: func(f *fakeTmux) {
				f.answer("new-window", "@7\n", nil)
				f.answerFormat(windowReadBackFormat, "", errors.New("can't find window @7"))
			},
			want:         WindowResult{WindowID: "@7", Name: name},
			wantNewCalls: 1,
		},
		{
			name: "AWindowGoneBeforeItsReadBackIsStillOpenedWhenTmuxAnswersFromTheGlobalScope",
			script: func(f *fakeTmux) {
				f.answer("new-window", "@7\n", nil)
				f.answerFormat(windowReadBackFormat, " on\n", nil)
			},
			want:         WindowResult{WindowID: "@7", Name: name},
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
			fake.answerFormat(windowReadBackFormat, "@7 off\n", nil)
			tt.script(fake)

			got, err := e.OpenWindowIn(name, tt.dir, args)

			switch {
			case tt.wantCapErr:
				var capErr *CapabilityError
				if !errors.As(err, &capErr) {
					t.Fatalf("OpenWindow() error = %v, want *CapabilityError", err)
				}
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("OpenWindow() error = %v, want it to wrap %v", err, tt.wantErr)
				}
			case err != nil:
				t.Fatalf("OpenWindow() unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("OpenWindow() = %+v, want %+v", got, tt.want)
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
			if tt.wantNewCalls == 0 || len(newCalls) == 0 {
				return
			}
			nameFlag := slices.Index(newCalls[0], "-n")
			if nameFlag < 0 || nameFlag+1 >= len(newCalls[0]) || !strings.HasPrefix(newCalls[0][nameFlag+1], temporaryWindowNamePrefix) {
				t.Fatalf("new-window argv = %v, want a temporary window name after -n", newCalls[0])
			}
			temporaryName := newCalls[0][nameFlag+1]
			temporaryTarget := exactSessionWindowTarget(e.SessionName()) + "=" + temporaryName
			wantArgv := []string{"new-window", "-d", "-t", exactSessionWindowTarget(e.SessionName()),
				"-P", "-F", "#{window_id}", "-n", temporaryName}
			if tt.dir != "" {
				wantArgv = append(wantArgv, "-c", tt.dir)
			}
			wantArgv = append(wantArgv, wantCommand,
				";", "set-option", "-w", "-t", temporaryTarget, "remain-on-exit", "off",
				";", "set-option", "-w", "-t", temporaryTarget, "@lym_hidden", "1",
				";", "rename-window", "-t", temporaryTarget, name)
			if !slices.Equal(newCalls[0], wantArgv) {
				t.Errorf("new-window argv = %v, want %v", newCalls[0], wantArgv)
			}
			if got := slices.Index(newCalls[0], ";"); strings.Count(strings.Join(newCalls[0][:got], " "), " -t ") != 1 {
				t.Errorf("new-window command %v, want exactly one -t", newCalls[0][:got])
			}
		})
	}
}
