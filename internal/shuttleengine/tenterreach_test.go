//go:build !windows

// tenterreach_test.go covers the check start's refusal of a tent that reaches a tmux socket or lym's guarded state.

package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestTentReach pins that a launch, a replayed line and a code run outside every tent pass a socket check.
// Under a policy granting the user's tmux socket directory, or one socket file in it, the start is refused naming it.
// So is a start under a write grant over the strand identity or broker run directory.
// So is one that can write either store's refs, the git shim root or the host git policies' root.
// Those refusals name the shipped agent policy and its approval.
// A launch or replay in the prime is refused, naming the switch, also when tenter refuses the check start.
// A launch or resume whose spec keeps it outside tenter starts in the prime with no check start,
// and its run is recorded untented.
// In tenting state n/a, on a kernel that cannot enforce tenter's grants, every start goes on outside tenter:
// no check start or socket check runs, and neither the prime nor a grant refuses it.
// The same starts without such a grant go on, and a code run resolved inside a tent makes no socket check.
func TestTentReach(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		tenter  = "/opt/bin/lym"
		launch  = "launch"
		revival = "revival"
		codeRun = "code run"
		// The checkouts a start's worktree holds; none holds no git data.
		linked = "linked"
		prime  = "prime"
		// linkedBolt gives the start's hub a Bolt checkout linked to the records store, and its worktree no git data.
		linkedBolt = "linked Bolt"
		// noNamespaces is tenter's not-enforced line without its namespaces layer.
		noNamespaces = "namespaces (user namespaces are restricted)"
	)
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		t.Fatalf("UserStateDir() error = %v", err)
	}
	identityDir := filepath.Join(userStateDir, lymdirs.ReedIdentityDirName)
	brokerDir := filepath.Join(userStateDir, lymdirs.BrokerRunDirName)
	shimRoot := filepath.Join(userStateDir, lymdirs.GitShimDirName)
	hostGitRoot := filepath.Join(userStateDir, lymdirs.TenterGitDirName)
	// The keys below and the state directories stand for the paths the fake policy grants or the refusal names.
	const (
		grantedTmuxDir   = "tmux directory"
		grantedSocket    = "socket"
		codeStoreRefs    = "code store refs"
		recordsStoreRefs = "records store refs"
		primeGitDir      = "prime git dir"
	)
	outdatedPolicy := []string{"internal/tenting/agentpolicy/grants.yaml", "the grants.yaml tenter finds from the start's worktree", "lym tenter approve"}
	outdatedHubPolicy := []string{"internal/tenting/agentpolicy/grants.yaml", "the hub's _tenter/grants.yaml", "lym tenter approve"}
	primeWayForward := []string{"code store's common dir", "host shell", "shuttle.tenting off"}
	notApproved := errors.Join(tenting.ErrRefused, errors.New("tenter: config directory not approved"))
	tests := []struct {
		name  string
		start string
		// checkout is the git data the start's worktree holds: linked, prime or empty for none.
		checkout string
		// grants names what the policy lets the start reach or write; empty grants nothing lym guards.
		grants string
		// notEnforced is the check's not-enforced line; empty enforces every layer.
		notEnforced string
		// checkErr is what the check start fails with; nil lets it go on.
		checkErr error
		inside   bool
		// notApplicable runs the start on a kernel that cannot enforce tenter's grants.
		notApplicable bool
		// outside launches a spec that keeps the session outside tenter.
		outside bool
		// resume makes the launch resume a recorded session.
		resume bool
		// wantRefused names the path the refusal names; empty wants the start to go on.
		wantRefused string
		// wantTexts are further parts of the refusal's text.
		wantTexts []string
	}{
		{name: "ALaunchThatCanWriteTheCodeStoresRefsIsRefused", start: launch, checkout: linked, grants: codeStoreRefs, wantRefused: codeStoreRefs, wantTexts: outdatedPolicy},
		{name: "AReplayThatCanWriteTheGitShimRootIsRefused", start: revival, grants: shimRoot, wantRefused: shimRoot, wantTexts: outdatedPolicy},
		{name: "ACodeRunThatCanWriteTheHostGitPoliciesIsRefused", start: codeRun, grants: hostGitRoot, wantRefused: hostGitRoot, wantTexts: outdatedPolicy},
		{name: "ACodeRunThatCanWriteTheRecordsStoresRefsIsRefused", start: codeRun, checkout: linkedBolt, grants: recordsStoreRefs, wantRefused: recordsStoreRefs, wantTexts: outdatedHubPolicy},
		{name: "ALaunchThatCanWriteTheCodeStoresRefsInStateNotApplicableStarts", start: launch, checkout: linked, grants: codeStoreRefs, notApplicable: true},
		{name: "ALaunchUnderAWriteGrantOverTheIdentityDirectoryInStateNotApplicableStarts", start: launch, grants: identityDir, notApplicable: true},
		{name: "ALaunchInThePrimeIsRefused", start: launch, checkout: prime, wantRefused: primeGitDir, wantTexts: primeWayForward},
		{name: "ALaunchKeptOutsideTenterInThePrimeStartsUntented", start: launch, checkout: prime, outside: true},
		{name: "AResumeKeptOutsideTenterInThePrimeStartsUntented", start: launch, checkout: prime, outside: true, resume: true},
		{name: "ALaunchInThePrimeThatTenterRefusesNamesThePrime", start: launch, checkout: prime, checkErr: notApproved, wantRefused: primeGitDir, wantTexts: primeWayForward},
		{name: "AReplayInThePrimeWithoutNamespacesIsRefused", start: revival, checkout: prime, notEnforced: noNamespaces, wantRefused: primeGitDir, wantTexts: primeWayForward},
		{name: "AReplayInThePrimeInStateNotApplicableStarts", start: revival, checkout: prime, notApplicable: true},
		{name: "ACodeRunThatCanWriteTheHostGitPoliciesInStateNotApplicableStarts", start: codeRun, grants: hostGitRoot, notApplicable: true},
		{name: "ACodeRunInThePrimeStarts", start: codeRun, checkout: prime},
		{name: "ALaunchInALinkedWorktreeStarts", start: launch, checkout: linked},
		{name: "ALaunchUnderAGrantOnTheTmuxDirectoryIsRefused", start: launch, grants: grantedTmuxDir, wantRefused: grantedTmuxDir},
		{name: "AReplayUnderAGrantOnTheTmuxDirectoryIsRefused", start: revival, grants: grantedTmuxDir, wantRefused: grantedTmuxDir},
		{name: "ACodeRunUnderAGrantOnTheTmuxDirectoryIsRefused", start: codeRun, grants: grantedTmuxDir, wantRefused: grantedTmuxDir},
		{name: "ALaunchWithoutTheGrantStarts", start: launch},
		{name: "AReplayWithoutTheGrantStarts", start: revival},
		{name: "ACodeRunWithoutTheGrantStarts", start: codeRun},
		{name: "AReplayUnderAWriteGrantOverTheIdentityDirectoryIsRefused", start: revival, grants: identityDir, wantRefused: identityDir},
		{name: "ALaunchUnderAGrantOnOneSocketFileIsRefused", start: launch, grants: grantedSocket, wantRefused: grantedSocket},
		{name: "ACodeRunInsideATentMakesNoCanary", start: codeRun, grants: grantedTmuxDir, inside: true},
		{name: "ALaunchUnderAWriteGrantOverTheIdentityDirectoryIsRefused", start: launch, grants: identityDir, wantRefused: identityDir},
		{name: "ALaunchUnderAWriteGrantOverTheBrokerRunDirectoryIsRefused", start: launch, grants: brokerDir, wantRefused: brokerDir},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// The test's TMUX_TMPDIR holds the user's socket directory, beside the one under /tmp.
			tmuxDir := filepath.Join(t.TempDir(), "tmux-"+strconv.Itoa(os.Getuid()))
			otherTmuxDir := filepath.Join(t.TempDir(), "tmux-"+strconv.Itoa(os.Getuid()))
			if err := os.Mkdir(tmuxDir, 0o700); err != nil {
				t.Fatalf("create %s: %v", tmuxDir, err)
			}
			// A plain file stands for the socket of a tmux server of the user's; the fake probe never connects.
			socket := filepath.Join(tmuxDir, "default")
			if err := os.WriteFile(socket, nil, 0o600); err != nil {
				t.Fatalf("write %s: %v", socket, err)
			}
			names := map[string]string{grantedTmuxDir: tmuxDir, grantedSocket: socket}
			named := func(key string) string {
				if path, ok := names[key]; ok {
					return path
				}
				return key
			}
			// A write grant stands for a path the check probes; the tmux keys stand for what the socket check reaches.
			written := func(key string) string {
				if key == grantedTmuxDir || key == grantedSocket {
					return key
				}
				return named(key)
			}
			// checkoutIn gives the start's worktree the git data the row names.
			checkoutIn := func(worktree string) {
				switch tt.checkout {
				case linked:
					names[codeStoreRefs] = filepath.Join(linkedCheckout(t, worktree), "refs")
				case prime:
					names[primeGitDir] = primeCheckout(t, worktree)
				}
			}
			var probed *tenting.SocketProbe
			seams := tenterSeams{
				find:      func() string { return tenter },
				lymBinary: func() string { return fixtureLymBinary },
				tmuxSockets: func(string) ([]string, string) {
					return []string{tmuxDir, otherTmuxDir}, ""
				},
				inside: func() bool { return tt.inside },
				kernel: func() bool { return !tt.notApplicable },
				check: func(_ tenting.Confinement, _ string, guarded, _ []string) (tenting.Check, error) {
					if tt.notApplicable || tt.outside {
						t.Errorf("%s start in tenting state n/a or kept outside tenter made a check start; want none", tt.start)
					}
					report := tenting.Check{NotEnforced: tt.notEnforced}
					if granted := written(tt.grants); slices.Contains(guarded, granted) {
						report.Writable = []string{granted}
					}
					return report, tt.checkErr
				},
				reach: func(_ tenting.Confinement, _ string, probe tenting.SocketProbe) ([]string, error) {
					probed = &probe
					var reached []string
					if tt.grants == grantedTmuxDir && slices.Contains(probe.Canaries, tmuxDir) {
						reached = append(reached, tmuxDir)
					}
					for _, dir := range probe.Listed {
						entries, _ := os.ReadDir(dir)
						for _, entry := range entries {
							if path := filepath.Join(dir, entry.Name()); tt.grants == grantedSocket && path == socket {
								reached = append(reached, path)
							}
						}
					}
					return reached, nil
				},
			}
			root := t.TempDir()
			boltDir := ""
			if tt.checkout == linkedBolt {
				boltDir = t.TempDir()
				names[recordsStoreRefs] = filepath.Join(linkedCheckout(t, boltDir), "refs")
			}

			var err error
			var run *Run
			switch tt.start {
			case launch:
				tentingCfg := fastConfig
				tentingCfg.Tenting = TentingSwitchOn
				reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
				engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "launch-cmd", ResumeCmd: "resume-cmd", SessionID: "s1"}}
				var runnerEngine Engine = engine
				spec := Spec{Prompt: "x", Role: "writer", OutputFiles: []string{"out.md"}, OutsideTenter: tt.outside}
				if tt.resume {
					runnerEngine = &resumeFakeEngine{fakeEngine: engine}
					spec.ResumeSessionID = "11111111-2222-3333-4444-555555555555"
				}
				fx := newFixture(t, reed, runnerEngine, withConfig(tentingCfg), withTenter(tenter))
				fx.Runner.tenter = seams
				checkoutIn(fx.Worktree)
				readyStart(reed, engine)
				run, err = fx.Runner.Start(spec)
			case revival:
				checkoutIn(root)
				_, _, _, err = reviveLine(shell.Posix(), Config{Tenting: TentingSwitchOn}, root, root, root, "claude --resume s1", nil, nil, nil, seams)
			case codeRun:
				checkoutIn(root)
				_, err = codeRunConfinement(Config{Tenting: TentingSwitchOn, BoltDir: boltDir}, root, root, nil, nil, seams)
			}

			if tt.wantRefused != "" {
				if err == nil || !strings.Contains(err.Error(), named(tt.wantRefused)) || !strings.Contains(err.Error(), "way forward") {
					t.Fatalf("%s start error = %v; want a refusal naming %s and its way forward", tt.start, err, named(tt.wantRefused))
				}
				for _, text := range tt.wantTexts {
					if !strings.Contains(err.Error(), text) {
						t.Errorf("%s start error = %v; want it to hold %q", tt.start, err, text)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("%s start error = %v; want it to go on", tt.start, err)
			}
			if tt.outside && (run.state.Tented || !run.state.OutsideTenter) {
				t.Errorf("%s start's run record Tented = %v, OutsideTenter = %v; want false and true", tt.start, run.state.Tented, run.state.OutsideTenter)
			}
			if tt.inside || tt.notApplicable || tt.outside {
				if probed != nil {
					t.Errorf("%s start inside a tent, in tenting state n/a or kept outside tenter made the socket check %+v; want none", tt.start, *probed)
				}
				return
			}
			if probed == nil || !slices.Contains(probed.Canaries, tmuxDir) || !slices.Contains(probed.Listed, tmuxDir) {
				t.Fatalf("%s start's socket check = %+v; want a canary in and a listing of %s", tt.start, probed, tmuxDir)
			}
			for _, dir := range []string{tmuxDir, otherTmuxDir, identityDir, brokerDir} {
				if !slices.Contains(probed.Bind, dir) {
					t.Errorf("%s start's socket check binds in %q; want %s among them", tt.start, probed.Bind, dir)
				}
			}
		})
	}
}

// primeCheckout gives dir the git data of a prime checkout, whose git dir is the common dir, and answers that git dir.
func primeCheckout(t *testing.T, dir string) string {
	t.Helper()
	gitDir := filepath.Join(dir, ".git")
	if err := os.Mkdir(gitDir, 0o755); err != nil {
		t.Fatalf("create %s: %v", gitDir, err)
	}
	return gitDir
}
