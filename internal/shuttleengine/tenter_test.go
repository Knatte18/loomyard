// tenter_test.go covers starting a session inside tenter: the pane lines a launch runs, and the starts that take them.

package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymdirs"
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
	tentingCfg := fastConfig
	tentingCfg.Tenting = true

	bolt := t.TempDir()
	configDir := filepath.Join(bolt, lymdirs.TenterConfigDirName)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("create the config directory: %v", err)
	}
	grants := "placeholders:\n  worktree: {kind: dir}\n  bolt: {kind: dir}\ngrants: {}\n"
	if err := os.WriteFile(filepath.Join(configDir, "grants.yaml"), []byte(grants), 0o644); err != nil {
		t.Fatalf("write the grants file: %v", err)
	}
	inHub := tentingCfg
	inHub.BoltDir = bolt
	// hubLine is the pane line of a session in the hub, whose worktree is known once its fixture exists.
	hubLine := func(worktree, line string) string {
		return "TENTER_CONFIG_DIR='" + configDir + "' '/opt/bin/tenter' run --set 'bolt=" + bolt + "' --set 'worktree=" + worktree + "' -- 'sh' -c '" + line + "'"
	}
	refusal := errors.Join(tenting.ErrRefused, errors.New("tenter: config directory not approved"))

	tests := []struct {
		name          string
		cfg           Config
		tenter        string
		check         tenting.Check
		checkErr      error
		wantCmd       func(worktree string) string
		wantResumeCmd func(worktree string) string
		wantErr       error
		wantNotices   []string
		wantWarning   string
	}{
		{name: "SwitchOffStartsOutsideAnInstalledTenter", cfg: fastConfig, tenter: tenter, wantCmd: fixed("launch-cmd"), wantResumeCmd: fixed("resume-cmd")},
		{name: "SwitchOnStartsInTenter", cfg: tentingCfg, tenter: tenter, wantCmd: fixed(wrappedCmd), wantResumeCmd: fixed(wrappedResumeCmd)},
		{name: "SwitchOnWithNoTenterStartsOutside", cfg: tentingCfg, wantCmd: fixed("launch-cmd"), wantResumeCmd: fixed("resume-cmd")},
		{
			name:          "InAHubReadsBoltsConfigWithThisMachinesPaths",
			cfg:           inHub,
			tenter:        tenter,
			wantCmd:       func(worktree string) string { return hubLine(worktree, "launch-cmd") },
			wantResumeCmd: func(worktree string) string { return hubLine(worktree, "resume-cmd") },
		},
		{
			name:          "MissingLayersAreNoticed",
			cfg:           tentingCfg,
			tenter:        tenter,
			check:         tenting.Check{NotEnforced: "terminal (dev.tty.legacy_tiocsti is 1)"},
			wantCmd:       fixed(wrappedCmd),
			wantResumeCmd: fixed(wrappedResumeCmd),
			wantNotices:   []string{`[tenter] the "writer" session starts under tenter, which does not enforce: terminal (dev.tty.legacy_tiocsti is 1)`},
			wantWarning:   "tenter lacks terminal",
		},
		{name: "ARefusedStartStartsNoSession", cfg: inHub, tenter: tenter, checkErr: refusal, wantErr: tenting.ErrRefused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
			engine := &fakeEngine{PrepareLaunch: launch}
			fx := newFixture(t, reed, engine, withConfig(tt.cfg), withTenter(tt.tenter), withTenterCheck(tt.check, tt.checkErr))
			var notices []string
			fx.Runner.SetNotifier(func(line string) error {
				notices = append(notices, line)
				return nil
			})
			readyStart(reed, engine)

			_, err := fx.Runner.Start(Spec{Prompt: "x", Role: "writer", OutputFiles: []string{"out.md"}})
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) || !strings.Contains(err.Error(), "tenter approve") {
					t.Errorf("Start() error = %v; want one matching %v that names tenter approve", err, tt.wantErr)
				}
				if len(reed.AddStrandCalls) != 0 {
					t.Errorf("AddStrand calls = %d; want 0", len(reed.AddStrandCalls))
				}
				return
			}
			if err != nil {
				t.Fatalf("Start() error = %v", err)
			}
			if len(reed.AddStrandCalls) != 1 {
				t.Fatalf("AddStrand calls = %d; want 1", len(reed.AddStrandCalls))
			}
			got := reed.AddStrandCalls[0]
			wantCmd, wantResumeCmd := tt.wantCmd(fx.Worktree), tt.wantResumeCmd(fx.Worktree)
			if got.Cmd != wantCmd || got.ResumeCmd != wantResumeCmd {
				t.Errorf("AddStrand Cmd = %q and ResumeCmd = %q; want %q and %q", got.Cmd, got.ResumeCmd, wantCmd, wantResumeCmd)
			}
			if got.Warning != tt.wantWarning {
				t.Errorf("AddStrand Warning = %q; want %q", got.Warning, tt.wantWarning)
			}
			if !slices.Equal(notices, tt.wantNotices) {
				t.Errorf("notices = %q; want %q", notices, tt.wantNotices)
			}
		})
	}

	t.Run("OpenRunsTheSessionInTenterAndEndsItsStrandOutside", func(t *testing.T) {
		t.Parallel()
		reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "guid-1"}}
		fx := newFixture(t, reed, &openerFakeEngine{launch: launch}, withConfig(tentingCfg), withTenter(tenter))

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

