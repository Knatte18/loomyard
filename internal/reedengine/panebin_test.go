// panebin_test.go hermetically covers panebin.go's composition:
// paneBinPrelude and composePaneLaunchLine, driven directly against injected inputs with no tmux and no process spawned.
// Every case passes a stub executable lookup: under go test the live os.Executable() value is the test binary's path;
// composePaneLaunchLine builds no prelude from that path, so no case here reads it.
// The stageLaunchScript cases at the end cover the per-strand launch script file.
// The unexported test functions are subtests of the verb-family tests in verbfamilies_test.go.

package reedengine

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins the prelude's own shape per dialect: one line, the PATH prepend of the executable's directory before the LYM_BIN export of the full path, joined by "; "; its covering tests run this code without asserting it
func TestPaneBinPrelude_ComposesPrependThenExport(t *testing.T) {
	tiergate.Require(t, 0)
	dialects := []struct {
		name string
		sh   shell.Shell
	}{
		{"posix", shell.Posix()},
		{"pwsh", shell.Pwsh()},
	}
	const exe = "/opt/lym/bin/lym"
	dir := filepath.Dir(exe)

	for _, d := range dialects {
		t.Run(d.name, func(t *testing.T) {
			got := paneBinPrelude(d.sh, exe)

			if strings.Contains(got, "\n") {
				t.Errorf("paneBinPrelude(%s, %q) = %q, want a single line with no newline", d.name, exe, got)
			}

			prependIdx := strings.Index(got, dir)
			if prependIdx < 0 {
				t.Fatalf("paneBinPrelude(%s, %q) = %q, want it to name the executable's parent directory %q", d.name, exe, got, dir)
			}
			exportIdx := strings.Index(got, exe)
			if exportIdx < 0 {
				t.Fatalf("paneBinPrelude(%s, %q) = %q, want it to name the full executable path %q", d.name, exe, got, exe)
			}
			// The directory is a prefix of exe, so the first occurrence of dir inside got may be
			// the one inside the export statement rather than the prepend.
			// agentname.LymBinEnv is unique to the export statement.
			exportStmtIdx := strings.Index(got, agentname.LymBinEnv)
			if exportStmtIdx < 0 {
				t.Fatalf("paneBinPrelude(%s, %q) = %q, want it to carry the %s export", d.name, exe, got, agentname.LymBinEnv)
			}
			if prependIdx >= exportStmtIdx {
				t.Errorf("paneBinPrelude(%s, %q) = %q, want the PATH prepend to appear before the %s export", d.name, exe, got, agentname.LymBinEnv)
			}

			wantJoiner := "; "
			if !strings.Contains(got, wantJoiner) {
				t.Errorf("paneBinPrelude(%s, %q) = %q, want the two statements joined by %q", d.name, exe, got, wantJoiner)
			}
			wantPrepend := d.sh.PrependPathEntry(dir)
			wantExport := d.sh.ExportEnv(agentname.LymBinEnv, exe)
			want := wantPrepend + wantJoiner + wantExport
			if got != want {
				t.Errorf("paneBinPrelude(%s, %q) = %q, want %q", d.name, exe, got, want)
			}
		})
	}
}

