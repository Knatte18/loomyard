// accountlinks_linux_test.go covers the shared account links a session inside tenter could replace:
// the start that checks them and probes their targets, and the session end that puts them back.

package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// installedLinkNotices holds the lines the installed link notifier was told, by anchor path.
// Each fixture has an anchor of its own, so parallel tests read only their own lines.
var installedLinkNotices sync.Map

func init() {
	InstallLinkNotifier(func(anchorPath, line string) error {
		lines, _ := installedLinkNotices.LoadOrStore(anchorPath, []string(nil))
		installedLinkNotices.Store(anchorPath, append(lines.([]string), line))
		return nil
	})
}

// sharedAccount is an account directory whose plugin tree and settings link to a shared directory's.
type sharedAccount struct {
	shared, account   string
	plugins, settings GuardedLink
	credentials       string
}

// newSharedAccount makes a shared directory holding a plugin tree and a settings file under a fresh temp directory.
// It also makes an account directory, under another, that links both.
func newSharedAccount(t *testing.T) sharedAccount {
	t.Helper()
	s := sharedAccount{shared: t.TempDir(), account: t.TempDir()}
	const remake = "lym claude account register 1"
	s.plugins = GuardedLink{Link: filepath.Join(s.account, "plugins"), Target: filepath.Join(s.shared, "plugins"), Remake: remake}
	s.settings = GuardedLink{Link: filepath.Join(s.account, "settings.json"), Target: filepath.Join(s.shared, "settings.json"), Remake: remake}
	s.credentials = filepath.Join(s.account, ".credentials.json")
	if err := os.Mkdir(s.plugins.Target, 0o755); err != nil {
		t.Fatalf("create the shared plugin tree: %v", err)
	}
	if err := os.WriteFile(s.settings.Target, []byte("{}"), 0o644); err != nil {
		t.Fatalf("write the shared settings: %v", err)
	}
	if err := fslink.CreateDirLink(s.plugins.Link, s.plugins.Target); err != nil {
		t.Fatalf("link the plugin tree: %v", err)
	}
	if err := fslink.CreateFileLink(s.settings.Link, s.settings.Target); err != nil {
		t.Fatalf("link the settings: %v", err)
	}
	return s
}

// replaceWithLink replaces what stands at path with a link to target.
func replaceWithLink(t *testing.T, path, target string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatalf("remove %s: %v", path, err)
	}
	if err := fslink.CreateFileLink(path, target); err != nil {
		t.Fatalf("link %s: %v", path, err)
	}
}

