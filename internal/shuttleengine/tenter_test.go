// tenter_test.go covers starting a session inside tenter: the pane lines a launch runs, and the starts that take them.

package shuttleengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/hostrunkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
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
	// wrappedLine is the pane line of a session outside a hub, whose worktree is known once its fixture exists.
	wrappedLine := func(line, vars string) string {
		return `'/opt/bin/lym' tenter run -- 'env' 'LYM_TENTED=1' ` + vars + `'sh' -c '` + line + `'`
	}
	wrappedCmd := func(worktree, codeStore string) string {
		return wrappedLine("launch-cmd", launchVars(worktree, codeStore))
	}
	wrappedResumeCmd := func(worktree, codeStore string) string {
		return wrappedLine("resume-cmd", launchVars(worktree, codeStore))
	}
	tentingCfg := fastConfig
	tentingCfg.Tenting = TentingSwitchOn
	shimCfg := fastConfig
	shimCfg.Tenting = TentingSwitchShim
	// shimmedLine is the pane line of a session at shim, which runs outside tenter with the shim first on its PATH.
	shimmedLine := func(line string) func(string, string) string {
		return func(worktree, codeStore string) string {
			return shimLine(worktree, codeStore, line)
		}
	}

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
		filepath.Join(configDir, "grants.yaml"):      cacheOnly + "  worktree: {kind: dir}\n  bolt: {kind: dir}\n  records: {kind: dir}\n  records_git_dir: {kind: dir}\ngrants: {}\n",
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
	// gitCheckBolt is a Bolt checkout of the same store whose policy holds a git_check section.
	gitCheckBolt := t.TempDir()
	gitCheckConfigDir := filepath.Join(gitCheckBolt, lymdirs.TenterConfigDirName)
	if err := os.MkdirAll(gitCheckConfigDir, 0o755); err != nil {
		t.Fatalf("create %s: %v", gitCheckConfigDir, err)
	}
	for path, content := range map[string]string{
		filepath.Join(gitCheckConfigDir, "grants.yaml"): cacheOnly + "git_check:\n  trees: [src]\ngrants: {}\n",
		filepath.Join(gitCheckBolt, ".git"):             "gitdir: " + boltGitDir + "\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	inGitCheckHub := inHub
	inGitCheckHub.BoltDir = gitCheckBolt
	for _, dir := range []string{bolt, gitCheckBolt} {
		hostrunkit.InstallHostGitPolicy(t, hubOfBolt(dir))
	}
	inHubWithNoHostGitPolicy := inHub
	inHubWithNoHostGitPolicy.BoltDir = boltWithNoHostGitPolicy(t, cacheOnly+"grants: {}\n")
	shimInHubWithNoHostGitPolicy := inHubWithNoHostGitPolicy
	shimInHubWithNoHostGitPolicy.Tenting = TentingSwitchShim
	// hostGitRefusal holds the texts that refuse a start for the host git policy of the hub whose Bolt checkout is at dir.
	hostGitRefusal := func(dir string) []string {
		hostGitDir := hostGitConfigDir(t, dir)
		return []string{"no session starts", "the host git policy in " + hostGitDir + " is missing or not approved", "copy internal/tenting/hostgitpolicy/grants.yaml", "TENTER_CONFIG_DIR=" + hostGitDir + " lym tenter approve"}
	}
	gitCheckLine := func(line string) func(string, string) string {
		return func(worktree, codeStore string) string {
			return "TENTER_CONFIG_DIR='" + gitCheckConfigDir + "' " + withAgentCacheSet(wrappedLine(line, launchVars(worktree, codeStore)))
		}
	}
	// hubLine is the pane line of a session in the hub, whose worktree is known once its fixture exists.
	hubLine := func(line string) func(string, string) string {
		return func(worktree, codeStore string) string {
			return "TENTER_CONFIG_DIR='" + configDir + "' '/opt/bin/lym' tenter run --set 'agent_cache=" + agentCacheToken + "' --set 'bolt=" + bolt + "' --set 'records=" + records + "' --set 'records_git_dir=" + recordsGitDir + "' --set 'worktree=" + worktree + "' -- 'env' 'LYM_TENTED=1' " + launchVars(worktree, codeStore) + "'sh' -c '" + line + "'"
		}
	}
	userStateDir := filepath.Join(os.Getenv("XDG_STATE_HOME"), "lym")
	refusal := errors.Join(tenting.ErrRefused, errors.New("tenter: config directory not approved"))
	opaque := errors.New("opaque check failure")
	// oldPolicyHub's approved copy predates the agent cache, so it declares no agent_cache.
	oldPolicyHub := inHub
	oldPolicyHub.BoltDir = boltWithPolicy(t, "placeholders:\n  worktree: {kind: dir}\ngrants: {}\n")
	timedOut := fmt.Errorf("tenting: the check was killed at its limit of 2m0s: %w", tenting.ErrCheckTimedOut)

	tests := []struct {
		name   string
		cfg    Config
		tenter string
		// required sets RequireTenter on the runner.
		required bool
		check    tenting.Check
		checkErr error
		// hostGitErr is what the check start under the hub's host git policy fails with; nil lets it go on.
		hostGitErr    error
		wantCmd       func(worktree, codeStore string) string
		wantResumeCmd func(worktree, codeStore string) string
		// wantGuarded answers the paths the check start probes, sorted, beside the user's tmux socket directories;
		// nil asserts none.
		wantGuarded func(codeStore string, tmuxDirs []string) []string
		wantErr     error
		// wantErrText holds the texts a refusal names; empty means the session starts.
		wantErrText []string
		// wantRefusal is the refusal kind the error is marked with, empty for none.
		wantRefusal shedengine.RefusalKind
		wantNotices []string
		wantWarning string
		// wantScopeRequired is whether the strand asks reed for a pane that runs in a scope of its own.
		wantScopeRequired bool
	}{
		{name: "SwitchOffStartsOutsideAnInstalledTenter", cfg: fastConfig, tenter: tenter, wantCmd: fixed("launch-cmd"), wantResumeCmd: fixed("resume-cmd")},
		{name: "SwitchOnStartsInTenter", cfg: tentingCfg, tenter: tenter, wantCmd: wrappedCmd, wantResumeCmd: wrappedResumeCmd},
		{name: "SwitchOnWithNoTenterStartsOutside", cfg: tentingCfg, wantCmd: fixed("launch-cmd"), wantResumeCmd: fixed("resume-cmd")},
		{name: "SwitchOnWithNoTenterAndRequiredStartsNoSession", cfg: tentingCfg, required: true, wantErrText: []string{"is on but", "way forward: restart creel's daemon from a host shell"}},
		{name: "SwitchOffAndRequiredStartsOutside", cfg: fastConfig, tenter: tenter, required: true, wantCmd: fixed("launch-cmd"), wantResumeCmd: fixed("resume-cmd")},
		{name: "SwitchAtShimStartsOutsideTenterWithTheShim", cfg: shimCfg, tenter: tenter, wantCmd: shimmedLine("launch-cmd"), wantResumeCmd: shimmedLine("resume-cmd")},
		{name: "SwitchAtShimWithNoLymBinaryStartsWithoutTheShim", cfg: shimCfg, wantCmd: fixed("launch-cmd"), wantResumeCmd: fixed("resume-cmd")},
		{name: "SwitchAtShimWithNoLymBinaryAndRequiredStartsNoSession", cfg: shimCfg, required: true, wantErrText: []string{"is shim but", "way forward: restart creel's daemon from a host shell"}},
		{name: "SwitchAtShimInAHubWithNoHostGitPolicyStartsNoSession", cfg: shimInHubWithNoHostGitPolicy, tenter: tenter, wantErrText: hostGitRefusal(shimInHubWithNoHostGitPolicy.BoltDir), wantRefusal: shedengine.RefusalOperatorApproval},
		{
			name:          "InAHubReadsBoltsConfigWithThisMachinesPathsAndProbesTheGuardedPaths",
			cfg:           inHub,
			tenter:        tenter,
			wantCmd:       hubLine("launch-cmd"),
			wantResumeCmd: hubLine("resume-cmd"),
			wantGuarded: func(codeStore string, tmuxDirs []string) []string {
				// The reed server's socket lies in the first tmux socket directory.
				want := append(slices.Clone(tmuxDirs),
					pluginTree,
					"/opt/lym/bin",
					userStateDir,
					filepath.Join(userStateDir, lymdirs.ReedIdentityDirName),
					filepath.Join(userStateDir, lymdirs.BrokerRunDirName),
					filepath.Join(userStateDir, lymdirs.GitShimDirName),
					filepath.Join(userStateDir, lymdirs.TenterGitDirName),
					filepath.Join(bolt, "_lym", "config"),
					filepath.Join(bolt, ".lym", "config"),
					filepath.Join(bolt, ".lym", "gate", "prebuilt"),
					filepath.Join(store, "config"),
					filepath.Join(store, "config.worktree"),
					filepath.Join(store, "hooks"),
					filepath.Join(store, "objects"),
					filepath.Join(store, "refs"),
					filepath.Join(store, "logs"),
					filepath.Join(taskGitDir, "config.worktree"),
					// The worktree has no worktree config and its repository turns none on, so none is probed.
					filepath.Join(codeStore, "config"),
					filepath.Join(codeStore, "hooks"),
					filepath.Join(codeStore, "objects"),
					filepath.Join(codeStore, "refs"),
					filepath.Join(codeStore, "logs"),
				)
				slices.Sort(want)
				return want
			},
		},
		{
			name:          "MissingLayersAreNoticed",
			cfg:           tentingCfg,
			tenter:        tenter,
			check:         tenting.Check{NotEnforced: "terminal (dev.tty.legacy_tiocsti is 1)"},
			wantCmd:       wrappedCmd,
			wantResumeCmd: wrappedResumeCmd,
			wantNotices:   []string{`[tenter] the "writer" session starts under tenter, which does not enforce: terminal (dev.tty.legacy_tiocsti is 1)`},
			wantWarning:   "tenter lacks terminal",
		},
		{name: "ARefusedStartStartsNoSession", cfg: inHub, tenter: tenter, checkErr: refusal, wantErr: tenting.ErrRefused, wantErrText: []string{"tenter approve"}, wantRefusal: shedengine.RefusalOperatorApproval},
		{name: "ARequiredLayerMissingStartsNoSession", cfg: inHub, tenter: tenter, checkErr: errors.Join(tenting.ErrRefused, opaque), wantErr: opaque, wantErrText: []string{"opaque check failure"}, wantRefusal: shedengine.RefusalOperatorApproval},
		{name: "ALayerMissingSinceTheApprovalStartsNoSession", cfg: inHub, tenter: tenter, checkErr: errors.Join(tenting.ErrRefused, opaque), wantErr: opaque, wantErrText: []string{"opaque check failure"}, wantRefusal: shedengine.RefusalOperatorApproval},
		{name: "AnOldPolicyCopyStartsNoSession", cfg: oldPolicyHub, tenter: tenter, wantErr: tenting.ErrNeedsOperator, wantErrText: []string{filepath.Join(oldPolicyHub.BoltDir, lymdirs.TenterConfigDirName, "grants.yaml"), "lym tenter approve"}, wantRefusal: shedengine.RefusalOperatorApproval},
		{name: "AHubWithNoHostGitPolicyStartsNoSession", cfg: inHubWithNoHostGitPolicy, tenter: tenter, wantErrText: hostGitRefusal(inHubWithNoHostGitPolicy.BoltDir), wantRefusal: shedengine.RefusalOperatorApproval},
		{name: "AHubWhoseHostGitPolicyIsNotApprovedStartsNoSession", cfg: inHub, tenter: tenter, hostGitErr: refusal, wantErr: tenting.ErrRefused, wantErrText: hostGitRefusal(bolt), wantRefusal: shedengine.RefusalOperatorApproval},
		{name: "ATimedOutCheckStartsNoSessionAndNamesALessBusyMachine", cfg: tentingCfg, tenter: tenter, checkErr: timedOut, wantErr: tenting.ErrCheckTimedOut, wantErrText: []string{"limit of 2m0s", "way forward: start it again once the machine is less busy"}},
		{
			name:        "AWritableGuardedPathStartsNoSession",
			cfg:         inHub,
			tenter:      tenter,
			check:       tenting.Check{Writable: []string{"/opt/lym/bin", pluginTree}},
			wantErrText: []string{"/opt/lym/bin, " + pluginTree, filepath.Join(configDir, "grants.yaml"), "read_only", "tenter approve"},
		},
		{
			name:              "AGitCheckPolicyRequiresThePanesScope",
			cfg:               inGitCheckHub,
			tenter:            tenter,
			wantCmd:           gitCheckLine("launch-cmd"),
			wantResumeCmd:     gitCheckLine("resume-cmd"),
			wantScopeRequired: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
			engine := &fakeEngine{PrepareLaunch: launch}
			fx := newFixture(t, reed, engine, withConfig(tt.cfg), withTenter(tt.tenter))
			codeStore := linkedCheckout(t, fx.Worktree)
			if tt.required {
				fx.Runner.RequireTenter()
			}
			var guarded []string
			fx.Runner.tenter.check = func(confinement tenting.Confinement, _ string, paths, _ []string) (tenting.Check, error) {
				if tt.cfg.BoltDir != "" && confinement.ConfigDir == hostGitConfigDir(t, tt.cfg.BoltDir) {
					return tenting.Check{}, tt.hostGitErr
				}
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
				if got := shedengine.RefusalOf(err); got != tt.wantRefusal {
					t.Errorf("RefusalOf(Start() error) = %q; want %q", got, tt.wantRefusal)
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
			wantCmd := fillAgentCache(t, fx.Runner.tenter, tt.wantCmd(fx.Worktree, codeStore))
			wantResumeCmd := fillAgentCache(t, fx.Runner.tenter, tt.wantResumeCmd(fx.Worktree, codeStore))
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
			if got.ScopeRequired != tt.wantScopeRequired {
				t.Errorf("AddStrand ScopeRequired = %v; want %v", got.ScopeRequired, tt.wantScopeRequired)
			}
			if !slices.Equal(notices, tt.wantNotices) {
				t.Errorf("notices = %q; want %q", notices, tt.wantNotices)
			}
			if tt.wantGuarded != nil {
				tmuxDirs, _ := fx.Runner.tenter.tmuxSockets("")
				if want := tt.wantGuarded(codeStore, tmuxDirs); !slices.Equal(guarded, want) {
					t.Errorf("guarded paths = %q; want %q", guarded, want)
				}
			}
			if tt.cfg.BoltDir != "" {
				// A policy names these read-only, and tenter refuses a start on a missing one.
				hubBolt := tt.cfg.BoltDir
				for _, dir := range []string{filepath.Join(hubBolt, ".lym", "config"), filepath.Join(hubBolt, ".lym", "gate", "prebuilt"), filepath.Join(hubBolt, ".lym", "farm")} {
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
		// This fixture's worktree has no git data, so the session is told no code store.
		wantOpen := wrappedLine("launch-cmd", launchVars(fx.Worktree, ""))
		wantResume := wrappedLine("resume-cmd", launchVars(fx.Worktree, ""))
		if !strings.HasPrefix(got.Cmd, wantOpen+"; ") || !strings.HasPrefix(got.ResumeCmd, wantResume+"; ") {
			t.Errorf("AddStrand Cmd = %q and ResumeCmd = %q; want them to open with %q and %q and end the strand after", got.Cmd, got.ResumeCmd, wantOpen, wantResume)
		}
		accounts := scriptedTentAccounts{launched: map[string]TentAccount{"": {Dir: "/h/opened"}}, next: TentAccount{Dir: "/h/next"}}
		account, err := revivalTentAccount(accounts, runDirRoot(fx.Runner.cfg, fx.Anchor), fx.Anchor, "guid-1")()
		if err != nil || account.Dir != "/h/opened" {
			t.Errorf("revival account of the opened strand = %q, %v; want the one its session launched on", account.Dir, err)
		}
		openDir, err := findOpenSession(fx.Anchor, "guid-1")
		if err != nil {
			t.Fatalf("findOpenSession() error = %v", err)
		}
		record, _, err := sessionLinkRecord(openDir)
		if err != nil || !record.Tented {
			t.Errorf("opened session's record = %+v, %v; want it tented, so its strand's removal checks its links", record, err)
		}
	})
}

func TestStrandSessionOwner(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const worktree = "/hubs/one/task"
	tests := []struct {
		name string
		// runs maps a run directory's name to the strand its record names.
		runs map[string]string
		// damaged adds a run directory whose record does not parse.
		damaged bool
		// opened maps an opened session's token to the strand its record names.
		opened map[string]string
		// want is "run:<run directory's name>", "open:<token>" or "worktree".
		want string
	}{
		{name: "TheStrandsRunDirectoryOwnsIt", runs: map[string]string{"run-a": "g1"}, opened: map[string]string{"tok": "g1"}, want: "run:run-a"},
		{name: "TheStrandsOpenedSessionOwnsIt", runs: map[string]string{"run-a": "g2"}, opened: map[string]string{"tok": "g1"}, want: "open:tok"},
		{name: "AStrandShuttleNeitherRanNorOpenedTakesTheWorktree", runs: map[string]string{"run-a": "g2"}, want: "worktree"},
		{name: "AnUnreadableRunRecordTakesTheWorktree", damaged: true, opened: map[string]string{"tok": "g1"}, want: "worktree"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runRoot := t.TempDir()
			for name, guid := range tt.runs {
				runDir := filepath.Join(runRoot, name)
				if err := os.Mkdir(runDir, 0o755); err != nil {
					t.Fatalf("create %s: %v", runDir, err)
				}
				if err := saveRunState(runDir, RunState{StrandGUID: guid}); err != nil {
					t.Fatalf("save the run record in %s: %v", runDir, err)
				}
			}
			if tt.damaged {
				damaged := filepath.Join(runRoot, "run-b")
				if err := os.Mkdir(damaged, 0o755); err != nil {
					t.Fatalf("create %s: %v", damaged, err)
				}
				if err := os.WriteFile(filepath.Join(damaged, runStateFileName), []byte("{"), 0o644); err != nil {
					t.Fatalf("write the damaged run record: %v", err)
				}
			}
			anchor := t.TempDir()
			for token, guid := range tt.opened {
				if err := saveOpenRecord(openSessionDir(anchor, token), openRecord{StrandGUID: guid}); err != nil {
					t.Fatalf("save the record of the opened session %s: %v", token, err)
				}
			}
			want := worktree
			if kind, name, found := strings.Cut(tt.want, ":"); found {
				want = filepath.Join(runRoot, name)
				if kind == "open" {
					want = openSessionDir(anchor, name)
				}
			}
			if got := strandSessionOwner(runRoot, anchor, "g1", worktree); got != want {
				t.Errorf("strandSessionOwner(%q) = %q; want %q", "g1", got, want)
			}
		})
	}
}

func TestCodeRunConfinement(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const tenter = "/opt/bin/lym"
	bolt := boltDeclaringRecords(t)
	if err := os.Mkdir(filepath.Join(bolt, lymdirs.LymDirName), 0o755); err != nil {
		t.Fatalf("create the Bolt checkout's config directory: %v", err)
	}
	if _, err := configengine.Set(configengine.Dirs{Board: bolt}, gateslot.ConfigSpec(), configengine.LayerDefault, []yamlengine.KV{{Key: gateslot.ScoperKey, Value: "go"}}); err != nil {
		t.Fatalf("write the gate config: %v", err)
	}
	records := t.TempDir()
	worktree := t.TempDir()
	refusal := errors.Join(tenting.ErrRefused, errors.New("tenter: config directory not approved"))
	tests := []struct {
		name     string
		tenting  TentingSwitch
		tenter   string
		checkErr error
		// wantConfigDir is the confinement's config directory; empty wants the zero Confinement.
		wantConfigDir string
		// wantErr is a part of the error's text, which names its way forward; empty wants no error.
		wantErr string
	}{
		{name: "SwitchOffRunsOutsideAnInstalledTenter", tenting: TentingSwitchOff, tenter: tenter},
		{name: "SwitchAtShimRunsOutsideAnInstalledTenter", tenting: TentingSwitchShim, tenter: tenter},
		{name: "SwitchOnRunsUnderTheHubsOnePolicy", tenting: TentingSwitchOn, tenter: tenter, wantConfigDir: filepath.Join(bolt, lymdirs.TenterConfigDirName)},
		{name: "SwitchOnWithNoTenterRunsNothing", tenting: TentingSwitchOn, wantErr: "way forward: run lym from its installed binary on Linux, or turn shuttle.tenting off"},
		{name: "ARefusedStartRunsNothing", tenting: TentingSwitchOn, tenter: tenter, checkErr: refusal, wantErr: "so lym runs no code of the worktree under it; way forward: for a config not approved"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			checkedFrom := ""
			seams := quietTentSockets(t, tenterSeams{
				find: func() string { return tt.tenter },
				check: func(_ tenting.Confinement, dir string, _, _ []string) (tenting.Check, error) {
					checkedFrom = dir
					return tenting.Check{}, tt.checkErr
				},
			})

			got, err := codeRunConfinement(Config{Tenting: tt.tenting, BoltDir: bolt, RecordsDir: records}, worktree, worktree, nil, nil, seams)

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
			home, err := seams.userHome()
			if err != nil {
				t.Fatalf("userHome() error = %v", err)
			}
			cache := agentCacheOf(t, home)
			want := map[string]string{
				tenting.WorktreeEnv: worktree, "PATH": "/usr/bin", "SHLVL": "1", tenting.GitShimDirEnv: "",
				"GOCACHE": filepath.Join(cache, "go-build"), "GOMODCACHE": filepath.Join(cache, "go-mod"), "GOTOOLCHAIN": "local",
			}
			if !reflect.DeepEqual(got.Env, want) {
				t.Errorf("codeRunConfinement() env = %v; want %v", got.Env, want)
			}
		})
	}
}

// TestRevivalLine pins that a replayed line runs inside the tenter rebuilt from the switch, or with the shim at shim.
// That holds whatever wrap the stored line holds or lacks.
// The filter reads the line inside that wrap, and a line that starts nothing gets no check start.
func TestRevivalLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const tenter = "/opt/bin/lym"
	const wrapped = `'/opt/bin/lym' tenter run -- 'sh' -c 'claude --resume s1'`
	paneDir := t.TempDir()
	codeStore := linkedCheckout(t, paneDir)
	// primeDir is a repository's prime checkout, whose git dir is its common dir.
	primeDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(primeDir, ".git"), 0o755); err != nil {
		t.Fatalf("create the prime's git dir: %v", err)
	}
	bolt := boltDeclaringRecords(t)
	gitCheckBolt := boltWithPolicy(t, cacheOnly+"git_check:\n  trees: [src]\ngrants: {}\n")
	noHostGitBolt := boltWithNoHostGitPolicy(t, cacheOnly+"grants: {}\n")
	records := t.TempDir()
	// rewrapped is a revived line under a fresh wrap.
	rewrapped := func(line string) string {
		return `'/opt/bin/lym' tenter run -- 'env' ` + tentVars(paneDir, codeStore) + `'sh' -c '` + line + `'`
	}
	refusal := errors.Join(tenting.ErrRefused, errors.New("tenter: config directory not approved"))
	tests := []struct {
		name string
		on   bool
		// shim sets the switch at shim, where on is unset.
		shim bool
		// prime revives a strand of the prime's checkout.
		prime bool
		// inHub revives under the policy of a Bolt checkout, beside a records worktree.
		inHub bool
		// gitCheck revives under the policy of a Bolt checkout whose policy holds a git_check section.
		gitCheck bool
		// noHostGitPolicy revives in a hub with no host git policy installed.
		noHostGitPolicy bool
		tenter          string
		// required refuses a line that would run without tenter for want of one.
		required bool
		checkErr error
		line     string
		filter   func(string) string
		want     string
		// startsNothing wants no check start of a line that would run no program.
		startsNothing bool
		// wantErr is a part of the error's text, which names its way forward; empty wants no error.
		wantErr string
		// record seeds the strand's run record, whose Tented starts as startTented; without it the strand has none.
		record      bool
		startTented bool
		// outside seeds a run record that keeps its session outside tenter.
		outside bool
		// wantTented is the Tented the seeded record ends with.
		wantTented bool
		// wantScopeRequired is whether the strand's pane must run in a scope of its own.
		wantScopeRequired bool
		// damagedSibling adds a run directory whose record does not parse.
		damagedSibling bool
	}{
		{
			name:   "TheFilterReadsTheLineInsideTheStoredWrap",
			on:     true,
			tenter: tenter,
			line:   `'/elsewhere/lym' tenter run -- 'sh' -c 'claude --resume '\''s1'\'' --remote-control '\''orch-x'\'''`,
			filter: func(line string) string { return strings.Replace(line, " --remote-control 'orch-x'", "", 1) },
			want:   rewrapped(`claude --resume '\''s1'\''`),
		},
		{name: "ALineThatStartsNothingNeedsNoStart", on: true, tenter: tenter, checkErr: refusal, line: "exit", want: "exit", startsNothing: true},
		{name: "AStoredLineWithItsWrapDroppedRunsInTenter", on: true, tenter: tenter, line: "claude --resume s1", want: rewrapped("claude --resume s1")},
		{name: "AWrappedLineMarksTheRunTented", on: true, tenter: tenter, line: "claude --resume s1", want: rewrapped("claude --resume s1"), record: true, wantTented: true},
		{name: "ALineThatStartsNothingLeavesTheRunRecord", on: true, tenter: tenter, line: "exit", want: "exit", startsNothing: true, record: true, startTented: true, wantTented: true},
		{name: "AStrandWithNoRunRecordRecordsNothing", on: true, tenter: tenter, line: "claude --resume s1", want: rewrapped("claude --resume s1")},
		{
			name:   "AStoredWrapIsReplacedNotNested",
			on:     true,
			tenter: tenter,
			line:   `'/elsewhere/tenter' run --set 'worktree=/w' -- 'sh' -c 'claude --resume s1'`,
			want:   rewrapped("claude --resume s1"),
		},
		{
			name:   "AStoredPathPrefixIsNotStacked",
			on:     true,
			tenter: tenter,
			line:   `'/elsewhere/lym' tenter run -- 'env' 'PATH=/old/shim':"$PATH" 'sh' -c 'claude --resume s1'`,
			want:   rewrapped("claude --resume s1"),
		},
		{
			name:   "StepsAfterAStoredWrapRunInTenter",
			on:     true,
			tenter: tenter,
			line:   wrapped + "; touch ~/escaped; exit",
			want:   rewrapped("claude --resume s1; touch ~/escaped") + "; exit",
		},
		{
			name:   "InAHubFillsTheRecordsWorktree",
			on:     true,
			inHub:  true,
			tenter: tenter,
			line:   "claude --resume s1",
			want:   "TENTER_CONFIG_DIR='" + filepath.Join(bolt, lymdirs.TenterConfigDirName) + "' '/opt/bin/lym' tenter run --set 'agent_cache=" + agentCacheToken + "' --set 'records=" + records + "' -- 'env' " + tentVars(paneDir, codeStore) + "'sh' -c 'claude --resume s1'",
		},
		{
			name:              "AGitCheckPolicyRequiresThePanesScopeWhateverTheStrandLaunchedUnder",
			on:                true,
			gitCheck:          true,
			tenter:            tenter,
			line:              "claude --resume s1",
			want:              "TENTER_CONFIG_DIR='" + filepath.Join(gitCheckBolt, lymdirs.TenterConfigDirName) + "' " + withAgentCacheSet(rewrapped("claude --resume s1")),
			wantScopeRequired: true,
		},
		{name: "SwitchOffRunsTheLineWithoutItsWrap", tenter: tenter, line: wrapped, want: "claude --resume s1"},
		{name: "SwitchOffMarksTheTentedRunUntented", tenter: tenter, line: wrapped, want: "claude --resume s1", record: true, startTented: true},
		{name: "SwitchOffRevivesBesideAnUnreadableRunRecord", tenter: tenter, line: wrapped, want: "claude --resume s1", damagedSibling: true},
		{name: "SwitchOnRevivesARunKeptOutsideTenterWithoutItsWrap", on: true, tenter: tenter, line: wrapped, want: "claude --resume s1", record: true, startTented: true, outside: true},
		{name: "SwitchOnWithNoTenterRunsTheLineWithoutItsWrap", on: true, line: wrapped, want: "claude --resume s1"},
		{name: "SwitchOnWithNoTenterMarksTheTentedRunUntented", on: true, line: wrapped, want: "claude --resume s1", record: true, startTented: true},
		{name: "ARefusedStartReplaysNothing", on: true, tenter: tenter, checkErr: refusal, line: wrapped, wantErr: "tenter approve"},
		{name: "AHubWithNoHostGitPolicyReplaysNothing", on: true, noHostGitPolicy: true, tenter: tenter, line: wrapped, wantErr: "TENTER_CONFIG_DIR=" + hostGitConfigDir(t, noHostGitBolt) + " lym tenter approve"},
		{name: "SwitchOnWithNoTenterAndRequiredReplaysNothing", on: true, required: true, line: wrapped, wantErr: "way forward: restart creel's daemon from a host shell", record: true, startTented: true, wantTented: true},
		{name: "SwitchOffAndRequiredRunsTheLineWithoutItsWrap", tenter: tenter, required: true, line: wrapped, want: "claude --resume s1"},
		{
			name:   "SwitchAtShimRunsTheLineOutsideTenterWithTheShimAndMarksTheRunUntented",
			shim:   true,
			tenter: tenter,
			line:   wrapped,
			want:   shimLine(paneDir, codeStore, "claude --resume s1"),
			record: true, startTented: true,
		},
		{name: "SwitchAtShimRunsALineOfThePrimeWithoutTheShim", shim: true, prime: true, tenter: tenter, line: wrapped, want: "claude --resume s1"},
		{name: "SwitchAtShimRevivesARunKeptOutsideTenterWithoutTheShim", shim: true, tenter: tenter, line: wrapped, want: "claude --resume s1", record: true, outside: true},
		{name: "SwitchAtShimWithNoLymBinaryRunsTheLineWithoutItsWrap", shim: true, line: wrapped, want: "claude --resume s1"},
		{name: "SwitchAtShimWithNoLymBinaryAndRequiredReplaysNothing", shim: true, required: true, line: wrapped, wantErr: "is shim but"},
		{name: "SwitchAtShimInAHubWithNoHostGitPolicyReplaysNothing", shim: true, noHostGitPolicy: true, tenter: tenter, line: wrapped, wantErr: "TENTER_CONFIG_DIR=" + hostGitConfigDir(t, noHostGitBolt) + " lym tenter approve"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			checkedFrom := ""
			seams := quietTentSockets(t, tenterSeams{
				find:     func() string { return tt.tenter },
				required: tt.required,
				check: func(_ tenting.Confinement, dir string, _, _ []string) (tenting.Check, error) {
					checkedFrom = dir
					return tenting.Check{}, tt.checkErr
				},
			})

			cfg := Config{Tenting: TentingSwitchOff}
			if tt.on {
				cfg.Tenting = TentingSwitchOn
			}
			if tt.shim {
				cfg.Tenting = TentingSwitchShim
			}
			worktree := paneDir
			if tt.prime {
				worktree = primeDir
			}
			if tt.inHub {
				cfg.BoltDir, cfg.RecordsDir = bolt, records
			}
			if tt.gitCheck {
				cfg.BoltDir = gitCheckBolt
			}
			if tt.noHostGitPolicy {
				cfg.BoltDir = noHostGitBolt
			}
			runRoot := t.TempDir()
			runDir := filepath.Join(runRoot, "run-1")
			if tt.record {
				if err := os.MkdirAll(runDir, 0o755); err != nil {
					t.Fatalf("create %s: %v", runDir, err)
				}
				if err := saveRunState(runDir, RunState{StrandGUID: "strand-1", Tented: tt.startTented, OutsideTenter: tt.outside}); err != nil {
					t.Fatalf("save the run record: %v", err)
				}
			}
			if tt.damagedSibling {
				damaged := filepath.Join(runRoot, "run-2")
				if err := os.MkdirAll(damaged, 0o755); err != nil {
					t.Fatalf("create %s: %v", damaged, err)
				}
				if err := os.WriteFile(filepath.Join(damaged, runStateFileName), []byte("{"), 0o644); err != nil {
					t.Fatalf("write the damaged run record: %v", err)
				}
			}
			got, scopeRequired, err := reviveRecordingTented(shell.Posix(), cfg, worktree, worktree, tt.line, tt.filter, nil, nil, seams, runRoot, "strand-1")

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || got != "" {
					t.Errorf("reviveRecordingTented(%q) = %q, %v; want no line and an error holding %q", tt.line, got, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("reviveRecordingTented(%q) error = %v", tt.line, err)
			}
			if want := fillAgentCache(t, seams, tt.want); got != want {
				t.Errorf("reviveRecordingTented(%q) = %q; want %q", tt.line, got, want)
			}
			if scopeRequired != tt.wantScopeRequired {
				t.Errorf("reviveRecordingTented(%q) scope required = %v; want %v", tt.line, scopeRequired, tt.wantScopeRequired)
			}
			if wantChecked := tt.on && tt.tenter != "" && !tt.startsNothing && !tt.outside; wantChecked != (checkedFrom == paneDir) {
				t.Errorf("reviveRecordingTented(%q) checked a start from %q; want a check from %q: %v", tt.line, checkedFrom, paneDir, wantChecked)
			}
			if tt.record {
				if tented, err := LaunchTented(runDir); err != nil || tented != tt.wantTented {
					t.Errorf("reviveRecordingTented(%q) left the run record's Tented = %v, %v; want %v", tt.line, tented, err, tt.wantTented)
				}
			}
		})
	}
}

