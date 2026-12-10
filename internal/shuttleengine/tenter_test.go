// tenter_test.go covers starting a session inside tenter: the pane lines a launch runs, and the starts that take them.

package shuttleengine

import (
	"runtime"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLaunchInTenter(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	confinement := tenting.Confinement{Tenter: "/opt/bin/tenter"}
	tests := []struct {
		name   string
		launch Launch
		want   Launch
	}{
		{
			name:   "BothLinesRunInTenter",
			launch: Launch{Cmd: "claude --session-id s1", ResumeCmd: "claude --resume s1 || claude --session-id s1", SessionID: "s1"},
			want: Launch{
				Cmd:       `'/opt/bin/tenter' run -- 'sh' -c 'claude --session-id s1'`,
				ResumeCmd: `'/opt/bin/tenter' run -- 'sh' -c 'claude --resume s1 || claude --session-id s1'`,
				SessionID: "s1",
			},
		},
		{
			name:   "AnExitOfThePaneShellStaysOutside",
			launch: Launch{Cmd: "codex -a never; printf x >> ev; exit", ResumeCmd: "exit"},
			want:   Launch{Cmd: `'/opt/bin/tenter' run -- 'sh' -c 'codex -a never; printf x >> ev'; exit`, ResumeCmd: "exit"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := launchInTenter(shell.Posix(), confinement, tt.launch); got != tt.want {
				t.Errorf("launchInTenter(%+v) = %+v; want %+v", tt.launch, got, tt.want)
			}
		})
	}
}

func TestRunner_StartsSessionsInTenter(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("tenter runs on Linux alone, and the pane lines here are the POSIX dialect's")
	}
	const tenter = "/opt/bin/tenter"
	launch := Launch{Cmd: "launch-cmd", ResumeCmd: "resume-cmd", SessionID: "s1"}
	wrappedCmd := `'/opt/bin/tenter' run -- 'sh' -c 'launch-cmd'`
	wrappedResumeCmd := `'/opt/bin/tenter' run -- 'sh' -c 'resume-cmd'`
	tenting := fastConfig
	tenting.Tenting = true

	tests := []struct {
		name          string
		cfg           Config
		tenter        string
		wantCmd       string
		wantResumeCmd string
	}{
		{"SwitchOffStartsOutsideAnInstalledTenter", fastConfig, tenter, "launch-cmd", "resume-cmd"},
		{"SwitchOnStartsInTenter", tenting, tenter, wrappedCmd, wrappedResumeCmd},
		{"SwitchOnWithNoTenterStartsOutside", tenting, "", "launch-cmd", "resume-cmd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
			engine := &fakeEngine{PrepareLaunch: launch}
			fx := newFixture(t, reed, engine, withConfig(tt.cfg), withTenter(tt.tenter))
			readyStart(reed, engine)

			if _, err := fx.Runner.Start(Spec{Prompt: "x", OutputFiles: []string{"out.md"}}); err != nil {
				t.Fatalf("Start() error = %v", err)
			}

			if len(reed.AddStrandCalls) != 1 {
				t.Fatalf("AddStrand calls = %d; want 1", len(reed.AddStrandCalls))
			}
			got := reed.AddStrandCalls[0]
			if got.Cmd != tt.wantCmd || got.ResumeCmd != tt.wantResumeCmd {
				t.Errorf("AddStrand Cmd = %q and ResumeCmd = %q; want %q and %q", got.Cmd, got.ResumeCmd, tt.wantCmd, tt.wantResumeCmd)
			}
		})
	}

	t.Run("OpenRunsTheSessionInTenterAndEndsItsStrandOutside", func(t *testing.T) {
		t.Parallel()
		reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "guid-1"}}
		fx := newFixture(t, reed, &openerFakeEngine{launch: launch}, withConfig(tenting), withTenter(tenter))

		if _, err := fx.Runner.Open(OpenSpec{Role: "explore"}); err != nil {
			t.Fatalf("Open() error = %v", err)
		}

		if len(reed.AddStrandCalls) != 1 {
			t.Fatalf("AddStrand calls = %d; want 1", len(reed.AddStrandCalls))
		}
		got := reed.AddStrandCalls[0]
		if !strings.HasPrefix(got.Cmd, wrappedCmd+"; ") || !strings.HasPrefix(got.ResumeCmd, wrappedResumeCmd+"; ") {
			t.Errorf("AddStrand Cmd = %q and ResumeCmd = %q; want them to open with %q and %q and end the strand after", got.Cmd, got.ResumeCmd, wrappedCmd, wrappedResumeCmd)
		}
	})
}
