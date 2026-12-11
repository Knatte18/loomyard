// spawn_test.go covers the fresh-worktree bootstrap of loadOrInitStateLocked.
// It calls launchStrandLocked directly through the e.tmux.execHook fake and runs hermetically, with no live tmux.
// The composed behavior against a real tmux is covered by spawn_integration_test.go.
// It pins two regression guards for the pane-binary prelude wiring:
// launchStrandLocked's send-keys payload is the launch script's source statement,
// and the script holds the composed prelude rather than the bare command.
// The new-window argv it issues carries no trailing shell-command argument.

package reedengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLoadOrInitStateLocked pins the load contract.
// An absent file initializes a fresh state from the engine's identity.
// An existing file loads its strand data verbatim.
// The Socket/Session identity diagnostic is re-stamped from the engine's told geometry on every load:
// a renamed worktree carries its .lym state along, but its session name changes with the directory,
// and a diagnostic recording an identity reed no longer drives is worse than none.
func TestLoadOrInitStateLocked(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		persisted   *ReedState
		wantStrands []string
	}{
		{name: "AbsentFileInitializesFromEngineIdentity"},
		{
			name: "ExistingFileLoadsStrandsAndRestampsIdentity",
			persisted: &ReedState{
				Socket:  "stale-server-from-before-a-rename",
				Session: "stale-session-from-before-a-rename",
				Strands: []Strand{{GUID: "g1", PaneID: "%1"}},
			},
			wantStrands: []string{"g1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			if tt.persisted != nil {
				if err := SaveState(e.stateDir(), tt.persisted); err != nil {
					t.Fatalf("SaveState: %v", err)
				}
			}

			st, err := e.loadOrInitStateLocked()
			if err != nil {
				t.Fatalf("loadOrInitStateLocked: %v", err)
			}

			if st == nil {
				t.Fatal("loadOrInitStateLocked() = nil, want a state")
			}
			if st.Socket != e.Socket() {
				t.Errorf("Socket = %q, want the engine's %q, not a stale persisted value", st.Socket, e.Socket())
			}
			if st.Session != e.SessionName() {
				t.Errorf("Session = %q, want the engine's %q, not a stale persisted value", st.Session, e.SessionName())
			}
			if got := guids(st.Strands); !slices.Equal(got, tt.wantStrands) {
				t.Errorf("Strands = %v, want %v", got, tt.wantStrands)
			}
		})
	}
}

// TestLoadOrInitStateLocked_WarnsOnceForAClearThatStaysUnsaved pins how repeated loads of one unchanged file log a clear.
// A binding clear is made in memory and never saved, so each load clears again:
// the first logs at Warn and the repeats at Debug.
// The live generation the stale stamp disagrees with is the scripted session's.
// It captures the process-global logger at Debug, so it is not parallel.
func TestLoadOrInitStateLocked_WarnsOnceForAClearThatStaysUnsaved(t *testing.T) {
	tiergate.Require(t, 0)
	const loads = 3
	tests := []struct {
		name      string
		persisted func(e *Engine) *ReedState
		wantText  string
	}{
		{
			name: "a stale generation stamp",
			persisted: func(e *Engine) *ReedState {
				return &ReedState{
					PaneGeneration: PaneGeneration{SessionName: e.SessionName(), TmuxSessionID: "$999999", ServerPID: "1", Created: "1"},
					Strands:        []Strand{{GUID: "g1", PaneID: "%1"}},
				}
			},
			wantText: "minted against a different tmux session incarnation",
		},
		{
			name: "conflicting bindings",
			persisted: func(e *Engine) *ReedState {
				return &ReedState{Strands: []Strand{{GUID: "g1", PaneID: "%1"}, {GUID: "g2", PaneID: "%1"}}}
			},
			wantText: "cleared strand pane bindings",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.CaptureVerbose(t)
			logger.SetVerbosity(2)
			e := newTestEngine(t)
			answerGenerations(installFakeTmux(t, e), map[string]string{e.SessionName(): "$4|900|1787043918"})
			persisted := tt.persisted(e)
			if err := SaveState(e.stateDir(), persisted); err != nil {
				t.Fatalf("SaveState: %v", err)
			}

			var st *ReedState
			for range loads {
				var err error
				st, err = e.loadOrInitStateLocked()
				if err != nil {
					t.Fatalf("loadOrInitStateLocked: %v", err)
				}
			}

			if got := countLogLines(logs.String(), "WARN", tt.wantText); got != 1 {
				t.Errorf("WARN lines carrying %q = %d, want 1; log:\n%s", tt.wantText, got, logs.String())
			}
			if got := countLogLines(logs.String(), "DEBUG", tt.wantText); got != loads-1 {
				t.Errorf("DEBUG lines carrying %q = %d, want %d; log:\n%s", tt.wantText, got, loads-1, logs.String())
			}
			if st.Socket != e.Socket() || st.Session != e.SessionName() {
				t.Errorf("identity = %q on %q, want the engine's %q on %q", st.Session, st.Socket, e.SessionName(), e.Socket())
			}
			if got, want := guids(st.Strands), guids(persisted.Strands); !slices.Equal(got, want) {
				t.Errorf("Strands = %v, want %v", got, want)
			}
		})
	}
}