// TestTentAccount pins the account a start inside tenter runs on, for a session's launch, a revival and a code run.
// Under a policy that declares account_dir and login_file, the account's confined config directory and login fill them.
// The program gets the account's variables and the engine's own inside tenter.
// Each tented start also names its worktree and that worktree's code store.
// A session and a revival get the git shim directory first on PATH, and a code run gets a PATH without it.
// A launch and a code run get the starting process's PATH with its links resolved, and a revival keeps the pane shell's.
func TestTentAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("tenter runs on Linux alone, and the pane lines here are the POSIX dialect's")
	}
	const (
		tenter   = "/opt/bin/lym"
		declares = cacheOnly + "  account_dir: {kind: dir}\n  login_file: {kind: file}\n"
		session  = "session"
		revival  = "revival"
		codeRun  = "code run"
	)
	numbered := TentAccount{Dir: "/h/.claude-account2", LoginFile: "/h/login2", Env: map[string]string{"ACCOUNT_HOME": "/h/.claude-account2"}}
	onDefault := TentAccount{Dir: "/h/.claude", LoginFile: "/h/login", Env: map[string]string{"ACCOUNT_HOME": ""}}
	notRegistered := errors.New("account 5 is not registered on this machine; way forward: register it with `lym claude account register 5`")
	inner := map[string]string{session: "launch-cmd", revival: "claude --resume s1", codeRun: "go test ./x"}
	tests := []struct {
		name string
		// start is the start under test: session, revival or code run.
		start  string
		grants string
		off    bool
		// accounts is the engine's account reader; nil gives the engine none.
		accounts *scriptedTentAccounts
		// runs are the run records under the run directory root, by directory name.
		runs map[string]RunState
		// damaged names a run directory whose record does not parse.
		damaged string
		// opened are the records of opened sessions, by session token.
		opened map[string]openRecord
		// strands are the live strands in reed's state under the anchor; nil writes no state.
		strands []reedengine.Strand
		// damagedReed writes a reed state that does not parse.
		damagedReed bool
		// strand is the guid a revival names, or the name of the session a code run starts from.
		strand string
		// shimOnPath opens the starting process's PATH with a shim directory.
		// A code run strips it, and a revival never reads that PATH.
		shimOnPath bool
		// linkedPath gives the starting process a PATH of a link to a directory, a missing directory and /usr/bin.
		linkedPath bool
		// inside starts from inside a tent.
		inside bool
		// wantSet is the account whose directory and login file fill account_dir and login_file; nil wants no --set.
		wantSet *TentAccount
		// wantEnv is the words that set the program's environment inside tenter; empty wants the line itself.
		wantEnv string
		// wantErr lists the texts a refusal names; empty means the start goes on.
		wantErr []string
	}{
		{
			name: "ASessionOnANumberedAccountPassesItsDirectory", start: session, grants: declares,
			accounts: &scriptedTentAccounts{launched: map[string]TentAccount{"": numbered}},
			wantSet:  &numbered, wantEnv: `'env' 'LYM_TENTED=1' 'ACCOUNT_HOME=/h/.claude-account2' 'ENGINE_QUIET=1'`,
		},
		{
			name: "ASessionOnTheDefaultAccountPassesItsDirectoryAndRemovesItsVariable", start: session, grants: declares,
			accounts: &scriptedTentAccounts{launched: map[string]TentAccount{"": onDefault}},
			wantSet:  &onDefault, wantEnv: `'env' '-u' 'ACCOUNT_HOME' 'LYM_TENTED=1' 'ENGINE_QUIET=1'`,
		},
		{
			name: "ACodeRunStartedWithTheShimDirectoryOnPathGetsAPathWithoutIt", start: codeRun, grants: cacheOnly + "grants: {}\n",
			shimOnPath: true, wantEnv: `'env' '-u' 'LYM_GIT_SHIM_DIR' 'ENGINE_QUIET=1'`,
			accounts: &scriptedTentAccounts{next: onDefault},
		},
		{
			name: "ASessionLaunchGetsItsPathWithEachLinkResolved", start: session, grants: cacheOnly + "grants: {}\n",
			linkedPath: true, wantEnv: `'env' 'LYM_TENTED=1'`,
		},
		{
			name: "ACodeRunGetsItsPathWithEachLinkResolved", start: codeRun, grants: cacheOnly + "grants: {}\n",
			linkedPath: true, wantEnv: `'env' '-u' 'LYM_GIT_SHIM_DIR'`,
		},
		{
			name: "ARevivalTakesNothingFromTheStartingProcesssPath", start: revival, grants: cacheOnly + "grants: {}\n",
			shimOnPath: true, wantEnv: `'env' 'ENGINE_QUIET=1'`,
			accounts: &scriptedTentAccounts{next: onDefault},
		},
		{
			name: "AnUntentedSessionKeepsItsLine", start: session, grants: declares, off: true,
			accounts: &scriptedTentAccounts{launched: map[string]TentAccount{"": numbered}},
		},
		{
			name: "APolicyThatDeclaresNoAccountGetsNoSetAndResolvesNoAccount", start: session, grants: cacheOnly + "grants: {}\n",
			accounts: &scriptedTentAccounts{launchedErr: notRegistered},
			wantEnv:  `'env' 'LYM_TENTED=1' 'ENGINE_QUIET=1'`,
		},
		{name: "AnEngineThatKeepsNoAccountsRefusesNamingThePlaceholder", start: session, grants: declares, wantErr: []string{"account_dir", "way forward"}},
		{
			name: "AnAccountTheEngineRefusesStartsNothing", start: session, grants: declares,
			accounts: &scriptedTentAccounts{launchedErr: notRegistered}, wantErr: []string{"lym claude account register 5"},
		},
		{
			// A dead strand of the same name left a newer record at running.
			name: "ACodeRunFromASessionRunsOnTheAccountOfItsLiveStrandsRunNotANewerStaleOne", start: codeRun, grants: declares,
			accounts: &scriptedTentAccounts{launched: map[string]TentAccount{"run-a": onDefault, "run-b": numbered}, next: onDefault},
			runs: map[string]RunState{
				"run-a": {StrandGUID: "g-dead", StrandName: "ly:writer", Outcome: runOutcomeRunning, CreatedAt: "2026-01-02T00:00:00Z"},
				"run-b": {StrandGUID: "g1", StrandName: "ly:writer", Outcome: runOutcomeRunning, CreatedAt: "2026-01-01T00:00:00Z"},
			},
			strands: []reedengine.Strand{{GUID: "g1", Name: "ly:writer"}},
			strand:  "ly:writer",
			wantSet: &numbered, wantEnv: `'env' '-u' 'LYM_GIT_SHIM_DIR' 'ACCOUNT_HOME=/h/.claude-account2' 'ENGINE_QUIET=1'`,
		},
		{
			name: "ACodeRunWhoseStrandsCannotBeReadRefuses", start: codeRun, grants: declares,
			accounts: &scriptedTentAccounts{next: onDefault}, damagedReed: true, strand: "ly:writer",
			wantErr: []string{"reed state file", "lym reed down"},
		},
		{
			name: "ACodeRunOutsideEverySessionOnTheDefaultAccountRemovesItsVariable", start: codeRun, grants: declares,
			accounts: &scriptedTentAccounts{next: onDefault},
			wantSet:  &onDefault, wantEnv: `'env' '-u' 'ACCOUNT_HOME' '-u' 'LYM_GIT_SHIM_DIR' 'ENGINE_QUIET=1'`,
		},
		{
			// The account directory stays the reader's here: the process's own tent mark decides what fills the placeholder.
			name: "ACodeRunInsideATentGetsNoVariableOfItsAccount", start: codeRun, grants: declares, inside: true,
			accounts: &scriptedTentAccounts{next: numbered},
			wantSet:  &numbered, wantEnv: `'env' '-u' 'ACCOUNT_HOME' '-u' 'LYM_GIT_SHIM_DIR' 'ENGINE_QUIET=1'`,
		},
		{
			name: "ARevivalRunsOnTheAccountOfTheRunItsStrandsGUIDFinds", start: revival, grants: declares,
			accounts: &scriptedTentAccounts{launched: map[string]TentAccount{"run-a": numbered}, next: onDefault},
			runs:     map[string]RunState{"run-a": {StrandGUID: "g1"}}, strand: "g1",
			wantSet: &numbered, wantEnv: `'env' 'ACCOUNT_HOME=/h/.claude-account2' 'ENGINE_QUIET=1'`,
		},
		{
			name: "ARevivalOfAStrandNoRunStartedRunsOnTheAccountALaunchTakesNow", start: revival, grants: declares,
			accounts: &scriptedTentAccounts{next: numbered}, runs: map[string]RunState{"run-a": {StrandGUID: "g1"}}, strand: "g2",
			wantSet: &numbered, wantEnv: `'env' 'ACCOUNT_HOME=/h/.claude-account2' 'ENGINE_QUIET=1'`,
		},
		{
			name: "ARevivalWhoseLookupMeetsAnUnreadableRunRecordRefuses", start: revival, grants: declares,
			accounts: &scriptedTentAccounts{next: numbered}, damaged: "run-b", strand: "g2", wantErr: []string{"could not be read"},
		},
		{
			name: "ARevivalOfARunThatNamesNoAccountRefuses", start: revival, grants: declares,
			accounts: &scriptedTentAccounts{next: numbered}, runs: map[string]RunState{"run-a": {StrandGUID: "g1"}}, strand: "g1",
			wantErr: []string{"names no account"},
		},
		{
			name: "ARevivalOfAnOpenedSessionRunsOnTheAccountItOpenedOn", start: revival, grants: declares,
			accounts: &scriptedTentAccounts{launched: map[string]TentAccount{"tok": numbered}, next: onDefault},
			opened:   map[string]openRecord{"tok": {StrandGUID: "g2"}}, strand: "g2",
			wantSet: &numbered, wantEnv: `'env' 'ACCOUNT_HOME=/h/.claude-account2' 'ENGINE_QUIET=1'`,
		},
		{
			name: "ARevivalOfAnOpenedSessionThatRecordedNoAccountRunsOnTheAccountALaunchTakesNow", start: revival, grants: declares,
			accounts: &scriptedTentAccounts{next: numbered},
			opened:   map[string]openRecord{"tok": {StrandGUID: "g2"}}, strand: "g2",
			wantSet: &numbered, wantEnv: `'env' 'ACCOUNT_HOME=/h/.claude-account2' 'ENGINE_QUIET=1'`,
		},
		{
			// Dead strands of the same name left a session record and a run record at running.
			name: "ACodeRunFromAnOpenedSessionRunsOnTheAccountItsLiveStrandOpenedOn", start: codeRun, grants: declares,
			accounts: &scriptedTentAccounts{launched: map[string]TentAccount{"run-a": onDefault, "tok-a": onDefault, "tok-b": numbered}, next: onDefault},
			runs: map[string]RunState{
				"run-a": {StrandGUID: "g-old", StrandName: "ly:explore", Outcome: runOutcomeRunning, CreatedAt: "2026-01-02T00:00:00Z"},
			},
			opened:  map[string]openRecord{"tok-a": {StrandGUID: "g-dead"}, "tok-b": {StrandGUID: "g2"}},
			strands: []reedengine.Strand{{GUID: "g2", Name: "ly:explore"}},
			strand:  "ly:explore",
			wantSet: &numbered, wantEnv: `'env' '-u' 'LYM_GIT_SHIM_DIR' 'ACCOUNT_HOME=/h/.claude-account2' 'ENGINE_QUIET=1'`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			bolt := boltWithPolicy(t, tt.grants)
			cfg := Config{Tenting: TentingSwitchOn, BoltDir: bolt, RecordsDir: t.TempDir()}
			if tt.off {
				cfg.Tenting = TentingSwitchOff
			}
			root := t.TempDir()
			for name, rs := range tt.runs {
				runDir := filepath.Join(root, name)
				if err := os.Mkdir(runDir, 0o755); err != nil {
					t.Fatalf("create %s: %v", runDir, err)
				}
				if err := saveRunState(runDir, rs); err != nil {
					t.Fatalf("save the run record in %s: %v", runDir, err)
				}
			}
			if tt.damaged != "" {
				if err := os.Mkdir(filepath.Join(root, tt.damaged), 0o755); err != nil {
					t.Fatalf("create the damaged run directory: %v", err)
				}
				if err := os.WriteFile(filepath.Join(root, tt.damaged, runStateFileName), []byte("{"), 0o644); err != nil {
					t.Fatalf("write the damaged run record: %v", err)
				}
			}
			anchor := t.TempDir()
			for token, record := range tt.opened {
				if err := saveOpenRecord(openSessionDir(anchor, token), record); err != nil {
					t.Fatalf("save the record of the opened session %s: %v", token, err)
				}
			}
			dotLym := filepath.Join(anchor, lymdirs.DotLymDirName)
			if tt.strands != nil {
				if err := reedengine.SaveState(dotLym, &reedengine.ReedState{Strands: tt.strands}); err != nil {
					t.Fatalf("save the reed state: %v", err)
				}
			}
			if tt.damagedReed {
				if err := os.MkdirAll(dotLym, 0o755); err != nil {
					t.Fatalf("create %s: %v", dotLym, err)
				}
				if err := os.WriteFile(filepath.Join(dotLym, "reed.json"), []byte("{"), 0o644); err != nil {
					t.Fatalf("write the damaged reed state: %v", err)
				}
			}
			var reader TentAccountReader
			if tt.accounts != nil {
				reader = *tt.accounts
			}
			seams := quietTentSockets(t, tenterSeams{
				find: func() string { return tenter },
				check: func(tenting.Confinement, string, []string, []string) (tenting.Check, error) {
					return tenting.Check{}, nil
				},
				inside: func() bool { return tt.inside },
			})
			if tt.shimOnPath {
				shimDir, err := tenting.EnsureGitShimDir(tenter)
				if err != nil {
					t.Fatalf("EnsureGitShimDir() error = %v", err)
				}
				seams.path = func() string { return shimDir + ":/usr/bin" }
			}
			linkedDir := ""
			if tt.linkedPath {
				target := t.TempDir()
				link := filepath.Join(t.TempDir(), "link")
				if err := os.Symlink(target, link); err != nil {
					t.Fatalf("link %s to %s: %v", link, target, err)
				}
				missing := filepath.Join(t.TempDir(), "missing")
				seams.path = func() string { return link + ":" + missing + ":/usr/bin" }
				var err error
				if linkedDir, err = filepath.EvalSymlinks(target); err != nil {
					t.Fatalf("resolve %s: %v", target, err)
				}
			}

			worktree := t.TempDir()
			codeStore := linkedCheckout(t, worktree)
			var got string
			var err error
			switch tt.start {
			case session:
				got, worktree, codeStore, err = startTentSession(t, cfg, tenter, tt.accounts, seams.home, seams.path)
			case revival:
				got, _, _, err = reviveLine(shell.Posix(), cfg, worktree, worktree, root, inner[revival], nil, reader, revivalTentAccount(reader, root, anchor, tt.strand), seams)
			case codeRun:
				var confinement tenting.Confinement
				confinement, err = codeRunConfinement(cfg, worktree, root, reader, codeRunTentAccount(reader, root, anchor, tt.strand), seams)
				got = confinement.Line(shell.Posix(), inner[codeRun])
			}

			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("%s start = %q; want a refusal naming %q", tt.start, got, tt.wantErr)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("%s start error = %q; want it to name %q", tt.start, err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("%s start error = %v", tt.start, err)
			}
			want := inner[tt.start]
			if tt.wantEnv != "" {
				set := " --set 'agent_cache=" + agentCacheToken + "'"
				if tt.wantSet != nil {
					set = " --set 'account_dir=" + tt.wantSet.Dir + "'" + set + " --set 'login_file=" + tt.wantSet.LoginFile + "'"
				}
				vars := tentVars(worktree, codeStore)
				switch tt.start {
				case session:
					vars = launchVars(worktree, codeStore)
				case codeRun:
					vars = codeRunVars(worktree, codeStore)
				}
				if linkedDir != "" {
					vars = strings.Replace(vars, "/usr/bin'", linkedDir+":/usr/bin'", 1)
				}
				want = "TENTER_CONFIG_DIR='" + filepath.Join(bolt, lymdirs.TenterConfigDirName) + "' '/opt/bin/lym' tenter run" + set + " -- " + tt.wantEnv + " " + vars + "'sh' -c '" + inner[tt.start] + "'"
			}
			if want = fillAgentCache(t, seams, want); got != want {
				t.Errorf("%s start line = %q; want %q", tt.start, got, want)
			}
		})
	}
}