// This test captures the process-global logger, so it does not run in parallel.
func testComposePaneLaunchLine(t *testing.T) {
	const (
		exe       = "/opt/lym/bin/lym"
		launchCmd = "claude --continue"
		name      = "tst:wt:driver"
		parent    = "tst:wt:orch"
		guid      = "strand-guid-1"
	)
	noExecutable := errors.New("executable path unresolvable")
	nameExport := func(sh shell.Shell) string { return sh.ExportEnv(agentname.StrandNameEnv, name) }
	parentExport := func(sh shell.Shell) string { return sh.ExportEnv(agentname.ParentEnv, parent) }

	tests := []struct {
		name       string
		executable error
		cmd        string
		strand     string
		parent     string
		want       func(sh shell.Shell) string
	}{
		{
			name: "PreludeThenCommand",
			cmd:  launchCmd,
			want: func(sh shell.Shell) string {
				return sh.Chain(paneBinPrelude(sh, exe), buildServerExports(sh), launchCmd)
			},
		},
		{
			// The shape a strand added with no command produces (for example `lym reed add` without `--cmd`).
			name: "EmptyCmdEmitsThePreludeAlone",
			want: func(sh shell.Shell) string { return sh.Chain(paneBinPrelude(sh, exe), buildServerExports(sh)) },
		},
		{
			name:   "NameExportWithoutParent",
			cmd:    launchCmd,
			strand: name,
			want: func(sh shell.Shell) string {
				return sh.Chain(paneBinPrelude(sh, exe), buildServerExports(sh), nameExport(sh), launchCmd)
			},
		},
		{
			name:   "NameAndParentExports",
			cmd:    launchCmd,
			strand: name,
			parent: parent,
			want: func(sh shell.Shell) string {
				return sh.Chain(paneBinPrelude(sh, exe), buildServerExports(sh), nameExport(sh), parentExport(sh), launchCmd)
			},
		},
		{
			name:       "ExecutableErrorPassesTheCommandThrough",
			executable: noExecutable,
			cmd:        launchCmd,
			want:       func(sh shell.Shell) string { return sh.Chain(buildServerExports(sh), launchCmd) },
		},
		{
			name:       "ExecutableErrorWithEmptyCommandIsTheBuildServerExportsAlone",
			executable: noExecutable,
			want:       func(sh shell.Shell) string { return buildServerExports(sh) },
		},
		{
			name:       "ExportsSurviveAnExecutableError",
			executable: noExecutable,
			cmd:        launchCmd,
			strand:     name,
			parent:     parent,
			want: func(sh shell.Shell) string {
				return sh.Chain(buildServerExports(sh), nameExport(sh), parentExport(sh), launchCmd)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			executablePath := func() (string, error) {
				if tt.executable != nil {
					return "", tt.executable
				}
				return exe, nil
			}
			for _, sh := range launchScriptDialects() {
				buf := logcapture.CaptureVerbose(t)

				got := composePaneLaunchLine(sh, executablePath, tt.cmd, guid, tt.strand, tt.parent)

				if want := tt.want(sh); got != want {
					t.Errorf("composePaneLaunchLine(...) = %q, want %q", got, want)
				}
				for _, export := range []string{sh.ExportEnv("MSBUILDDISABLENODEREUSE", "1"), sh.ExportEnv("DOTNET_CLI_USE_MSBUILD_SERVER", "0")} {
					if !strings.Contains(got, export) {
						t.Errorf("composePaneLaunchLine(...) = %q, want it to hold %q", got, export)
					}
				}
				if strings.Contains(got, "\n") {
					t.Errorf("composePaneLaunchLine(...) = %q, want a single line with no newline", got)
				}
				if tt.cmd == "" && strings.HasSuffix(got, "; ") {
					t.Errorf("composePaneLaunchLine(...) = %q, want no trailing separator", got)
				}
				if tt.executable != nil {
					if strings.Contains(got, agentname.LymBinEnv) {
						t.Errorf("composePaneLaunchLine(...) = %q, want no %s prelude", got, agentname.LymBinEnv)
					}
					if !strings.Contains(buf.String(), guid) {
						t.Errorf("captured log output = %q, want it to name the strand %q", buf.String(), guid)
					}
				}
			}
		})
	}
}

