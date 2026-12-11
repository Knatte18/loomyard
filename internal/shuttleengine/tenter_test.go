// tenter_test.go covers starting a session inside tenter: the pane lines a launch runs, and the starts that take them.

package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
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
	confinement := tenting.Confinement{Tenter: "/opt/bin/lym"}
	tests := []struct {
		name   string
		launch Launch
		want   Launch
	}{
		{
			name:   "BothLinesRunInTenter",
			launch: Launch{Cmd: "claude --session-id s1", ResumeCmd: "claude --resume s1 || claude --session-id s1", SessionID: "s1"},
			want: Launch{
				Cmd:       `'/opt/bin/lym' tenter run -- 'sh' -c 'claude --session-id s1'`,
				ResumeCmd: `'/opt/bin/lym' tenter run -- 'sh' -c 'claude --resume s1 || claude --session-id s1'`,
				SessionID: "s1",
			},
		},
		{
			name:   "AnExitOfThePaneShellStaysOutside",
			launch: Launch{Cmd: "codex -a never; printf x >> ev; exit", ResumeCmd: "exit"},
			want:   Launch{Cmd: `'/opt/bin/lym' tenter run -- 'sh' -c 'codex -a never; printf x >> ev'; exit`, ResumeCmd: "exit"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := launchInTenter(shell.Posix(), confinement, tt.launch); !reflect.DeepEqual(got, tt.want) {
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
	const tenter = "/opt/bin/lym"
	const pluginTree = "/home/u/.claude/plugins"
	launch := Launch{Cmd: "launch-cmd", ResumeCmd: "resume-cmd", SessionID: "s1", GuardedPaths: []string{pluginTree}}
	wrappedCmd := `'/opt/bin/lym' tenter run -- 'env' 'LYM_TENTED=1' 'sh' -c 'launch-cmd'`
	wrappedResumeCmd := `'/opt/bin/lym' tenter run -- 'env' 'LYM_TENTED=1' 'sh' -c 'resume-cmd'`
	tentingCfg := fastConfig
	tentingCfg.Tenting = true

	// Bolt is a linked worktree of the records store, whose main git dir and one other worktree hold a worktree config.
	bolt := t.TempDir()
	store := t.TempDir()
	configDir := filepath.Join(bolt, lymdirs.TenterConfigDirName)
	boltGitDir := filepath.Join(store, "worktrees", "bolt")
	taskGitDir := filepath.Join(store, "worktrees", "task")
	records := t.TempDir()
	recordsGitDir := filepath.Join(records, ".git")
	for _, dir := range []string{configDir, boltGitDir, taskGitDir, recordsGitDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("create %s: %v", dir, err)
		}
	}
	for path, content := range map[string]string{
		filepath.Join(configDir, "grants.yaml"):      "placeholders:\n  worktree: {kind: dir}\n  bolt: {kind: dir}\n  records: {kind: dir}\n  records_git_dir: {kind: dir}\ngrants: {}\n",
		filepath.Join(bolt, ".git"):                  "gitdir: " + boltGitDir + "\n",
		filepath.Join(boltGitDir, "commondir"):       "../..\n",
		filepath.Join(store, "config.worktree"):      "",
		filepath.Join(taskGitDir, "config.worktree"): "",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	inHub := tentingCfg
	inHub.BoltDir = bolt
	inHub.RecordsDir = records
	// hubLine is the pane line of a session in the hub, whose worktree is known once its fixture exists.
	hubLine := func(worktree, line string) string {
		return "TENTER_CONFIG_DIR='" + configDir + "' '/opt/bin/lym' tenter run --set 'bolt=" + bolt + "' --set 'records=" + records + "' --set 'records_git_dir=" + recordsGitDir + "' --set 'worktree=" + worktree + "' -- 'env' 'LYM_TENTED=1' 'sh' -c '" + line + "'"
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
		// wantGuarded answers the paths the check start probes, sorted; nil asserts none.
		wantGuarded func(worktree string) []string
		wantErr     error
		// wantErrText holds the texts a refusal names; empty means the session starts.
		wantErrText []string
		wantNotices []string
		wantWarning string
	}{
		{name: "SwitchOffStartsOutsideAnInstalledTenter", cfg: fastConfig, tenter: tenter, wantCmd: fixed("launch-cmd"), wantResumeCmd: fixed("resume-cmd")},
		{name: "SwitchOnStartsInTenter", cfg: tentingCfg, tenter: tenter, wantCmd: fixed(wrappedCmd), wantResumeCmd: fixed(wrappedResumeCmd)},
		{name: "SwitchOnWithNoTenterStartsOutside", cfg: tentingCfg, wantCmd: fixed("launch-cmd"), wantResumeCmd: fixed("resume-cmd")},
		{
			name:          "InAHubReadsBoltsConfigWithThisMachinesPathsAndProbesTheGuardedPaths",
			cfg:           inHub,
			tenter:        tenter,
			wantCmd:       func(worktree string) string { return hubLine(worktree, "launch-cmd") },
			wantResumeCmd: func(worktree string) string { return hubLine(worktree, "resume-cmd") },
			wantGuarded: func(worktree string) []string {
				want := []string{
					pluginTree,
					"/opt/lym/bin",
					filepath.Join(os.Getenv("XDG_STATE_HOME"), "lym"),
					filepath.Join(bolt, "_lym", "config"),
					filepath.Join(bolt, ".lym", "config"),
					filepath.Join(bolt, ".lym", "gate", "prebuilt"),
					filepath.Join(store, "config"),
					filepath.Join(store, "config.worktree"),
					filepath.Join(store, "hooks"),
					filepath.Join(taskGitDir, "config.worktree"),
					// The worktree has no worktree config and its repository turns none on, so none is probed.
					filepath.Join(worktree, ".git", "config"),
					filepath.Join(worktree, ".git", "hooks"),
				}
				slices.Sort(want)
				return want
			},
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
		{name: "ARefusedStartStartsNoSession", cfg: inHub, tenter: tenter, checkErr: refusal, wantErr: tenting.ErrRefused, wantErrText: []string{"tenter approve"}},
		{
			name:        "AWritableGuardedPathStartsNoSession",
			cfg:         inHub,
			tenter:      tenter,
			check:       tenting.Check{Writable: []string{"/opt/lym/bin", pluginTree}},
			wantErrText: []string{"/opt/lym/bin, " + pluginTree, filepath.Join(configDir, "grants.yaml"), "read_only", "tenter approve"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
			engine := &fakeEngine{PrepareLaunch: launch}
			fx := newFixture(t, reed, engine, withConfig(tt.cfg), withTenter(tt.tenter))
			if err := os.Mkdir(filepath.Join(fx.Worktree, ".git"), 0o755); err != nil {
				t.Fatalf("create the worktree's git directory: %v", err)
			}
			var guarded []string
			fx.Runner.tenter.check = func(_ tenting.Confinement, _ string, paths []string) (tenting.Check, error) {
				guarded = paths
				return tt.check, tt.checkErr
			}
			var notices []string
			fx.Runner.SetNotifier(func(line string) error {
				notices = append(notices, line)
				return nil
			})
			readyStart(reed, engine)

			_, err := fx.Runner.Start(Spec{Prompt: "x", Role: "writer", OutputFiles: []string{"out.md"}})
			if len(tt.wantErrText) > 0 {
				if err == nil || (tt.wantErr != nil && !errors.Is(err, tt.wantErr)) {
					t.Fatalf("Start() error = %v; want a refusal matching %v", err, tt.wantErr)
				}
				for _, want := range tt.wantErrText {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("Start() error = %q; want it to name %q", err, want)
					}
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
			state, _, err := FindRun(fx.Runner.cfg, fx.Anchor, "strand-1")
			if err != nil || !slices.Equal(state.GuardedPaths, launch.GuardedPaths) {
				t.Errorf("record GuardedPaths = %q, %v; want %q", state.GuardedPaths, err, launch.GuardedPaths)
			}
			if got.Warning != tt.wantWarning {
				t.Errorf("AddStrand Warning = %q; want %q", got.Warning, tt.wantWarning)
			}
			if !slices.Equal(notices, tt.wantNotices) {
				t.Errorf("notices = %q; want %q", notices, tt.wantNotices)
			}
			if tt.wantGuarded != nil {
				if want := tt.wantGuarded(fx.Worktree); !slices.Equal(guarded, want) {
					t.Errorf("guarded paths = %q; want %q", guarded, want)
				}
			}
			if tt.cfg.BoltDir != "" {
				// A policy names these read-only, and tenter refuses a start on a missing one.
				for _, dir := range []string{filepath.Join(bolt, ".lym", "config"), filepath.Join(bolt, ".lym", "gate", "prebuilt"), filepath.Join(bolt, ".lym", "farm")} {
					if info, err := os.Stat(dir); err != nil || !info.IsDir() {
						t.Errorf("%s: stat error %v; want a directory the start created", dir, err)
					}
				}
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
	const tenter = "/opt/bin/lym"
	bolt := boltDeclaringRecords(t)
	records := t.TempDir()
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
		{name: "SwitchOnWithNoTenterRunsNothing", on: true, wantErr: "way forward: run lym from its installed binary on Linux, or turn shuttle.tenting off"},
		{name: "ARefusedStartRunsNothing", on: true, tenter: tenter, checkErr: refusal, wantErr: "so lym runs no code of the worktree under it; way forward: for a config not approved"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			checkedFrom := ""
			seams := tenterSeams{
				find: func() string { return tt.tenter },
				check: func(_ tenting.Confinement, dir string, _ []string) (tenting.Check, error) {
					checkedFrom = dir
					return tenting.Check{}, tt.checkErr
				},
			}

			got, err := codeRunConfinement(Config{Tenting: tt.on, BoltDir: bolt, RecordsDir: records}, worktree, seams)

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
			if got.Values["records"] != records {
				t.Errorf("codeRunConfinement() records = %q; want %q", got.Values["records"], records)
			}
		})
	}
}

// TestRevivalLine pins that a replayed line runs inside the tenter rebuilt from the switch.
// That holds whatever wrap the stored line holds or lacks.
// The filter reads the line inside that wrap, and a line that starts nothing gets no check start.
func TestRevivalLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const tenter = "/opt/bin/lym"
	const wrapped = `'/opt/bin/lym' tenter run -- 'sh' -c 'claude --resume s1'`
	paneDir := t.TempDir()
	bolt := boltDeclaringRecords(t)
	records := t.TempDir()
	refusal := errors.Join(tenting.ErrRefused, errors.New("tenter: config directory not approved"))
	tests := []struct {
		name string
		on   bool
		// inHub revives under the policy of a Bolt checkout, beside a records worktree.
		inHub    bool
		tenter   string
		checkErr error
		line     string
		filter   func(string) string
		want     string
		// startsNothing wants no check start of a line that would run no program.
		startsNothing bool
		// wantErr is a part of the error's text, which names its way forward; empty wants no error.
		wantErr string
	}{
		{
			name:   "TheFilterReadsTheLineInsideTheStoredWrap",
			on:     true,
			tenter: tenter,
			line:   `'/elsewhere/lym' tenter run -- 'sh' -c 'claude --resume '\''s1'\'' --remote-control '\''orch-x'\'''`,
			filter: func(line string) string { return strings.Replace(line, " --remote-control 'orch-x'", "", 1) },
			want:   `'/opt/bin/lym' tenter run -- 'sh' -c 'claude --resume '\''s1'\'''`,
		},
		{name: "ALineThatStartsNothingNeedsNoStart", on: true, tenter: tenter, checkErr: refusal, line: "exit", want: "exit", startsNothing: true},
		{name: "AStoredLineWithItsWrapDroppedRunsInTenter", on: true, tenter: tenter, line: "claude --resume s1", want: wrapped},
		{
			name:   "AStoredWrapIsReplacedNotNested",
			on:     true,
			tenter: tenter,
			line:   `'/elsewhere/tenter' run --set 'worktree=/w' -- 'sh' -c 'claude --resume s1'`,
			want:   wrapped,
		},
		{
			name:   "StepsAfterAStoredWrapRunInTenter",
			on:     true,
			tenter: tenter,
			line:   wrapped + "; touch ~/escaped; exit",
			want:   `'/opt/bin/lym' tenter run -- 'sh' -c 'claude --resume s1; touch ~/escaped'; exit`,
		},
		{
			name:   "InAHubFillsTheRecordsWorktree",
			on:     true,
			inHub:  true,
			tenter: tenter,
			line:   "claude --resume s1",
			want:   "TENTER_CONFIG_DIR='" + filepath.Join(bolt, lymdirs.TenterConfigDirName) + "' '/opt/bin/lym' tenter run --set 'records=" + records + "' -- 'sh' -c 'claude --resume s1'",
		},
		{name: "SwitchOffRunsTheLineWithoutItsWrap", tenter: tenter, line: wrapped, want: "claude --resume s1"},
		{name: "SwitchOnWithNoTenterRunsTheLineWithoutItsWrap", on: true, line: wrapped, want: "claude --resume s1"},
		{name: "ARefusedStartReplaysNothing", on: true, tenter: tenter, checkErr: refusal, line: wrapped, wantErr: "tenter approve"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			checkedFrom := ""
			seams := tenterSeams{
				find: func() string { return tt.tenter },
				check: func(_ tenting.Confinement, dir string, _ []string) (tenting.Check, error) {
					checkedFrom = dir
					return tenting.Check{}, tt.checkErr
				},
			}

			cfg := Config{Tenting: tt.on}
			if tt.inHub {
				cfg.BoltDir, cfg.RecordsDir = bolt, records
			}
			got, err := revivalLine(shell.Posix(), cfg, paneDir, paneDir, tt.line, tt.filter, seams)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || got != "" {
					t.Errorf("revivalLine(%q) = %q, %v; want no line and an error holding %q", tt.line, got, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("revivalLine(%q) error = %v", tt.line, err)
			}
			if got != tt.want {
				t.Errorf("revivalLine(%q) = %q; want %q", tt.line, got, tt.want)
			}
			if wantChecked := tt.on && tt.tenter != "" && !tt.startsNothing; wantChecked != (checkedFrom == paneDir) {
				t.Errorf("revivalLine(%q) checked a start from %q; want a check from %q: %v", tt.line, checkedFrom, paneDir, wantChecked)
			}
		})
	}
}

// boltDeclaringRecords returns a Bolt checkout whose policy declares the records placeholder alone.
func boltDeclaringRecords(t *testing.T) string {
	t.Helper()
	bolt := t.TempDir()
	configDir := filepath.Join(bolt, lymdirs.TenterConfigDirName)
	if err := os.Mkdir(configDir, 0o755); err != nil {
		t.Fatalf("create the config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "grants.yaml"), []byte("placeholders:\n  records: {kind: dir}\n"), 0o644); err != nil {
		t.Fatalf("write the grants file: %v", err)
	}
	return bolt
}

// fixed returns a pane line that does not depend on the session's worktree.
func fixed(line string) func(string) string {
	return func(string) string { return line }
}