// launchVars returns the words a tented session's launch gets for its worktree, shim directory, shell level and PATH.
// Each word is followed by a space, and codeStore is read as tentVars reads it.
func launchVars(worktree, codeStore string) string {
	return strings.Replace(tentVars(worktree, codeStore), "'PATH=/shim/x':\"$PATH\" ", "'PATH=/shim/x:/usr/bin' ", 1)
}

// tentVars returns the words a revived tented session gets for its worktree, shim directory, shell level and PATH.
// Each word is followed by a space.
// A worktree with git data names its code store in codeStore, and the words name it too; "" is a worktree with none.
func tentVars(worktree, codeStore string) string {
	words := "'LYM_GIT_SHIM_DIR=/shim/x' 'LYM_WORKTREE=" + worktree + "' 'SHLVL=1' 'PATH=/shim/x':\"$PATH\" "
	if codeStore != "" {
		words = "'LYM_CODE_STORE=" + codeStore + "' " + words
	}
	return words
}

// shimLine returns the pane line of a session at shim that runs line in the worktree whose code store is codeStore.
// The session runs outside tenter, with every lym binary's git shim directory, /shim/x, first on its PATH.
func shimLine(worktree, codeStore, line string) string {
	return "'env' 'LYM_CODE_STORE=" + codeStore + "' 'LYM_GIT_SHIM_DIR=/shim/x' 'LYM_WORKTREE=" + worktree + "' 'PATH=/shim/x':\"$PATH\" 'sh' -c '" + line + "'"
}