func TestCodeRunConfinement(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const tenter = "/opt/bin/tenter"
	bolt := t.TempDir()
	worktree := t.TempDir()
	refusal := errors.Join(tenting.ErrRefused, errors.New("tenter: config directory not approved"))
	tests := []struct {
		name     string
		on       bool
		tenter   string
		checkErr error
		// wantConfigDir is the confinement's config directory; empty wants the zero Confinement.
		wantConfigDir string
		// wantErr is a part of the error's text, which names its way forward; empty wants no error.
		wantErr string
	}{
		{name: "SwitchOffRunsOutsideAnInstalledTenter", tenter: tenter},
		{name: "SwitchOnRunsUnderTheHubsOnePolicy", on: true, tenter: tenter, wantConfigDir: filepath.Join(bolt, lymdirs.TenterConfigDirName)},
		{name: "SwitchOnWithNoTenterRunsNothing", on: true, wantErr: "way forward: install tenter on PATH on Linux, or turn shuttle.tenting off"},
		{name: "ARefusedStartRunsNothing", on: true, tenter: tenter, checkErr: refusal, wantErr: "so lym runs no code of the worktree under it; way forward: for a config not approved"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			checkedFrom := ""
			seams := tenterSeams{
				find: func() string { return tt.tenter },
				check: func(_ tenting.Confinement, dir string) (tenting.Check, error) {
					checkedFrom = dir
					return tenting.Check{}, tt.checkErr
				},
			}

			got, err := codeRunConfinement(tt.on, bolt, worktree, seams)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || got.Tenter != "" {
					t.Errorf("codeRunConfinement() = %+v, %v; want no confinement and an error holding %q", got, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("codeRunConfinement() error = %v", err)
			}
			if tt.wantConfigDir == "" {
				if got.Tenter != "" || checkedFrom != "" {
					t.Errorf("codeRunConfinement() = %+v, checked from %q; want the zero Confinement and no check", got, checkedFrom)
				}
				return
			}
			if got.Tenter != tt.tenter || got.ConfigDir != tt.wantConfigDir || checkedFrom != worktree {
				t.Errorf("codeRunConfinement() = %+v, checked from %q; want tenter %s, config dir %s, checked from %s", got, checkedFrom, tt.tenter, tt.wantConfigDir, worktree)
			}
		})
	}
}

// fixed returns a pane line that does not depend on the session's worktree.
func fixed(line string) func(string) string {
	return func(string) string { return line }
}