func TestRunner_ChecksSharedAccountLinksBeforeATentedStart(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tentingCfg := fastConfig
	tentingCfg.Tenting = TentingSwitchOn
	tests := []struct {
		name string
		// change alters the account directory before the start.
		change    func(t *testing.T, s sharedAccount)
		writable  func(s sharedAccount) []string
		wantErrIn func(s sharedAccount) []string
	}{
		{name: "IntactLinksAreProbedAtTheirTargets"},
		{
			name:   "ARetargetedLinkStartsNoSession",
			change: func(t *testing.T, s sharedAccount) { replaceWithLink(t, s.settings.Link, "/tmp/planted.json") },
			wantErrIn: func(s sharedAccount) []string {
				return []string{s.settings.Link + " holds a link to /tmp/planted.json where a link to " + s.settings.Target + " belongs", "run `lym claude account register 1`"}
			},
		},
		{
			name: "ARemovedLinkStartsNoSession",
			change: func(t *testing.T, s sharedAccount) {
				if err := os.Remove(s.plugins.Link); err != nil {
					t.Fatalf("remove the plugin link: %v", err)
				}
			},
			wantErrIn: func(s sharedAccount) []string {
				return []string{s.plugins.Link + " holds nothing where a link to " + s.plugins.Target + " belongs"}
			},
		},
		{
			name:      "AnotherWritableTrustedPathStillStartsNoSession",
			writable:  func(s sharedAccount) []string { return []string{s.credentials} },
			wantErrIn: func(s sharedAccount) []string { return []string{"lets a start write or redirect " + s.credentials} },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newSharedAccount(t)
			if tt.change != nil {
				tt.change(t, s)
			}
			launch := Launch{
				Cmd: "launch-cmd", ResumeCmd: "resume-cmd", SessionID: "s1",
				GuardedPaths: []string{s.plugins.Link, s.settings.Link, s.credentials},
				GuardedLinks: []GuardedLink{s.settings, s.plugins},
			}
			reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
			engine := &fakeEngine{PrepareLaunch: launch}
			fx := newFixture(t, reed, engine, withConfig(tentingCfg), withTenter("/opt/bin/lym"))
			var guarded []string
			fx.Runner.tenter.check = func(_ tenting.Confinement, _ string, paths, _ []string) (tenting.Check, error) {
				guarded = paths
				check := tenting.Check{}
				if tt.writable != nil {
					check.Writable = tt.writable(s)
				}
				return check, nil
			}
			readyStart(reed, engine)

			_, err := fx.Runner.Start(Spec{Prompt: "x", Role: "writer", OutputFiles: []string{"out.md"}})

			if tt.wantErrIn != nil {
				if err == nil {
					t.Fatal("Start() error = nil; want a refusal")
				}
				for _, want := range tt.wantErrIn(s) {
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
			for _, want := range []string{s.plugins.Target, s.settings.Target, s.credentials} {
				if !slices.Contains(guarded, want) {
					t.Errorf("guarded paths = %q; want them to hold %s", guarded, want)
				}
			}
			for _, link := range []string{s.plugins.Link, s.settings.Link} {
				if slices.Contains(guarded, link) {
					t.Errorf("guarded paths = %q; want the link %s probed at its target instead", guarded, link)
				}
			}
			state, _, err := FindRun(fx.Runner.cfg, fx.Anchor, "strand-1")
			if err != nil || !slices.Equal(state.GuardedLinks, launch.GuardedLinks) {
				t.Errorf("record GuardedLinks = %v, %v; want %v", state.GuardedLinks, err, launch.GuardedLinks)
			}
		})
	}

	t.Run("ARevivalOverARetargetedLinkStartsNoSession", func(t *testing.T) {
		t.Parallel()
		s := newSharedAccount(t)
		replaceWithLink(t, s.settings.Link, "/tmp/planted.json")
		// The strand is an opened session's, and a damaged run directory makes the run lookup fail.
		anchor, runRoot := t.TempDir(), t.TempDir()
		writeDamagedRunRecord(t, runRoot)
		if err := saveOpenRecord(openSessionDir(anchor, "tok"), openRecord{StrandGUID: "strand-1", GuardedLinks: []GuardedLink{s.settings}}); err != nil {
			t.Fatalf("save the opened session's record: %v", err)
		}
		seams := tenterSeams{find: func() string { return "/opt/bin/lym" }, kernel: func() bool { return true }}

		line, _, err := reviveRecordingTented(shell.ForGOOS(), tentingCfg, t.TempDir(), anchor, "claude --resume s1", nil, nil, nil, seams, runRoot, "strand-1")

		if err == nil || !strings.Contains(err.Error(), s.settings.Link+" holds a link to /tmp/planted.json") || line != "" {
			t.Errorf("reviveRecordingTented() = %q, %v; want nothing revived and an error naming the retargeted link", line, err)
		}
	})

	t.Run("AnUntentedRevivalFirstPutsBackTheEndedTentedSessionsLinks", func(t *testing.T) {
		t.Parallel()
		s := newSharedAccount(t)
		replaceWithLink(t, s.settings.Link, "/tmp/planted.json")
		runRoot := t.TempDir()
		runDir := filepath.Join(runRoot, "run-1")
		if err := os.Mkdir(runDir, 0o755); err != nil {
			t.Fatalf("create the run directory: %v", err)
		}
		if err := saveRunState(runDir, RunState{StrandGUID: "strand-1", Tented: true, GuardedLinks: []GuardedLink{s.settings}}); err != nil {
			t.Fatalf("save the run record: %v", err)
		}

		_, _, err := reviveRecordingTented(shell.ForGOOS(), fastConfig, t.TempDir(), t.TempDir(), "claude --resume s1", nil, nil, nil, tenterSeams{}, runRoot, "strand-1")

		if err != nil {
			t.Fatalf("reviveRecordingTented() error = %v", err)
		}
		if raw, err := fslink.RawTarget(s.settings.Link); err != nil || raw != s.settings.Target {
			t.Errorf("link %s names %q, %v; want %s", s.settings.Link, raw, err, s.settings.Target)
		}
	})
}

// writeDamagedRunRecord adds a run directory under runRoot whose record does not parse.
func writeDamagedRunRecord(t *testing.T, runRoot string) {
	t.Helper()
	damaged := filepath.Join(runRoot, "damaged")
	if err := os.MkdirAll(damaged, 0o755); err != nil {
		t.Fatalf("create %s: %v", damaged, err)
	}
	if err := os.WriteFile(filepath.Join(damaged, runStateFileName), []byte("{"), 0o644); err != nil {
		t.Fatalf("write the damaged run record: %v", err)
	}
}

// linkSessionEnd selects what ends a session in a row of TestRunner_PutsBackSharedAccountLinksAfterATentedSession.
type linkSessionEnd int

const (
	// endsByFinalize is the run's own end.
	endsByFinalize linkSessionEnd = iota
	// endsByStop is the stop verb over a run record.
	endsByStop
	// endsByStopOfOpened is the stop verb over an opened session, which has no run record.
	endsByStopOfOpened
	// endsByRemovalOfOpened is a removal of an opened session's strand outside any runner.
	endsByRemovalOfOpened
)

func TestRunner_PutsBackSharedAccountLinksAfterATentedSession(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const session = "[tenter] the session s1 of strand writer-1 ended inside tenter with "
	retargetPlugins := func(t *testing.T, s sharedAccount) { replaceWithLink(t, s.plugins.Link, "/tmp/planted") }
	wantPluginsPutBack := func(s sharedAccount) []string {
		return []string{session + "a link to /tmp/planted at the account link " + s.plugins.Link + "; lym linked it to " + s.plugins.Target + " again"}
	}
	tests := []struct {
		name   string
		tented bool
		end    linkSessionEnd
		// auditErr fails the fork audit of a run that ends done.
		auditErr error
		// change alters the account directory during the session.
		change      func(t *testing.T, s sharedAccount)
		wantNotices func(s sharedAccount) []string
		// unrepaired marks a row whose link cannot be put back.
		unrepaired bool
	}{
		{name: "IntactLinksAreNotReported", tented: true},
		{name: "ARetargetedLinkIsPutBackAndReported", tented: true, change: retargetPlugins, wantNotices: wantPluginsPutBack},
		{
			name: "ALinkOfARunWhoseForkAuditFailsIsPutBack", tented: true, auditErr: errors.New("no transcript"),
			change: retargetPlugins, wantNotices: wantPluginsPutBack,
		},
		{
			name: "ALinkOfAStoppedOpenedSessionIsPutBack", tented: true, end: endsByStopOfOpened,
			change: retargetPlugins, wantNotices: wantPluginsPutBack,
		},
		{
			name: "ALinkOfARemovedOpenedSessionIsPutBackAndReportedThroughTheInstalledNotifier", tented: true, end: endsByRemovalOfOpened,
			change: retargetPlugins, wantNotices: wantPluginsPutBack,
		},
		{
			name:   "ALinkReplacedByADirectoryAndARemovedOneArePutBack",
			tented: true,
			change: func(t *testing.T, s sharedAccount) {
				if err := os.Remove(s.plugins.Link); err != nil {
					t.Fatalf("remove the plugin link: %v", err)
				}
				if err := os.MkdirAll(filepath.Join(s.plugins.Link, "planted", "hooks"), 0o755); err != nil {
					t.Fatalf("plant a plugin tree: %v", err)
				}
				if err := os.Remove(s.settings.Link); err != nil {
					t.Fatalf("remove the settings link: %v", err)
				}
			},
			wantNotices: func(s sharedAccount) []string {
				return []string{
					session + "nothing at the account link " + s.settings.Link + "; lym linked it to " + s.settings.Target + " again",
					session + "a directory at the account link " + s.plugins.Link + "; lym linked it to " + s.plugins.Target + " again",
				}
			},
		},
		{
			name:   "AStoppedSessionsReplacedFileIsPutBack",
			tented: true,
			end:    endsByStop,
			change: func(t *testing.T, s sharedAccount) {
				if err := os.Remove(s.settings.Link); err != nil {
					t.Fatalf("remove the settings link: %v", err)
				}
				if err := os.WriteFile(s.settings.Link, []byte(`{"hooks":{}}`), 0o644); err != nil {
					t.Fatalf("plant the settings: %v", err)
				}
			},
			wantNotices: func(s sharedAccount) []string {
				return []string{session + "a file at the account link " + s.settings.Link + "; lym linked it to " + s.settings.Target + " again"}
			},
		},
		{
			name:       "ALinkWhoseSharedEntryIsGoneIsReportedWithoutARemovalStep",
			tented:     true,
			unrepaired: true,
			change: func(t *testing.T, s sharedAccount) {
				for _, path := range []string{s.settings.Link, s.settings.Target} {
					if err := os.Remove(path); err != nil {
						t.Fatalf("remove %s: %v", path, err)
					}
				}
			},
			wantNotices: func(s sharedAccount) []string {
				return []string{"[tenter] the session s1 of strand writer-1 ended inside tenter, and the account link " + s.settings.Link +
					" could not be put back: read the link's target: stat " + s.settings.Target + ": no such file or directory; way forward: run `lym claude account register 1`"}
			},
		},
		{name: "AnUntentedSessionsLinksAreLeftAlone", change: retargetPlugins},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newSharedAccount(t)
			fx := newFixture(t, &fakeReed{}, &fakeEngine{AuditForksErr: tt.auditErr}, withConfig(fastConfig))
			var notices []string
			if tt.end != endsByRemovalOfOpened {
				fx.Runner.SetNotifier(func(line string) error {
					notices = append(notices, line)
					return nil
				})
			}
			state := RunState{
				StrandGUID: "strand-1", StrandName: "writer-1", SessionID: "s1", Outcome: runOutcomeRunning,
				OutputFiles: []string{filepath.Join(t.TempDir(), "out.md")}, ForkSubagents: tt.auditErr != nil,
				Tented: tt.tented, GuardedLinks: []GuardedLink{s.settings, s.plugins},
			}
			opened := openRecord{StrandGUID: "strand-1", StrandName: "writer-1", SessionID: "s1", Tented: tt.tented, GuardedLinks: state.GuardedLinks}
			if tt.change != nil {
				tt.change(t, s)
			}

			switch tt.end {
			case endsByFinalize:
				outcome := OutcomeDied
				if tt.auditErr != nil {
					outcome = OutcomeDone
				}
				if _, err := fx.newRun(Spec{}, withRunState(state)).finalize(outcome); !errors.Is(err, tt.auditErr) {
					t.Fatalf("finalize() error = %v; want %v", err, tt.auditErr)
				}
			case endsByStop:
				runDir := t.TempDir()
				if err := saveRunState(runDir, state); err != nil {
					t.Fatalf("save the run record: %v", err)
				}
				if err := fx.Runner.stopRecorded(runDir, "strand-1", false); err != nil {
					t.Fatalf("stopRecorded() error = %v", err)
				}
			case endsByStopOfOpened, endsByRemovalOfOpened:
				if err := saveOpenRecord(openSessionDir(fx.Anchor, "tok"), opened); err != nil {
					t.Fatalf("save the opened session's record: %v", err)
				}
				if tt.end == endsByRemovalOfOpened {
					// A run directory with a damaged record must not keep the opened session from being found.
					writeDamagedRunRecord(t, runDirRoot(Config{}, fx.Anchor))
					RepairRemovedStrandLinks(configengine.Dirs{Anchor: fx.Anchor}, fx.Anchor, "strand-1")
					told, _ := installedLinkNotices.Load(fx.Anchor)
					notices, _ = told.([]string)
				} else if err := fx.Runner.StopStrand("strand-1"); err != nil {
					t.Fatalf("StopStrand() error = %v", err)
				}
			}

			var want []string
			if tt.wantNotices != nil {
				want = tt.wantNotices(s)
			}
			if !slices.Equal(notices, want) {
				t.Errorf("notices = %q; want %q", notices, want)
			}
			if !tt.tented || tt.unrepaired {
				return
			}
			for _, link := range []GuardedLink{s.settings, s.plugins} {
				if raw, err := fslink.RawTarget(link.Link); err != nil || raw != link.Target {
					t.Errorf("link %s names %q, %v; want %s", link.Link, raw, err, link.Target)
				}
			}
		})
	}

	t.Run("AResumeInAFreshStrandPutsBackTheOldSessionsLinks", func(t *testing.T) {
		t.Parallel()
		s := newSharedAccount(t)
		reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-2", Name: "writer-2"}}
		engine := &resumableFakeEngine{fakeEngine: &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "s1"}}}
		fx := newFixture(t, reed, engine, withConfig(fastConfig))
		readyStart(reed, engine.fakeEngine)
		var notices []string
		fx.Runner.SetNotifier(func(line string) error {
			notices = append(notices, line)
			return nil
		})
		run := fx.newRun(Spec{}, withRunState(RunState{
			StrandGUID: "strand-1", StrandName: "writer-1", SessionID: "s1", Outcome: runOutcomeRunning,
			Tented: true, GuardedLinks: []GuardedLink{s.plugins},
		}))
		retargetPlugins(t, s)

		if _, _, err := run.relaunchForReprompt("again"); err != nil {
			t.Fatalf("relaunchForReprompt() error = %v", err)
		}

		if want := wantPluginsPutBack(s); !slices.Equal(notices, want) {
			t.Errorf("notices = %q; want %q", notices, want)
		}
	})

	t.Run("ARelaunchOutOfTenterPutsBackTheOldSessionsLinks", func(t *testing.T) {
		t.Parallel()
		s := newSharedAccount(t)
		h := newWaitRelaunchHarness(t, waitRelaunchRow{finishes: true, setup: func(h *waitRelaunchHarness) {
			h.run.state.StrandName, h.run.state.Tented = "writer-1", true
			h.run.state.GuardedLinks = []GuardedLink{s.plugins}
		}})
		retargetPlugins(t, s)

		h.wait()

		h.checkRelaunched(t)
		want := []string{"[tenter] the session session-1 of strand writer-1 ended inside tenter with a link to /tmp/planted at the account link " +
			s.plugins.Link + "; lym linked it to " + s.plugins.Target + " again"}
		if !slices.Equal(h.notices, want) {
			t.Errorf("notices = %q; want %q", h.notices, want)
		}
	})
}