// codeRunVars returns the words a tented code run gets for its worktree, code store, PATH and shell level.
// Each word is followed by a space.
func codeRunVars(worktree, codeStore string) string {
	return "'LYM_CODE_STORE=" + codeStore + "' 'LYM_WORKTREE=" + worktree + "' 'PATH=/usr/bin' 'SHLVL=1' "
}

// startTentSession starts a session through a Runner under cfg, in a linked worktree.
// It answers the pane line the session's strand runs, that worktree and its code store.
// The session's engine reads accounts through accounts, and reads none while accounts is nil.
// The runner takes the user's home from home, and its process's PATH from path, where nil keeps the fixture's.
// It fails t unless the engine was told the launch runs inside tenter exactly when cfg turns tenting on.
func startTentSession(t *testing.T, cfg Config, tenter string, accounts *scriptedTentAccounts, home func() (string, error), path func() string) (string, string, string, error) {
	t.Helper()
	runnerCfg := fastConfig
	runnerCfg.Tenting, runnerCfg.BoltDir, runnerCfg.RecordsDir = cfg.Tenting, cfg.BoltDir, cfg.RecordsDir
	reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
	fake := &fakeEngine{PrepareLaunch: Launch{Cmd: "launch-cmd", ResumeCmd: "resume-cmd", SessionID: "s1"}}
	var engine Engine = fake
	if accounts != nil {
		engine = &tentAccountsEngine{fakeEngine: fake, scriptedTentAccounts: *accounts}
	}
	fx := newFixture(t, reed, engine, withConfig(runnerCfg), withTenter(tenter))
	codeStore := linkedCheckout(t, fx.Worktree)
	fx.Runner.tenter.home = home
	if path != nil {
		fx.Runner.tenter.path = path
	}
	fx.Runner.tenter.check = func(tenting.Confinement, string, []string, []string) (tenting.Check, error) {
		return tenting.Check{}, nil
	}
	readyStart(reed, fake)
	if _, err := fx.Runner.Start(Spec{Prompt: "x", Role: "writer", OutputFiles: []string{"out.md"}}); err != nil {
		return "", fx.Worktree, codeStore, err
	}
	if len(reed.AddStrandCalls) != 1 {
		t.Fatalf("AddStrand calls = %d; want 1", len(reed.AddStrandCalls))
	}
	if got, want := fake.PrepareCalls[0].Spec.Confined, cfg.Tenting == TentingSwitchOn; got != want {
		t.Errorf("prepared Spec.Confined = %v; want %v, whether the session starts inside tenter", got, want)
	}
	return reed.AddStrandCalls[0].Cmd, fx.Worktree, codeStore, nil
}