// This test captures the process-global logger, so it does not run in parallel.
func testComposeLinesDropPreludeForTestBinary(t *testing.T) {
	tests := []struct {
		name    string
		compose func(sh shell.Shell) string
	}{
		{"PaneLaunchLine", func(sh shell.Shell) string {
			return composePaneLaunchLine(sh, os.Executable, "claude --continue", "guid", "tst:wt:driver", "")
		}},
		{"WindowCommand", func(sh shell.Shell) string {
			return composeWindowCommand(sh, os.Executable, []string{"reed", "attach"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, sh := range launchScriptDialects() {
				logs := logcapture.CaptureVerbose(t)

				got := tt.compose(sh)

				if strings.Contains(got, agentname.LymBinEnv) {
					t.Errorf("%s = %q; want no %s prelude", tt.name, got, agentname.LymBinEnv)
				}
				if !strings.Contains(logs.String(), "could not resolve this binary") {
					t.Errorf("log = %q; want the named warning that the prelude is dropped", logs.String())
				}
			}
		})
	}
}

// This test captures the process-global logger, so it does not run in parallel.
func testPaneEnvExports(t *testing.T) {
	const guid = "strand-guid-env"
	readFailed := errors.New("env.yaml unreadable")
	tests := []struct {
		name    string
		paneEnv func() (map[string]string, error)
		want    func(sh shell.Shell) string
		wantLog bool
	}{
		{
			name: "NoPaneEnvExportsNothing",
			want: func(shell.Shell) string { return "" },
		},
		{
			name:    "EmptyAnswerExportsNothing",
			paneEnv: func() (map[string]string, error) { return map[string]string{}, nil },
			want:    func(shell.Shell) string { return "" },
		},
		{
			name: "VariablesExportInNameOrder",
			paneEnv: func() (map[string]string, error) {
				return map[string]string{"MODE": "ci", "COMMONLIB_REPO": "/home/me/common lib"}, nil
			},
			want: func(sh shell.Shell) string {
				return sh.Chain(sh.ExportEnv("COMMONLIB_REPO", "/home/me/common lib"), sh.ExportEnv("MODE", "ci"))
			},
		},
		{
			name: "BuildServerSwitchesAreLeftOut",
			paneEnv: func() (map[string]string, error) {
				return map[string]string{"MODE": "ci", proc.BuildServerOffEnv[0].Name: "not-lyms-value"}, nil
			},
			want: func(sh shell.Shell) string { return sh.ExportEnv("MODE", "ci") },
		},
		{
			name:    "FailedReadExportsNothing",
			paneEnv: func() (map[string]string, error) { return nil, readFailed },
			want:    func(shell.Shell) string { return "" },
			wantLog: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := &Engine{geom: Geometry{PaneEnv: tt.paneEnv}}
			for _, sh := range launchScriptDialects() {
				buf := logcapture.CaptureVerbose(t)

				got := e.paneEnvExports(sh, guid)

				if want := tt.want(sh); got != want {
					t.Errorf("paneEnvExports(...) = %q, want %q", got, want)
				}
				if logged := strings.Contains(buf.String(), guid); logged != tt.wantLog {
					t.Errorf("captured log output = %q; want it to name the strand %q: %v", buf.String(), guid, tt.wantLog)
				}
			}
		})
	}
}

// launchScriptDialects returns the POSIX and PowerShell dialects.
func launchScriptDialects() []shell.Shell {
	return []shell.Shell{shell.Posix(), shell.Pwsh()}
}

func testStageLaunchScript(t *testing.T) {
	tests := []struct {
		name  string
		lines []string
	}{
		{"WritesLineAndReturnsSource", []string{"echo hi"}},
		{"EmptyLineWritesANewlineOnlyScript", []string{""}},
		{"RegenerateReplacesContent", []string{"one", "two"}},
	}
	for _, tt := range tests {
		for _, sh := range launchScriptDialects() {
			t.Run(tt.name, func(t *testing.T) {
				launchDir := t.TempDir()
				path := launchScriptPath(sh, launchDir, "g")

				var got string
				for _, line := range tt.lines {
					got = stageLaunchScript(sh, launchDir, "g", line)
				}

				if want := sh.Source(path); got != want {
					t.Errorf("payload = %q, want %q", got, want)
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if want := tt.lines[len(tt.lines)-1] + "\n"; string(data) != want {
					t.Errorf("content = %q, want %q", data, want)
				}
				entries, err := os.ReadDir(launchDir)
				if err != nil {
					t.Fatal(err)
				}
				if len(entries) != 1 {
					t.Errorf("launch dir holds %d entries, want 1", len(entries))
				}
				if runtime.GOOS != "windows" {
					info, err := os.Stat(path)
					if err != nil {
						t.Fatal(err)
					}
					if info.Mode().Perm() != 0o644 {
						t.Errorf("mode = %o, want 644", info.Mode().Perm())
					}
				}
			})
		}
	}
}

func testStageLaunchScriptWriteFailure(t *testing.T) {
	sh := shell.Posix()
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	launchDir := filepath.Join(blocker, "launch")
	buf := logcapture.CaptureVerbose(t)
	got := stageLaunchScript(sh, launchDir, "strand-x", "echo hi")
	if got != "echo hi" {
		t.Errorf("payload = %q, want the composed line", got)
	}
	out := buf.String()
	if !strings.Contains(out, "strand-x") || !strings.Contains(out, launchScriptPath(sh, launchDir, "strand-x")) {
		t.Errorf("log %q does not name the strand and path", out)
	}

	parent := t.TempDir()
	if got := stageLaunchScript(sh, filepath.Join(parent, "launch"), "../escape", "echo hi"); got != "echo hi" {
		t.Errorf("payload for a traversing guid = %q, want the composed line", got)
	}
	if _, err := os.Stat(filepath.Join(parent, "escape.sh")); !os.IsNotExist(err) {
		t.Errorf("stat of the script a traversing guid names: err = %v, want not-exist", err)
	}
}

// This test captures the process-global logger, so it does not run in parallel.
func testComposeSwitchCommand(t *testing.T) {
	const (
		exe        = "/opt/it's#here/lym"
		socketPath = "/tmp/tmux-1000/it's#socket"
		tmuxPath   = "/usr/local/it's#bin/tmux"
	)
	pinnedOn := func(sh shell.Shell) pinnedLym {
		return pinnedLym{sh: sh, exe: exe, socketPath: socketPath, tmuxPath: tmuxPath}
	}
	for _, next := range []bool{false, true} {
		direction := "--prev"
		if next {
			direction = "--next"
		}
		t.Run(direction, func(t *testing.T) {
			sh := shell.Posix()

			got := composeSwitchCommand(pinnedOn(sh), next)

			want := sh.Invoke(exe) + " reed switch " + direction + " --socket " + sh.Quote(socketPath) + " --client #{q:client_name} --tmux " + sh.Quote(tmuxPath)
			want = strings.ReplaceAll(want, "#{q:client_name}", "\x00")
			want = strings.ReplaceAll(want, "#", "##")
			want = strings.ReplaceAll(want, "\x00", "#{q:client_name}")
			if got != want {
				t.Errorf("composeSwitchCommand(%v) = %q, want %q", next, got, want)
			}
		})
	}

	t.Run("unresolvable executable pins nothing", func(t *testing.T) {
		tmuxStandIn := filepath.Join(t.TempDir(), "tmux")
		if err := os.WriteFile(tmuxStandIn, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatalf("WriteFile tmux stand-in: %v", err)
		}
		e := newTestEngine(t)
		e.cfg.Tmux = tmuxStandIn
		e.executablePath = func() (string, error) { return "", errors.New("no executable") }
		installFakeTmux(t, e).answerFormat("#{socket_path}", socketPath, nil)
		logs := logcapture.CaptureVerbose(t)

		got, _ := e.bindingLinesLocked()

		if got != (bindingLines{}) {
			t.Errorf("bindingLinesLocked with an unresolvable executable = %+v, want no lines", got)
		}
		if count := strings.Count(logs.String(), "could not resolve this binary"); count != 1 {
			t.Errorf("log = %q, holds %d warnings on the executable, want 1", logs.String(), count)
		}
	})

	t.Run("follow", func(t *testing.T) {
		sh := shell.Posix()

		got := composeFollowCommand(pinnedOn(sh))

		want := sh.Invoke(exe) + " reed follow --socket " + sh.Quote(socketPath) + " --session #{q:session_name} --tmux " + sh.Quote(tmuxPath)
		want = strings.ReplaceAll(want, "#{q:session_name}", "\x00")
		want = strings.ReplaceAll(want, "#", "##")
		want = strings.ReplaceAll(want, "\x00", "#{q:session_name}")
		if got != want {
			t.Errorf("composeFollowCommand = %q, want %q", got, want)
		}
	})

	buttonTests := []struct {
		name string
		sh   shell.Shell
		want string
	}{
		{
			"button/posix",
			shell.Posix(),
			`cd #{@lym_button_dir} >/dev/null 2>&1; '/opt/it'\''s##here/lym' reed button --socket '/tmp/tmux-1000/it'\''s##socket' --tmux '/usr/local/it'\''s##bin/tmux' --session #{q:session_name} --range #{q:mouse_status_range} --client #{q:client_name} >/dev/null 2>&1; exit 0`,
		},
		{
			"button/pwsh",
			shell.Pwsh(),
			`Set-Location -LiteralPath #{@lym_button_dir} *> $null; & '/opt/it''s##here/lym' reed button --socket '/tmp/tmux-1000/it''s##socket' --tmux '/usr/local/it''s##bin/tmux' --session #{q:session_name} --range #{q:mouse_status_range} --client #{q:client_name} *> $null; exit 0`,
		},
	}
	for _, tt := range buttonTests {
		t.Run(tt.name, func(t *testing.T) {
			if got := composeButtonCommand(pinnedOn(tt.sh)); got != tt.want {
				t.Errorf("composeButtonCommand = %q, want %q", got, tt.want)
			}
		})
	}

	slackTests := []struct {
		name string
		sh   shell.Shell
		got  func(lym pinnedLym) string
		want string
	}{
		{
			"slack toggle/posix",
			shell.Posix(),
			composeSlackToggleCommand,
			`cd #{@lym_button_dir} >/dev/null 2>&1; '/opt/it'\''s##here/lym' slack toggle #{q:mouse_status_range} --socket '/tmp/tmux-1000/it'\''s##socket' --tmux '/usr/local/it'\''s##bin/tmux' --client #{q:client_name} >/dev/null 2>&1; exit 0`,
		},
		{
			"slack toggle/pwsh",
			shell.Pwsh(),
			composeSlackToggleCommand,
			`Set-Location -LiteralPath #{@lym_button_dir} *> $null; & '/opt/it''s##here/lym' slack toggle #{q:mouse_status_range} --socket '/tmp/tmux-1000/it''s##socket' --tmux '/usr/local/it''s##bin/tmux' --client #{q:client_name} *> $null; exit 0`,
		},
		{
			"rc click/posix",
			shell.Posix(),
			composeRemoteControlClickCommand,
			`cd #{@lym_button_dir} >/dev/null 2>&1; '/opt/it'\''s##here/lym' orch rc-on --socket '/tmp/tmux-1000/it'\''s##socket' --tmux '/usr/local/it'\''s##bin/tmux' --client #{q:client_name} >/dev/null 2>&1; exit 0`,
		},
		{
			"rc click/pwsh",
			shell.Pwsh(),
			composeRemoteControlClickCommand,
			`Set-Location -LiteralPath #{@lym_button_dir} *> $null; & '/opt/it''s##here/lym' orch rc-on --socket '/tmp/tmux-1000/it''s##socket' --tmux '/usr/local/it''s##bin/tmux' --client #{q:client_name} *> $null; exit 0`,
		},
		{
			"autonomy click/posix",
			shell.Posix(),
			composeAutonomyClickCommand,
			`cd #{@lym_orch_dir} >/dev/null 2>&1 || exit 0; '/opt/it'\''s##here/lym' beam autonomy-set #{?#{m:*autonomy-inherited*,#{@lym_autonomy_state}},off,#{?#{m:*autonomy-on*,#{@lym_autonomy_state}},#{?#{m:*autonomy-beam*,#{@lym_autonomy_state}},inherit,off},on}} --socket '/tmp/tmux-1000/it'\''s##socket' --tmux '/usr/local/it'\''s##bin/tmux' --client #{q:client_name} >/dev/null 2>&1; exit 0`,
		},
		{
			"autonomy click/pwsh",
			shell.Pwsh(),
			composeAutonomyClickCommand,
			`Set-Location -LiteralPath #{@lym_orch_dir} *> $null || exit 0; & '/opt/it''s##here/lym' beam autonomy-set #{?#{m:*autonomy-inherited*,#{@lym_autonomy_state}},off,#{?#{m:*autonomy-on*,#{@lym_autonomy_state}},#{?#{m:*autonomy-beam*,#{@lym_autonomy_state}},inherit,off},on}} --socket '/tmp/tmux-1000/it''s##socket' --tmux '/usr/local/it''s##bin/tmux' --client #{q:client_name} *> $null; exit 0`,
		},
		{
			"farm click/posix",
			shell.Posix(),
			composeFarmClickCommand,
			`cd #{@lym_button_dir} >/dev/null 2>&1 || exit 0; '/opt/it'\''s##here/lym' gate farm throttle #{?#{m:*throttled*,#{@lym_farm_status}},off,on} --socket '/tmp/tmux-1000/it'\''s##socket' --tmux '/usr/local/it'\''s##bin/tmux' --client #{q:client_name} >/dev/null 2>&1; exit 0`,
		},
		{
			"copy/posix",
			shell.Posix(),
			composeCopyCommand,
			`'/opt/it'\''s#here/lym' reed copy --socket '/tmp/tmux-1000/it'\''s#socket' --tmux '/usr/local/it'\''s#bin/tmux'`,
		},
		{
			"marking copy/posix",
			shell.Posix(),
			composeMarkingCopyCommand,
			`'/opt/it'\''s##here/lym' reed copy --socket '/tmp/tmux-1000/it'\''s##socket' --tmux '/usr/local/it'\''s##bin/tmux' --client #{q:client_name}`,
		},
	}
	for _, tt := range slackTests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.got(pinnedOn(tt.sh)); got != tt.want {
				t.Errorf("%s = %q, want %q", tt.name, got, tt.want)
			}
		})
	}
}