// TestSendKeysLiteralArg pins the dash-escape rule for tmux send-keys -l.
// tmux parses a '-'-leading literal argument as flags and silently drops it (exit 0, nothing typed);
// '--' does not stop the parsing.
// So a dash-leading opaque cmd is sent with one leading space, which the pane shell ignores.
// Every other text passes through verbatim.
//
//testtiming:keep pins the dash-escape rule for send-keys -l: a dash-leading text gets one leading space and every other text, an already spaced one included, passes verbatim; its covering tests run this code without asserting it
func TestSendKeysLiteralArg(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		text string
		want string
	}{
		{"claude --continue", "claude --continue"},
		{"-join('a','b')", " -join('a','b')"},
		{"--flag-first", " --flag-first"},
		{" -already-spaced", " -already-spaced"},
		{"", ""},
		{"echo one; echo Enter", "echo one; echo Enter"},
	}
	for _, tt := range tests {
		if got := sendKeysLiteralArg(tt.text); got != tt.want {
			t.Errorf("sendKeysLiteralArg(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

// TestValidateSplitCreatedNewPane pins the new-pane guard that both split sites share.
// The split sites are launchStrandLocked and ensureSelvagePaneLocked.
// psmux's silent too-small-to-split failure exits 0 and prints an existing pane's id.
// Trusting that id binds two owners to one pane.
// The duplicate pane number then reaches the next select-layout string, which destroys the session's panes wholesale.
//
//testtiming:keep pins the genuinely-new-pane guard: a fresh pane id passes while an empty, pre-existing alive or pre-existing dead pane id errors; its covering tests run this code without asserting it
func TestValidateSplitCreatedNewPane(t *testing.T) {
	tiergate.Require(t, 0)
	preSplitLive := []LivePane{{ID: "%0"}, {ID: "%1", Dead: true}}

	tests := []struct {
		name    string
		paneID  string
		wantErr bool
	}{
		{"genuinely new pane id passes", "%2", false},
		{"empty pane id errors", "", true},
		{"pre-existing alive pane id errors", "%0", true},
		{"pre-existing dead pane id errors", "%1", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateSplitCreatedNewPane(tt.paneID, preSplitLive, "%0")
			if (err != nil) != tt.wantErr {
				t.Errorf("validateSplitCreatedNewPane(%q) error = %v, wantErr %v", tt.paneID, err, tt.wantErr)
			}
		})
	}
}

// launchFake installs a fakeTmux that reports one live Selvage pane.
// It answers new-window with a fresh pane and window id.
// When onEnter is non-nil, it runs on the Enter submit that ends a launch.
func launchFake(t *testing.T, e *Engine, onEnter func()) *fakeTmux {
	t.Helper()
	fake := installFakeTmux(t, e)
	fake.answer("list-panes", "%selvage 0 0 100 20 4321\n", nil)
	fake.answer("new-window", "%new @9\n", nil)
	if onEnter != nil {
		fake.answerFunc("send-keys", func(args []string) (string, error) {
			if args[len(args)-1] == "Enter" {
				onEnter()
			}
			return "", nil
		})
	}
	return fake
}

// launchScriptDirOf returns e's launch script directory.
func launchScriptDirOf(t *testing.T, e *Engine) string {
	t.Helper()
	launchDir, err := e.launchScriptDir()
	if err != nil {
		t.Fatalf("resolve the launch script directory: %v", err)
	}
	return launchDir
}

// readLaunchScript returns the content of strandGUID's launch script.
func readLaunchScript(t *testing.T, e *Engine, strandGUID string) string {
	t.Helper()
	data, err := os.ReadFile(launchScriptPath(shell.ForGOOS(), launchScriptDirOf(t, e), strandGUID))
	if err != nil {
		t.Fatalf("read launch script: %v", err)
	}
	return string(data)
}

// assertLaunchDirEmpty fails when the launch directory holds any file.
func assertLaunchDirEmpty(t *testing.T, e *Engine) {
	t.Helper()
	entries, err := os.ReadDir(launchScriptDirOf(t, e))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("ReadDir launch dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("launch dir holds %d file(s), want none", len(entries))
	}
}

// breakSaveState replaces reed.json with a non-empty directory, so SaveState's rename onto it fails.
func breakSaveState(t *testing.T, e *Engine) {
	t.Helper()
	path := filepath.Join(e.stateDir(), reedStateFileName)
	if err := os.RemoveAll(path); err != nil {
		t.Fatalf("RemoveAll reed.json: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(path, "blocker"), 0o755); err != nil {
		t.Fatalf("MkdirAll blocker: %v", err)
	}
}

// TestLaunchStrandLocked_LaunchScript pins what each launch types and what the strand's launch script holds.
// A launch sends the dialect's discard-line key when it has one.
// It types the source statement for the script as one line, then sends Enter.
// The statement and the Enter are separate send-keys calls.
// The script holds the composed pane-binary prelude joined onto the strand's command, not the bare command.
// The script lies outside the worktree, which the strand's session can write.
// A relaunch regenerates the script.
// An unresolvable executable path leaves the command alone in it, and an empty command writes the prelude alone.
// The variables the geometry's PaneEnv names are exported ahead of the strand's command.
// They are written in the host's dialect, the one a launch types into.
//
//testtiming:keep pins what a launch types and writes: any discard-line key, the source statement then a separate Enter, and a launch script holding the prelude joined onto the command, regenerated on relaunch, the bare command when the executable is unresolvable and the prelude alone for an empty command; its covering tests run this code without asserting it
func TestLaunchStrandLocked_LaunchScript(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const exe = "/opt/lym/bin/lym"
	tests := []struct {
		name       string
		executable error
		cmds       []string
		// paneEnv is the geometry's PaneEnv; nil tells none.
		paneEnv func() (map[string]string, error)
		want    func(sh shell.Shell, s Strand, e *Engine) string
	}{
		{
			name: "PreludeAheadOfTheStrandCommand",
			cmds: []string{"claude --continue"},
			want: func(sh shell.Shell, s Strand, e *Engine) string {
				line, _ := composePaneLaunchLine(sh, e.executablePath, "claude --continue", s.GUID, s.Name, e.geom.ParentName)
				return line + "\n"
			},
		},
		{
			name:    "PaneEnvExportsPrecedeTheStrandCommand",
			cmds:    []string{"claude --continue"},
			paneEnv: func() (map[string]string, error) { return map[string]string{"MODE": "ci"}, nil },
			want: func(sh shell.Shell, s Strand, e *Engine) string {
				line, _ := composePaneLaunchLine(sh, e.executablePath, sh.Chain(sh.ExportEnv("MODE", "ci"), "claude --continue"), s.GUID, s.Name, e.geom.ParentName)
				return line + "\n"
			},
		},
		{
			name: "RelaunchRegeneratesTheScript",
			cmds: []string{"first cmd", "second cmd"},
			want: func(sh shell.Shell, s Strand, e *Engine) string {
				line, _ := composePaneLaunchLine(sh, e.executablePath, "second cmd", s.GUID, s.Name, e.geom.ParentName)
				return line + "\n"
			},
		},
		{
			name:       "NoPreludeWhenTheExecutableIsUnresolvable",
			executable: errors.New("no exe"),
			cmds:       []string{"claude"},
			want: func(sh shell.Shell, _ Strand, _ *Engine) string {
				return sh.Chain(buildServerExports(sh), "claude") + "\n"
			},
		},
		{
			name: "EmptyCommandWritesThePreludeAndExportsAlone",
			cmds: []string{""},
			want: func(sh shell.Shell, _ Strand, _ *Engine) string {
				return sh.Chain(paneBinPrelude(sh, exe), buildServerExports(sh)) + "\n"
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			e.geom.PaneEnv = tt.paneEnv
			e.executablePath = func() (string, error) {
				if tt.executable != nil {
					return "", tt.executable
				}
				return exe, nil
			}
			fake := launchFake(t, e, nil)
			st := &ReedState{SelvagePaneID: "%selvage", Strands: []Strand{{GUID: "new"}}}
			s := &st.Strands[0]

			for _, cmd := range tt.cmds {
				if err := e.launchStrandLocked(st, s, cmd); err != nil {
					t.Fatalf("launchStrandLocked(%q): %v", cmd, err)
				}
			}

			sh := shell.ForGOOS()
			discard := sh.DiscardLineKey()
			perLaunch := 2
			if discard != "" {
				perLaunch = 3
			}
			sendKeysCalls := fake.ArgvFor("send-keys")
			if len(sendKeysCalls) != perLaunch*len(tt.cmds) {
				t.Fatalf("send-keys called %d times, want %d (any discard-line key, the literal payload, then Enter, per launch): %v", len(sendKeysCalls), perLaunch*len(tt.cmds), sendKeysCalls)
			}
			launchDir := launchScriptDirOf(t, e)
			if rel, err := filepath.Rel(e.geom.WorktreeRoot, launchDir); err != nil || !strings.HasPrefix(rel, "..") {
				t.Errorf("launch script directory %q lies inside the worktree %q", launchDir, e.geom.WorktreeRoot)
			}
			path := filepath.Join(launchDir, s.GUID+sh.ScriptExt())
			wantLiteral := sendKeysLiteralArg(sh.Source(path))
			if strings.Contains(wantLiteral, "\n") {
				t.Errorf("source statement payload = %q, want a single line with no newline", wantLiteral)
			}
			for i := 0; i < len(sendKeysCalls); i += perLaunch {
				if discard != "" {
					if first := sendKeysCalls[i]; first[len(first)-1] != discard || slices.Contains(first, "-l") {
						t.Errorf("send-keys args = %v, want the key %q sent ahead of the payload as a key, not literal text", first, discard)
					}
				}
				literal, enter := sendKeysCalls[i+perLaunch-2], sendKeysCalls[i+perLaunch-1]
				if literal[len(literal)-1] != wantLiteral {
					t.Errorf("send-keys args = %v, want the last argument to be the source statement %q", literal, wantLiteral)
				}
				if enter[len(enter)-1] != "Enter" {
					t.Errorf("send-keys args = %v, want its last argument to be \"Enter\" (a separate submit)", enter)
				}
			}
			if got, want := readLaunchScript(t, e, s.GUID), tt.want(sh, *s, e); got != want {
				t.Errorf("launch script = %q, want %q", got, want)
			}
			wantBin := exe
			if tt.executable != nil {
				wantBin = ""
			}
			if s.LymBin != wantBin {
				t.Errorf("strand LymBin = %q, want %q", s.LymBin, wantBin)
			}
		})
	}
}

// TestLaunchStrandLocked_WriteFailureSendsTheFullLine pins the degrade path.
// A regular file where the launch directory belongs makes the send-keys payload the full composed line.
// The warning names the strand GUID.
// A composed line holding a control character, from the command or the strand's record, types nothing instead.
// It captures the process-global logger, so it does not run in parallel.
//
//testtiming:keep pins the degrade path: when the launch script cannot be written the send-keys payload is the full composed line and the warning names the strand guid, and a line holding a control character is refused untyped; its covering tests run this code without asserting it
func TestLaunchStrandLocked_WriteFailureSendsTheFullLine(t *testing.T) {
	tiergate.Require(t, 0)
	e := newTestEngine(t)
	e.executablePath = func() (string, error) { return "/opt/lym/bin/lym", nil }
	fake := launchFake(t, e, nil)
	launchDir := launchScriptDirOf(t, e)
	if err := os.MkdirAll(filepath.Dir(launchDir), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(launchDir, []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	buf := logcapture.CaptureVerbose(t)

	st := &ReedState{SelvagePaneID: "%selvage", Strands: []Strand{{GUID: "guid-w"}}}
	const launchCmd = "claude"
	if err := e.launchStrandLocked(st, &st.Strands[0], launchCmd); err != nil {
		t.Fatalf("launchStrandLocked: %v", err)
	}
	line, _ := composePaneLaunchLine(shell.ForGOOS(), e.executablePath, launchCmd, "guid-w", st.Strands[0].Name, e.geom.ParentName)
	want := sendKeysLiteralArg(line)
	sends := fake.ArgvFor("send-keys")
	if literal := sends[len(sends)-2]; literal[len(literal)-1] != want {
		t.Errorf("literal send-keys args = %v, want the full composed line %q", literal, want)
	}
	if !strings.Contains(buf.String(), "guid-w") {
		t.Errorf("log %q does not name the strand GUID", buf.String())
	}

	unsafe := []struct {
		strand Strand
		cmd    string
	}{
		{Strand{GUID: "guid-c"}, "\x15evil #"},
		{Strand{GUID: "guid-n", Name: "\x15evil #"}, launchCmd},
	}
	for _, u := range unsafe {
		typed := fake.Count("send-keys")
		st := &ReedState{SelvagePaneID: "%selvage", Strands: []Strand{u.strand}}
		err := e.launchStrandLocked(st, &st.Strands[0], u.cmd)
		if err == nil || !strings.Contains(err.Error(), "way forward:") {
			t.Errorf("launchStrandLocked(%+v, %q) = %v; want an error naming the way forward", u.strand, u.cmd, err)
		}
		if got := fake.Count("send-keys"); got != typed {
			t.Errorf("launchStrandLocked(%+v, %q) sent keys: %v; want none", u.strand, u.cmd, fake.ArgvFor("send-keys")[typed:])
		}
	}
}

// TestLaunchScriptDoesNotSurviveAFailedLaunch pins that no launch script outlives a launch that did not complete.
// A launch whose literal send-keys fails deletes the script it already wrote.
// A SaveState failure right after the launch deletes the never-persisted strand's script.
// This holds for add and for replace alike.
func TestLaunchScriptDoesNotSurviveAFailedLaunch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	spec := AddSpec{Role: "worker", NameOverride: "n", Cmd: "claude"}
	tests := []struct {
		name  string
		setup func(t *testing.T, e *Engine)
		run   func(e *Engine) error
	}{
		{
			name: "FailedSendOnAdd",
			setup: func(t *testing.T, e *Engine) {
				launchFake(t, e, nil).answerFunc("send-keys", func(args []string) (string, error) {
					if len(args) > 3 && args[3] == "-l" {
						return "", errors.New("send failed")
					}
					return "", nil
				})
			},
			run: func(e *Engine) error {
				_, err := e.addStrandLocked(&ReedState{SelvagePaneID: "%selvage"}, spec)
				return err
			},
		},
		{
			name:  "PersistFailureOnAdd",
			setup: func(t *testing.T, e *Engine) { launchFake(t, e, func() { breakSaveState(t, e) }) },
			run: func(e *Engine) error {
				_, err := e.AddStrand(spec)
				return err
			},
		},
		{
			name: "PersistFailureOnReplace",
			setup: func(t *testing.T, e *Engine) {
				if err := SaveState(e.stateDir(), &ReedState{Strands: []Strand{{GUID: "old", Display: render.Display{Anchor: render.AnchorHidden}}}}); err != nil {
					t.Fatalf("SaveState: %v", err)
				}
				launchFake(t, e, func() { breakSaveState(t, e) })
			},
			run: func(e *Engine) error {
				_, err := e.ReplaceStrand("old", spec)
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			e.executablePath = func() (string, error) { return "/opt/lym/bin/lym", nil }
			tt.setup(t, e)

			if err := tt.run(e); err == nil {
				t.Fatalf("want the launch error")
			}
			assertLaunchDirEmpty(t, e)
		})
	}
}

// TestLaunchStrandLocked_SplitWindowAndPaneTitleCalls pins the two pane-start guarantees of one launch.
// The new-window argv ends with the -c flag and the told cwd, so the test fails on any trailing argument.
// A trailing shell command makes tmux run the pane under /bin/sh -c.
// That non-login shell skips ~/.profile and ~/.bash_profile, so the pane's inherited PATH changes.
// The pane resolves claude by bare name, so the agent binary would stop resolving at all.
// The two title commands run in order between the window creation and the send-keys; they carry the strand's full name.
// A tmux whose version predates allow-set-title runs only the select-pane, with no log naming the option.
// The strand's full name follows in @lym_strand_name, unset for an empty name.
// Its warning follows in @lym_warn, unset for none.
// A failure of that option leaves the rest of the sequence unchanged.
// It captures the process-global logger, so it does not run in parallel.
//
//testtiming:keep pins the new-window argv ending with -c and the told cwd with no trailing shell command, which would make tmux exec a non-login shell, and the two title commands running in order between the window creation and the send-keys; its covering tests run this code without asserting it
func TestLaunchStrandLocked_SplitWindowAndPaneTitleCalls(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name      string
		strand    Strand
		wantLabel string
		// wantColorCall is the @strand_color call after @strand: a set to the tmux color, or the unset.
		wantColorCall string
		// failAllowSetTitle scripts the allow-set-title set-option to fail, as tmux 3.4 answers it.
		failAllowSetTitle bool
		// failStrandName scripts the @lym_strand_name set-option to fail.
		failStrandName bool
		// floorLine is the `tmux -V` line the fake reports; empty is an unknown version.
		floorLine string
		// skipsAllowSetTitle is whether the launch runs no allow-set-title set-option.
		skipsAllowSetTitle bool
	}{
		{
			name:          "AWarningSetsTheWarningOption",
			strand:        Strand{GUID: "new", Name: "tst:slug:worker", Segment: "review", Warning: "tenter lacks terminal"},
			wantLabel:     "worker",
			wantColorCall: "set-option -p -t %new @strand_color colour208",
		},
		{
			name:               "TmuxWithoutAllowSetTitleSkipsItSilently",
			strand:             Strand{GUID: "new", Name: "tst:slug:worker", Segment: "review"},
			wantLabel:          "worker",
			wantColorCall:      "set-option -p -t %new @strand_color colour208",
			floorLine:          "tmux 3.4",
			skipsAllowSetTitle: true,
		},
		{
			name:          "TmuxWithAllowSetTitleSetsIt",
			strand:        Strand{GUID: "new", Name: "tst:slug:worker", Segment: "review"},
			wantLabel:     "worker",
			wantColorCall: "set-option -p -t %new @strand_color colour208",
			floorLine:     "tmux 3.5a",
		},
		{
			name:              "AllowSetTitleMissingWarnsAndContinues",
			strand:            Strand{GUID: "new", Name: "tst:slug:worker", Segment: "review"},
			wantLabel:         "worker",
			wantColorCall:     "set-option -p -t %new @strand_color colour208",
			failAllowSetTitle: true,
		},
		{
			name:          "ColoredTaskStrand",
			strand:        Strand{GUID: "new", Name: "tst:slug:worker", Segment: "review"},
			wantLabel:     "worker",
			wantColorCall: "set-option -p -t %new @strand_color colour208",
		},
		{
			name:          "PrimeNameNoSegment",
			strand:        Strand{GUID: "new", Name: "tst:worker"},
			wantLabel:     "worker",
			wantColorCall: "set-option -p -u -t %new @strand_color",
		},
		{
			name:          "NumberedRoleSegmentWithoutConfigKey",
			strand:        Strand{GUID: "new", Name: "tst:slug:burler-review-2", Segment: "unconfigured"},
			wantLabel:     "burler-review-2",
			wantColorCall: "set-option -p -u -t %new @strand_color",
		},
		{
			name:          "UnparseableName",
			strand:        Strand{GUID: "new", Name: "plainname", Segment: "plan"},
			wantLabel:     "plainname",
			wantColorCall: "set-option -p -t %new @strand_color cyan",
		},
		{
			name:          "EmptyNameUnsetsTheStrandNameOption",
			strand:        Strand{GUID: "new", Segment: "review"},
			wantLabel:     "",
			wantColorCall: "set-option -p -t %new @strand_color colour208",
		},
		{
			name:           "FailedStrandNameOptionWarnsAndTheLaunchContinues",
			strand:         Strand{GUID: "new", Name: "tst:slug:worker", Segment: "review"},
			wantLabel:      "worker",
			wantColorCall:  "set-option -p -t %new @strand_color colour208",
			failStrandName: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEngine(t)
			e.executablePath = func() (string, error) { return "/opt/lym/bin/lym", nil }
			fake := launchFake(t, e, nil)
			e.tmux.floorLine = tt.floorLine
			if tt.failAllowSetTitle || tt.failStrandName {
				fake.answerFunc("set-option", func(args []string) (string, error) {
					if tt.failAllowSetTitle && slices.Contains(args, "allow-set-title") {
						return "", errors.New("invalid option: allow-set-title")
					}
					if tt.failStrandName && slices.Contains(args, strandNamePaneOption) {
						return "", errors.New("boom")
					}
					return "", nil
				})
			}
			logs := logcapture.Capture(t)
			st := &ReedState{SelvagePaneID: "%selvage"}
			st.Strands = append(st.Strands, tt.strand)
			s := &st.Strands[0]

			if err := e.launchStrandLocked(st, s, "claude --continue"); err != nil {
				t.Fatalf("launchStrandLocked: %v", err)
			}
			if got := strings.Contains(logs.String(), "allow-set-title"); got != tt.failAllowSetTitle {
				t.Errorf("log names allow-set-title = %v, want %v; log = %q", got, tt.failAllowSetTitle, logs.String())
			}

			if got := strings.Contains(logs.String(), strandNamePaneOption); got != tt.failStrandName {
				t.Errorf("log names %s = %v, want %v; log = %q", strandNamePaneOption, got, tt.failStrandName, logs.String())
			}

			newWindowArgs := fake.LastArgv("new-window")
			if len(newWindowArgs) < 2 {
				t.Fatalf("new-window argv = %v, too short to check its tail", newWindowArgs)
			}
			last, secondLast := newWindowArgs[len(newWindowArgs)-1], newWindowArgs[len(newWindowArgs)-2]
			if secondLast != "-c" || last != e.geom.PaneCwd {
				t.Errorf("new-window argv = %v, want it to end with \"-c\" %q and nothing after -- a trailing shell-command argument would make tmux exec a non-login shell that skips the pane's profile", newWindowArgs, e.geom.PaneCwd)
			}

			var order []string
			for _, call := range fake.Calls() {
				switch call[0] {
				case "new-window":
					order = append(order, "new-window")
				case "set-option":
					// The window options the new window carries are not pane options.
					if call[1] != "-w" {
						order = append(order, strings.Join(call, " "))
					}
				case "select-pane", "send-keys":
					order = append(order, strings.Join(call, " "))
				}
			}
			want := []string{"new-window"}
			if !tt.skipsAllowSetTitle {
				want = append(want, "set-option -p -t %new allow-set-title off")
			}
			wantNameCall := "set-option -p -t %new @lym_strand_name " + tt.strand.Name
			if tt.strand.Name == "" {
				wantNameCall = "set-option -p -u -t %new @lym_strand_name"
			}
			wantWarningCall := "set-option -p -t %new @lym_warn " + tt.strand.Warning
			if tt.strand.Warning == "" {
				wantWarningCall = "set-option -p -u -t %new @lym_warn"
			}
			want = append(want, "select-pane -t %new -T "+tt.strand.Name, "set-option -p -t %new @strand "+tt.wantLabel, wantNameCall, wantWarningCall, tt.wantColorCall)
			if len(order) <= len(want) {
				t.Fatalf("recorded calls = %v, want %v then send-keys", order, want)
			}
			for i, call := range want {
				if order[i] != call {
					t.Errorf("call %d = %q, want %q", i+1, order[i], call)
				}
			}
			if next := order[len(want)]; !strings.HasPrefix(next, "send-keys") {
				t.Errorf("call %d = %q, want send-keys after the title and strand option commands", len(want)+1, next)
			}
		})
	}
}