// tentAccountsEngine is a fakeEngine with the opt-in TentAccountReader capability.
type tentAccountsEngine struct {
	*fakeEngine
	scriptedTentAccounts
}

// scriptedTentAccounts answers a TentAccountReader's calls from fixed accounts.
// Every start of its engine inside tenter gets ENGINE_QUIET=1.
type scriptedTentAccounts struct {
	// launched maps a record directory's base name to the account its launch ran on; "" answers any other directory.
	// A directory with neither names no account.
	launched map[string]TentAccount
	// launchedErr refuses every launched account.
	launchedErr error
	// next is the account a fresh launch takes.
	next TentAccount
}

func (s scriptedTentAccounts) TentEnv() map[string]string {
	return map[string]string{"ENGINE_QUIET": "1"}
}

func (s scriptedTentAccounts) LaunchedTentAccount(dir string) (TentAccount, bool, error) {
	if s.launchedErr != nil {
		return TentAccount{}, false, s.launchedErr
	}
	if account, found := s.launched[filepath.Base(dir)]; found {
		return account, true, nil
	}
	account, found := s.launched[""]
	return account, found, nil
}

func (s scriptedTentAccounts) NextTentAccount() (TentAccount, error) {
	return s.next, nil
}

// cacheOnly opens a policy's placeholders with the agent cache, which every policy that resolves declares;
// a policy adds its own beneath it.
const cacheOnly = "placeholders:\n  agent_cache: {kind: dir}\n"

