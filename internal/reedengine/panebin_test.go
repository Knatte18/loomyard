// panebin_test.go hermetically covers panebin.go's composition:
// paneBinPrelude and composePaneLaunchLine, driven directly against injected inputs with no tmux and no process spawned.
// Every case passes a stub executable lookup: under go test the live os.Executable() value is the test binary's path;
// PATTERN-child-processes bars re-exec'ing it, so no case here reads it.
// The stageLaunchScript cases at the end cover the per-strand launch script file.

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

// TestPaneBinPrelude_ComposesPrependThenExport drives paneBinPrelude directly, once per dialect.
//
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
			// Locate the export statement itself via agentname.LymBinEnv, which is unique to it, and compare positions against that.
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

// TestComposePaneLaunchLine drives composePaneLaunchLine in both dialects with an injected executable path:
// the prelude, then the .NET build-server exports, the name export (always when a name is told);
// the parent export (only when a parent is told), then the command, all on one line;
// an empty command emits the prelude and exports alone with no trailing separator;
// and a failed executable lookup drops only the prelude;
// the command and exports pass through with a warning naming the strand.
// It captures the process-global logger, so it does not run in parallel.
//
//testtiming:keep pins the composed pane launch line per dialect: prelude, name and parent exports then the command on one line, the prelude alone for an empty command, and only the prelude dropped with a warning naming the strand when the executable cannot be resolved; its covering tests run this code without asserting it
func TestComposePaneLaunchLine(t *testing.T) {
	tiergate.Require(t, 0)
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

				got, gotExe := composePaneLaunchLine(sh, executablePath, tt.cmd, guid, tt.strand, tt.parent)

				wantExe := exe
				if tt.executable != nil {
					wantExe = ""
				}
				if gotExe != wantExe {
					t.Errorf("composePaneLaunchLine(...) executable = %q, want %q", gotExe, wantExe)
				}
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

// TestComposeLines_DropThePreludeForTheTestBinary pins the pane launch line and the window command.
// Both drop the lym-bin prelude when the executable lookup answers the running test binary.
// It captures the process-global logger, so it does not run in parallel.
func TestComposeLines_DropThePreludeForTheTestBinary(t *testing.T) {
	tiergate.Require(t, 0)

	tests := []struct {
		name    string
		compose func(sh shell.Shell) string
	}{
		{"PaneLaunchLine", func(sh shell.Shell) string {
			line, _ := composePaneLaunchLine(sh, os.Executable, "claude --continue", "guid", "tst:wt:driver", "")
			return line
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

// TestPaneEnvExports pins per dialect that a strand pane exports the geometry's PaneEnv variables in name order.
// It also pins that no PaneEnv, an empty answer and a failed read each export nothing;
// the failure is logged, naming the strand.
// It is not parallel, since it captures the process-global logger.
func TestPaneEnvExports(t *testing.T) {
	tiergate.Require(t, 0)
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

// launchScriptDialects lists both dialects for the composePaneLaunchLine and stageLaunchScript cases.
func launchScriptDialects() []shell.Shell {
	return []shell.Shell{shell.Posix(), shell.Pwsh()}
}

// TestStageLaunchScript pins per dialect that the payload is the dialect's source command for the script path,
// the file holds the last staged line and a newline (an empty line still writes a newline-only script),
// regenerating replaces the content without leftovers, and the script carries 0o644 on non-Windows hosts.
func TestStageLaunchScript(t *testing.T) {
	tiergate.Require(t, 0)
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

// TestStageLaunchScript_WriteFailureDegrades checks an unwritable directory returns the line and warns.
// A strand GUID that would leave the directory returns the line too and writes no file.
//
//testtiming:keep pins an unwritable launch directory returning the composed line unchanged and logging the strand and script path, and a traversing guid writing no file; its covering tests run this code without asserting it
func TestStageLaunchScript_WriteFailureDegrades(t *testing.T) {
	tiergate.Require(t, 0)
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

// TestComposeSwitchCommand pins the switch command a key binding runs and the follow command the follow button runs.
// The pinned tokens are quoted once and have every # doubled.
// #{q:client_name} or #{q:session_name} stays an unquoted word; an unresolvable executable pins nothing.
// It captures the process-global logger, so it does not run in parallel.
//
//testtiming:keep pins the exact composed shell lines per dialect and the named warning of each unresolvable executable
func TestComposeSwitchCommand(t *testing.T) {
	tiergate.Require(t, 0)
	const (
		exe        = "/opt/it's#here/lym"
		socketPath = "/tmp/tmux-1000/it's#socket"
		tmuxPath   = "/usr/local/it's#bin/tmux"
	)
	for _, next := range []bool{false, true} {
		direction := "--prev"
		if next {
			direction = "--next"
		}
		t.Run(direction, func(t *testing.T) {
			executablePath := func() (string, error) { return exe, nil }
			sh := shell.Posix()

			got, ok := composeSwitchCommand(sh, executablePath, next, socketPath, tmuxPath)

			want := sh.Invoke(exe) + " reed switch " + direction + " --socket " + sh.Quote(socketPath) + " --client #{q:client_name} --tmux " + sh.Quote(tmuxPath)
			want = strings.ReplaceAll(want, "#{q:client_name}", "\x00")
			want = strings.ReplaceAll(want, "#", "##")
			want = strings.ReplaceAll(want, "\x00", "#{q:client_name}")
			if !ok || got != want {
				t.Errorf("composeSwitchCommand(%v) = (%q, %v), want (%q, true)", next, got, ok, want)
			}
		})
	}

	t.Run("unresolvable executable pins nothing", func(t *testing.T) {
		executablePath := func() (string, error) { return "", errors.New("no executable") }
		logs := logcapture.CaptureVerbose(t)

		got, ok := composeSwitchCommand(shell.Posix(), executablePath, true, socketPath, tmuxPath)

		if ok || got != "" {
			t.Errorf("composeSwitchCommand with an unresolvable executable = (%q, %v), want (\"\", false)", got, ok)
		}
		if !strings.Contains(logs.String(), "pinning no session-switch binding") {
			t.Errorf("log = %q, want a named warning that no switch binding is pinned", logs.String())
		}
	})

	t.Run("follow", func(t *testing.T) {
		executablePath := func() (string, error) { return exe, nil }
		sh := shell.Posix()

		got, ok := composeFollowCommand(sh, executablePath, socketPath, tmuxPath)

		want := sh.Invoke(exe) + " reed follow --socket " + sh.Quote(socketPath) + " --session #{q:session_name} --tmux " + sh.Quote(tmuxPath)
		want = strings.ReplaceAll(want, "#{q:session_name}", "\x00")
		want = strings.ReplaceAll(want, "#", "##")
		want = strings.ReplaceAll(want, "\x00", "#{q:session_name}")
		if !ok || got != want {
			t.Errorf("composeFollowCommand = (%q, %v), want (%q, true)", got, ok, want)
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
			executablePath := func() (string, error) { return exe, nil }

			got, ok := composeButtonCommand(tt.sh, executablePath, socketPath, tmuxPath)

			if !ok || got != tt.want {
				t.Errorf("composeButtonCommand = (%q, %v), want (%q, true)", got, ok, tt.want)
			}
		})
	}

	slackTests := []struct {
		name string
		sh   shell.Shell
		got  func(sh shell.Shell, executablePath func() (string, error)) (string, bool)
		want string
	}{
		{
			"slack toggle/posix",
			shell.Posix(),
			func(sh shell.Shell, executablePath func() (string, error)) (string, bool) {
				return composeSlackToggleCommand(sh, executablePath, socketPath, tmuxPath)
			},
			`cd #{@lym_button_dir} >/dev/null 2>&1; '/opt/it'\''s##here/lym' slack toggle #{q:mouse_status_range} --socket '/tmp/tmux-1000/it'\''s##socket' --tmux '/usr/local/it'\''s##bin/tmux' --client #{q:client_name} >/dev/null 2>&1; exit 0`,
		},
		{
			"slack toggle/pwsh",
			shell.Pwsh(),
			func(sh shell.Shell, executablePath func() (string, error)) (string, bool) {
				return composeSlackToggleCommand(sh, executablePath, socketPath, tmuxPath)
			},
			`Set-Location -LiteralPath #{@lym_button_dir} *> $null; & '/opt/it''s##here/lym' slack toggle #{q:mouse_status_range} --socket '/tmp/tmux-1000/it''s##socket' --tmux '/usr/local/it''s##bin/tmux' --client #{q:client_name} *> $null; exit 0`,
		},
		{
			"rc click/posix",
			shell.Posix(),
			func(sh shell.Shell, executablePath func() (string, error)) (string, bool) {
				return composeRemoteControlClickCommand(sh, executablePath, socketPath, tmuxPath)
			},
			`cd #{@lym_button_dir} >/dev/null 2>&1; '/opt/it'\''s##here/lym' orch rc-on --socket '/tmp/tmux-1000/it'\''s##socket' --tmux '/usr/local/it'\''s##bin/tmux' --client #{q:client_name} >/dev/null 2>&1; exit 0`,
		},
		{
			"rc click/pwsh",
			shell.Pwsh(),
			func(sh shell.Shell, executablePath func() (string, error)) (string, bool) {
				return composeRemoteControlClickCommand(sh, executablePath, socketPath, tmuxPath)
			},
			`Set-Location -LiteralPath #{@lym_button_dir} *> $null; & '/opt/it''s##here/lym' orch rc-on --socket '/tmp/tmux-1000/it''s##socket' --tmux '/usr/local/it''s##bin/tmux' --client #{q:client_name} *> $null; exit 0`,
		},
		{
			"autonomy click/posix",
			shell.Posix(),
			func(sh shell.Shell, executablePath func() (string, error)) (string, bool) {
				return composeAutonomyClickCommand(sh, executablePath, socketPath, tmuxPath)
			},
			`cd #{@lym_orch_dir} >/dev/null 2>&1 || exit 0; '/opt/it'\''s##here/lym' beam autonomy-set #{q:mouse_status_range} --socket '/tmp/tmux-1000/it'\''s##socket' --tmux '/usr/local/it'\''s##bin/tmux' --client #{q:client_name} >/dev/null 2>&1; exit 0`,
		},
		{
			"autonomy click/pwsh",
			shell.Pwsh(),
			func(sh shell.Shell, executablePath func() (string, error)) (string, bool) {
				return composeAutonomyClickCommand(sh, executablePath, socketPath, tmuxPath)
			},
			`Set-Location -LiteralPath #{@lym_orch_dir} *> $null || exit 0; & '/opt/it''s##here/lym' beam autonomy-set #{q:mouse_status_range} --socket '/tmp/tmux-1000/it''s##socket' --tmux '/usr/local/it''s##bin/tmux' --client #{q:client_name} *> $null; exit 0`,
		},
		{
			"farm click/posix",
			shell.Posix(),
			func(sh shell.Shell, executablePath func() (string, error)) (string, bool) {
				return composeFarmClickCommand(sh, executablePath, socketPath, tmuxPath)
			},
			`cd #{@lym_button_dir} >/dev/null 2>&1 || exit 0; '/opt/it'\''s##here/lym' gate farm throttle #{?#{m:*throttled*,#{@lym_farm_status}},off,on} --socket '/tmp/tmux-1000/it'\''s##socket' --tmux '/usr/local/it'\''s##bin/tmux' --client #{q:client_name} >/dev/null 2>&1; exit 0`,
		},
	}
	for _, tt := range slackTests {
		t.Run(tt.name, func(t *testing.T) {
			executablePath := func() (string, error) { return exe, nil }

			got, ok := tt.got(tt.sh, executablePath)

			if !ok || got != tt.want {
				t.Errorf("%s = (%q, %v), want (%q, true)", tt.name, got, ok, tt.want)
			}
		})
	}

	slackUnresolvable := []struct {
		name    string
		got     func(executablePath func() (string, error)) (string, bool)
		wantLog string
	}{
		{
			"slack toggle",
			func(executablePath func() (string, error)) (string, bool) {
				return composeSlackToggleCommand(shell.Posix(), executablePath, socketPath, tmuxPath)
			},
			"pinning no Slack toggle click",
		},
		{
			"rc click",
			func(executablePath func() (string, error)) (string, bool) {
				return composeRemoteControlClickCommand(shell.Posix(), executablePath, socketPath, tmuxPath)
			},
			"pinning no RC click",
		},
		{
			"autonomy click",
			func(executablePath func() (string, error)) (string, bool) {
				return composeAutonomyClickCommand(shell.Posix(), executablePath, socketPath, tmuxPath)
			},
			"pinning no autonomy click",
		},
		{
			"farm click",
			func(executablePath func() (string, error)) (string, bool) {
				return composeFarmClickCommand(shell.Posix(), executablePath, socketPath, tmuxPath)
			},
			"pinning no farm click",
		},
	}
	for _, tt := range slackUnresolvable {
		t.Run(tt.name+" with an unresolvable executable pins nothing", func(t *testing.T) {
			executablePath := func() (string, error) { return "", errors.New("no executable") }
			logs := logcapture.CaptureVerbose(t)

			got, ok := tt.got(executablePath)

			if ok || got != "" {
				t.Errorf("%s with an unresolvable executable = (%q, %v), want (\"\", false)", tt.name, got, ok)
			}
			if !strings.Contains(logs.String(), tt.wantLog) {
				t.Errorf("log = %q, want a named warning containing %q", logs.String(), tt.wantLog)
			}
		})
	}

	t.Run("button with an unresolvable executable pins nothing", func(t *testing.T) {
		executablePath := func() (string, error) { return "", errors.New("no executable") }
		logs := logcapture.CaptureVerbose(t)

		got, ok := composeButtonCommand(shell.Posix(), executablePath, socketPath, tmuxPath)

		if ok || got != "" {
			t.Errorf("composeButtonCommand with an unresolvable executable = (%q, %v), want (\"\", false)", got, ok)
		}
		if !strings.Contains(logs.String(), "pinning no button click") {
			t.Errorf("log = %q, want a named warning that no button click is pinned", logs.String())
		}
	})

	t.Run("follow with an unresolvable executable pins nothing", func(t *testing.T) {
		executablePath := func() (string, error) { return "", errors.New("no executable") }
		logs := logcapture.CaptureVerbose(t)

		got, ok := composeFollowCommand(shell.Posix(), executablePath, socketPath, tmuxPath)

		if ok || got != "" {
			t.Errorf("composeFollowCommand with an unresolvable executable = (%q, %v), want (\"\", false)", got, ok)
		}
		if !strings.Contains(logs.String(), "pinning no follow jump") {
			t.Errorf("log = %q, want a named warning that no follow jump is pinned", logs.String())
		}
	})
}