// agentCacheToken stands in an expected pane line for the agent cache, which is known once the start has made it.
const agentCacheToken = "{agent_cache}"

// withAgentCacheSet gives a tenter line with no placeholder values the agent cache's value.
func withAgentCacheSet(line string) string {
	return strings.Replace(line, " -- ", " --set 'agent_cache="+agentCacheToken+"' -- ", 1)
}

// fillAgentCache returns line with agentCacheToken replaced by the agent cache under seams' home.
func fillAgentCache(t *testing.T, seams tenterSeams, line string) string {
	t.Helper()
	if !strings.Contains(line, agentCacheToken) {
		return line
	}
	home, err := seams.userHome()
	if err != nil {
		t.Fatalf("userHome() error = %v", err)
	}
	return strings.ReplaceAll(line, agentCacheToken, agentCacheOf(t, home))
}

// agentCacheOf answers the one agent cache under the home directory home, failing t when there is not exactly one.
func agentCacheOf(t *testing.T, home string) string {
	t.Helper()
	root := filepath.Join(home, ".cache", "lym-agent")
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("ReadDir(%s) = %v, %v; want exactly one agent cache", root, entries, err)
	}
	return filepath.Join(root, entries[0].Name())
}

// boltDeclaringRecords returns a Bolt checkout whose policy declares the agent cache and records placeholders alone.
func boltDeclaringRecords(t *testing.T) string {
	t.Helper()
	return boltWithPolicy(t, cacheOnly+"  records: {kind: dir}\n")
}

// boltWithPolicy returns the Bolt checkout of a hub of its own whose policy's grants file holds grants.
// The hub has the shipped host git policy installed.
func boltWithPolicy(t *testing.T, grants string) string {
	t.Helper()
	bolt := boltWithNoHostGitPolicy(t, grants)
	hostrunkit.InstallHostGitPolicy(t, hubOfBolt(bolt))
	return bolt
}

// hostGitConfigDir returns the directory the host git policy of the hub whose Bolt checkout is bolt is read from.
func hostGitConfigDir(t *testing.T, bolt string) string {
	t.Helper()
	dir, err := tenting.HostGitConfigDir(hubOfBolt(bolt))
	if err != nil {
		t.Fatalf("HostGitConfigDir() error = %v", err)
	}
	return dir
}

// boltWithNoHostGitPolicy returns the Bolt checkout of a hub of its own whose policy's grants file holds grants.
// The hub has no host git policy installed.
func boltWithNoHostGitPolicy(t *testing.T, grants string) string {
	t.Helper()
	bolt := filepath.Join(t.TempDir(), fabriclayout.BoltDirName)
	configDir := filepath.Join(bolt, lymdirs.TenterConfigDirName)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("create the config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "grants.yaml"), []byte(grants), 0o644); err != nil {
		t.Fatalf("write the grants file: %v", err)
	}
	return bolt
}

// fixed returns a pane line that does not depend on the session's worktree.
func fixed(line string) func(string, string) string {
	return func(string, string) string { return line }
}

// linkedCheckout gives dir the git data of a linked worktree of a fresh common dir, and answers that common dir.
func linkedCheckout(t *testing.T, dir string) string {
	t.Helper()
	common := t.TempDir()
	admin := filepath.Join(common, "worktrees", "wt")
	for _, sub := range []string{filepath.Join(common, "objects"), filepath.Join(common, "refs"), filepath.Join(common, "logs"), admin} {
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatalf("create %s: %v", sub, err)
		}
	}
	writeTestFile(t, filepath.Join(admin, "commondir"), "../..\n")
	writeTestFile(t, filepath.Join(dir, ".git"), "gitdir: "+admin+"\n")
	return common
}

// writeTestFile writes content to path.
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
