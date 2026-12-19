// cli_integration_test.go drives the reed CLI's lifecycle against real fixture hubs and a real tmux server.
// It covers booting, adding, listing, attaching, removing and tearing down.
// It also covers the refusals an operator meets on the way.

package reedcli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// TestCLILifecycle_RealTmux runs the reed CLI from a cold hub to teardown.
// Its scenarios are:
//   - the refusals of a cold hub, a persisted or unreadable state file, a self-healing add, follow and --unless-name;
//   - strand names, parents, the hub-wide list with its title drift, resume, and removal by name and recursively;
//   - attach and add on a worktree never brought up, including the --if-absent reopen and an unreadable state file;
//   - the prune of tmux's debug logs at boot;
//   - attach on a live session, inside a harness pane and under an invalid config;
//   - the status bar, and the Selvage pane keeping the session alive across adds, removes and killed panes;
//   - the reap of a foreign pane, the idempotent --if-absent add, the pane's told anchor and a detached self-remove;
//   - the refusal of a worktree name tmux would rewrite;
//   - remove and down reaping every process, and down sparing a sibling worktree.
//
// Every scenario takes a hub and tmux server of its own, so they run in parallel.
func TestCLILifecycle_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	scenarios := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"ColdHubRefusesUntilAddBootsTheSession", testColdHubRefusesUntilAddBootsTheSession},
		{"ColdAttachAndAddBootTheSubstrate", testColdAttachAndAddBootTheSubstrate},
		{"BootPrunesDebugLogs", testBootPrunesDebugLogs},
		{"WarmAttachLeavesTheSessionAlone", testWarmAttachLeavesTheSessionAlone},
		{"SelvageKeepsTheSessionAlive", testSelvageKeepsTheSessionAlive},
		{"UpReapsForeignPanesAndAddStaysIdempotent", testUpReapsForeignPanesAndAddStaysIdempotent},
		{"UpRefusesAWorktreeNameTmuxWouldRewrite", testUpRefusesAWorktreeNameTmuxWouldRewrite},
		{"RemoveAndDownReapEveryProcessBeforeReturning", testRemoveAndDownReapEveryProcess},
		{"DownInOneWorktreeLeavesSiblingSessionAlive", testDownLeavesSiblingSessionAlive},
	}
	for _, tt := range scenarios {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t)
		})
	}
	// Its environment probe is a POSIX shell line, so Windows generates no subtest for it.
	if runtime.GOOS != "windows" {
		t.Run("StrandsAreNamedListedAndRemoved", func(t *testing.T) {
			t.Parallel()
			testStrandsAreNamedListedAndRemoved(t)
		})
	}
}

// downOnCleanup registers a best-effort `down` in worktree, so a session a test booted does not outlive it.
func downOnCleanup(t *testing.T, worktree string) {
	t.Helper()
	t.Cleanup(func() {
		var buf bytes.Buffer
		clihelp.ExecuteIn(Command(), worktree, &buf, []string{"down"})
	})
}

// coldAddLaunchCmd returns an OS-appropriate long-running --cmd for the cold-add scenario.
// The command keeps the strand's pane alive long enough for the follow-up `status` to report it live,
// so the scenario does not race a command that exits at once.
func coldAddLaunchCmd() string {
	if runtime.GOOS == "windows" {
		return "pwsh -NoExit -Command Write-Host ready"
	}
	return "sleep 300"
}

// skipWithoutMultiplexer skips the calling test when the configured multiplexer binary is absent.
// It keeps an integration run on a machine without the tool from hard-failing on a scenario that boots a real session.
func skipWithoutMultiplexer(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	cfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: h.Location.AnchorPath()}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, err := exec.LookPath(cfg.Tmux); err != nil {
		t.Skipf("configured multiplexer binary %q not found: %v", cfg.Tmux, err)
	}
	// Registered here, before the calling test's own teardown cleanups, so it runs after them:
	// whichever server the test boots for this hub is killed and its socket file removed.
	tmuxkit.KillOnCleanup(t, cfg.Tmux, reedengine.ServerName(h.Path))
}

// testColdHubRefusesUntilAddBootsTheSession drives the verbs against a hub whose prime worktree starts cold.
// The steps run serially on the one hub, and a later step relies on the earlier ones leaving it cold.
// The refusal steps run first, while no session or state exists.
// The state-file steps persist a state file and remove it again, and the add step then boots a session.
// The --unless-name steps run last, on that session.
func testColdHubRefusesUntilAddBootsTheSession(t *testing.T) {
	h := newRigHub(t)
	skipWithoutMultiplexer(t, h)
	worktree := h.PrimeWorktree()
	downOnCleanup(t, worktree)

	// ResolvesLayoutAndConfig verifies reed config resolution succeeds against the fixture hub.
	if !t.Run("ResolvesLayoutAndConfig", func(t *testing.T) {
		var out bytes.Buffer
		exitCode := clihelp.ExecuteIn(Command(), worktree, &out, []string{"status"})

		if exitCode != 1 {
			t.Errorf("Execute(status) = %d; want 1 (no live tmux session)", exitCode)
		}

		env := envelope.Decode(t, out.String())
		if env.OK {
			t.Errorf("Execute(status) ok = true; want false (no tmux session up)")
		}

		errMsg := env.Error
		if strings.Contains(errMsg, "not initialized") || strings.Contains(errMsg, "not a git repository") {
			t.Errorf("Execute(status) error = %q; want a tmux/session error, not a config-resolution error", errMsg)
		}
	}) {
		return
	}

	// AddIfAbsentNoName_RejectsBeforeSessionCheck verifies that `add --if-absent` without --name is rejected.
	// The rejection must come before the session pre-flight.
	// That pre-flight would otherwise self-heal the cold worktree by booting a session.
	// With no session up, the error must name --name, never the "no reed session" message.
	// A rejected call must boot no session.
	if !t.Run("AddIfAbsentNoName_RejectsBeforeSessionCheck", func(t *testing.T) {
		var out bytes.Buffer
		exitCode := clihelp.ExecuteIn(Command(), worktree, &out, []string{"add", "--if-absent", "--cmd", "pwsh -NoExit -Command Write-Host ready"})

		if exitCode != 1 {
			t.Errorf("Execute(add --if-absent, no --name) = %d; want 1", exitCode)
		}

		errMsg := envelope.Decode(t, out.String()).Error
		if !strings.Contains(errMsg, "--name") {
			t.Errorf("Execute(add --if-absent, no --name) error = %q; want it to name the --name requirement", errMsg)
		}
		noSessionMsg := `no reed session; run "lym reed up"`
		if errMsg == noSessionMsg {
			t.Errorf("Execute(add --if-absent, no --name) error = %q; want the --name rejection to precede the session check, not the no-session message", errMsg)
		}

		// Status still refuses, so the rejection fired before the self-heal pre-flight and booted no session.
		out.Reset()
		if code := clihelp.ExecuteIn(Command(), worktree, &out, []string{"status"}); code != 1 {
			t.Errorf("Execute(status) after the rejected add = %d; want 1 (the --name rejection must precede the session pre-flight, booting nothing), output: %s", code, out.String())
		}
	}) {
		return
	}

	// RemoveNotUp_FriendlyError verifies that running `remove` before `up` surfaces the friendly "no reed session" error.
	if !t.Run("RemoveNotUp_FriendlyError", func(t *testing.T) {
		var out bytes.Buffer
		exitCode := clihelp.ExecuteIn(Command(), worktree, &out, []string{"remove", "does-not-exist"})

		if exitCode != 1 {
			t.Errorf("Execute(remove) before up = %d; want 1 (no live tmux session)", exitCode)
		}

		wantErr := `no reed session; run "lym reed up"`
		if errMsg := envelope.Decode(t, out.String()).Error; errMsg != wantErr {
			t.Errorf("Execute(remove) before up error = %q; want %q", errMsg, wantErr)
		}
	}) {
		return
	}

	// StatusNotUp_EnrichedResumeHint verifies that `status` before `up`, with persisted strands, names `lym reed resume`.
	// It removes the state file it persists, so the next step finds the worktree cold again.
	if !t.Run("StatusNotUp_EnrichedResumeHint", func(t *testing.T) {
		stateDir := filepath.Join(h.Location.WorktreePath(), ".lym")
		st := &reedengine.ReedState{
			Socket:  "test-socket",
			Session: "test-session",
			Strands: []reedengine.Strand{
				{GUID: "strand-one", Name: "one", Worktree: h.Location.WorktreePath(), Cmd: "true"},
				{GUID: "strand-two", Name: "two", Worktree: h.Location.WorktreePath(), Cmd: "true"},
			},
		}
		if err := reedengine.SaveState(stateDir, st); err != nil {
			t.Fatalf("SaveState: %v", err)
		}
		t.Cleanup(func() {
			if err := os.Remove(filepath.Join(stateDir, "reed.json")); err != nil {
				t.Errorf("remove the persisted state: %v", err)
			}
		})

		var out bytes.Buffer
		exitCode := clihelp.ExecuteIn(Command(), worktree, &out, []string{"status"})

		if exitCode != 1 {
			t.Errorf("Execute(status) before up = %d; want 1 (no live tmux session)", exitCode)
		}

		wantErr := `no reed session (2 strands persisted); run "lym reed resume" to rebuild, or "lym reed up" for a bare substrate`
		if errMsg := envelope.Decode(t, out.String()).Error; errMsg != wantErr {
			t.Errorf("Execute(status) before up error = %q; want %q", errMsg, wantErr)
		}
	}) {
		return
	}

	// StatusUnreadableState_SaysItCouldNotBeRead pins the readable/unreadable split at the call site.
	// It checks that requireSessionLocked passes the real load outcome to noSessionMessage, not a constant.
	// An unreadable file must not be reported as an empty worktree:
	// that sends the operator to `up`, which fails again with the corrupt-file error.
	// An absent file must still get the plain "run lym reed up" text;
	// a brand-new worktree is readable and empty, not unreadable.
	// It boots no session, and it leaves the worktree without a state file, as it found it.
	if !t.Run("StatusUnreadableState_SaysItCouldNotBeRead", func(t *testing.T) {
		statePath := filepath.Join(h.Location.WorktreePath(), ".lym", "reed.json")
		writeTruncatedState(t, statePath)

		var out bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), worktree, &out, []string{"status"}); code == 0 {
			t.Fatalf("status with an unreadable reed.json = 0; want a failure, output: %s", out.String())
		}
		unreadable := envelopeError(t, out.Bytes())
		if !strings.Contains(unreadable, "could not be read") || strings.Contains(unreadable, `no reed session; run "lym reed up"`) {
			t.Errorf("status error with an unreadable reed.json = %s; want it to say reed could not read the state, not that the worktree is empty", unreadable)
		}

		if err := os.Remove(statePath); err != nil {
			t.Fatalf("remove %s: %v", statePath, err)
		}
		out.Reset()
		if code := clihelp.ExecuteIn(Command(), worktree, &out, []string{"status"}); code == 0 {
			t.Fatalf("status with no reed.json = 0; want a failure, output: %s", out.String())
		}
		absent := envelopeError(t, out.Bytes())
		if !strings.Contains(absent, `no reed session; run "lym reed up"`) || strings.Contains(absent, "could not be read") {
			t.Errorf("status error with no reed.json at all = %s; want the plain up text — an ABSENT file is readable-and-empty, not unreadable", absent)
		}
	}) {
		return
	}

	// AddNotUp_SelfHealsAndSucceeds verifies that `add` before `up` boots the session itself and succeeds.
	// The add exits zero with the ordinary guid-and-name envelope.
	// The `status` verb still refuses on a cold worktree, then succeeds against the session add deposited.
	// That status names this worktree's own socket and session and lists the new strand as live.
	// The session also holds the Selvage pane the boot splits.
	if !t.Run("AddNotUp_SelfHealsAndSucceeds", func(t *testing.T) {
		const strandName = "cold-add"
		var out bytes.Buffer
		exitCode := clihelp.ExecuteIn(Command(), worktree, &out, []string{"add", "--name", strandName, "--cmd", coldAddLaunchCmd()})

		if exitCode != 0 {
			t.Fatalf("Execute(add) before up = %d; want 0 (add self-heals a cold worktree), output: %s", exitCode, out.String())
		}
		env := envelope.RequireOK(t, out.String())
		guid, _ := env.Raw["guid"].(string)
		if guid == "" {
			t.Errorf("Execute(add) before up envelope = %s; want a non-empty guid", out.String())
		}
		if name, _ := env.Raw["name"].(string); name != "tst:"+strandName {
			t.Errorf("Execute(add) before up name = %q; want %q", name, "tst:"+strandName)
		}

		out.Reset()
		if code := clihelp.ExecuteIn(Command(), worktree, &out, []string{"status"}); code != 0 {
			t.Fatalf("Execute(status) after a cold add = %d; want 0 (the session add booted must now exist), output: %s", code, out.String())
		}
		status := envelope.Decode(t, out.String())
		if session, _ := status.Raw["session"].(string); session != reedengine.SessionName(worktree) {
			t.Errorf("Execute(status) after a cold add session = %q; want %q (this worktree's own session)", session, reedengine.SessionName(worktree))
		}
		if socket, _ := status.Raw["socket"].(string); socket != reedengine.ServerName(h.Path) {
			t.Errorf("Execute(status) after a cold add socket = %q; want %q (this hub's own socket)", socket, reedengine.ServerName(h.Path))
		}

		strands, _ := status.Raw["strands"].([]any)
		found := false
		for _, s := range strands {
			strand, _ := s.(map[string]any)
			if strand["guid"] != guid {
				continue
			}
			found = true
			if live, _ := strand["live"].(bool); !live {
				t.Errorf("Execute(status) strand %s live = false; want true (the cold add launched it into the session it booted)", guid)
			}
		}
		if !found {
			t.Errorf("Execute(status) strands = %v; want the cold add's strand %s listed", strands, guid)
		}

		// The cold add ran the whole boot body, so the session holds the Selvage pane the boot splits.
		panes := listPaneLines(t, tmuxBinaryPath(t), reedengine.ServerName(h.Path), reedengine.SessionName(worktree))
		if selvage := selvagePaneID(t, worktree); !paneLiveOnSession(panes, selvage) {
			t.Errorf("session panes = %v after a cold add; want the Selvage pane %s live", panes, selvage)
		}

		// The session is up, so the follow verb reaches it when told the socket path, the session and the tmux binary.
		t.Run("FollowVerbReachesTheToldSession", func(t *testing.T) {
			cfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: h.Location.AnchorPath()}, "reed")
			if err != nil {
				t.Fatalf("LoadConfig: %v", err)
			}
			tmuxPath, err := exec.LookPath(cfg.Tmux)
			if err != nil {
				t.Fatalf("resolve the tmux binary %q: %v", cfg.Tmux, err)
			}
			session := reedengine.SessionName(worktree)
			socketOut, err := execkit.Command(tmuxPath, "-L", reedengine.ServerName(h.Path), "display-message", "-p", "-t", "="+session+":", "#{socket_path}").Output()
			if err != nil {
				t.Fatalf("read the server's socket path: %v", err)
			}
			socketPath := strings.TrimSpace(string(socketOut))

			var followOut bytes.Buffer
			if code := clihelp.ExecuteIn(Command(), worktree, &followOut, []string{"follow", "--socket", socketPath, "--session", session, "--tmux", tmuxPath}); code != 0 || followOut.Len() != 0 {
				t.Errorf("Execute(follow) = %d with output %q; want 0 and no output", code, followOut.String())
			}

			followOut.Reset()
			code := clihelp.ExecuteIn(Command(), worktree, &followOut, []string{"follow", "--socket", socketPath, "--session", "no-such-session", "--tmux", tmuxPath})
			if code != 1 {
				t.Errorf("Execute(follow, unknown session) = %d; want 1", code)
			}
			if errMsg := envelope.Decode(t, followOut.String()).Error; !strings.Contains(errMsg, "no-such-session") {
				t.Errorf("Execute(follow, unknown session) error = %q; want it to name the session", errMsg)
			}
		})
	}) {
		return
	}

	runUnlessNameSteps(t, h, worktree)
}

// writeTruncatedState leaves a state file at path that cannot be parsed.
// A truncated write is the ordinary way the file becomes unreadable:
// a crash, a kill -9, a full disk, or a power loss partway through a save.
func writeTruncatedState(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(`{"socket":"lym-x","strands":[{"gu`), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// unlessRun runs one reed verb in worktree and returns its exit code and decoded envelope.
func unlessRun(t *testing.T, worktree string, args ...string) (int, map[string]any) {
	t.Helper()
	var out bytes.Buffer
	code := clihelp.ExecuteIn(Command(), worktree, &out, args)
	var env map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &env); err != nil {
		t.Fatalf("lym reed %v output is not valid JSON: %v; got: %q", args, err, out.String())
	}
	return code, env
}

// unlessStatus runs `lym reed status` in worktree and returns the guid of every strand it lists.
// It also returns the envelope's session and the pane id of the strand named paneOf.
func unlessStatus(t *testing.T, worktree, paneOf string) (guids []string, session, pane string) {
	t.Helper()
	code, env := unlessRun(t, worktree, "status")
	if code != 0 {
		t.Fatalf("lym reed status = %d, envelope: %v", code, env)
	}
	session, _ = env["session"].(string)
	strands, _ := env["strands"].([]any)
	for _, s := range strands {
		strand, _ := s.(map[string]any)
		guid, _ := strand["guid"].(string)
		guids = append(guids, guid)
		if name, _ := strand["name"].(string); name == paneOf {
			pane, _ = strand["paneId"].(string)
		}
	}
	return guids, session, pane
}

// unlessPanes returns the multiplexer's pane listing for the whole session, read on the hub's socket.
// Each line carries the pane's id, height and active flag.
func unlessPanes(t *testing.T, tmux, socket, session string) string {
	t.Helper()
	out, err := execkit.Command(tmux, "-L", socket, "list-panes", "-s", "-t", "="+session, "-F", "#{pane_id} #{pane_height} #{pane_active}").Output()
	if err != nil {
		t.Fatalf("tmux list-panes: %v", err)
	}
	return string(out)
}

// runUnlessNameSteps runs the --unless-name claims in worktree of hub h, whose session is already up.
// The worktree accumulates strands across the steps.
// Without an orch, the add proceeds.
// A live orch makes the add a no-op, and so does a dormant orch whose pane is gone.
// The steps run serially in a fixed order, and each later step relies on the earlier step's session.
// The caller owns the session's teardown and its tmux server's cleanup.
func runUnlessNameSteps(t *testing.T, h *hubforge.Hub, worktree string) {
	t.Helper()
	cfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: h.Location.AnchorPath()}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	socket := reedengine.ServerName(h.Path)

	if !t.Run("NoOrchAddsAsToday", func(t *testing.T) {
		code, env := unlessRun(t, worktree, "add", "--unless-name", "orch", "--if-absent", "--name", "claude", "--cmd", coldAddLaunchCmd())
		if code != 0 {
			t.Fatalf("add --unless-name orch with no orch = %d, envelope: %v", code, env)
		}
		if skipped, _ := env["skipped"].(bool); skipped {
			t.Fatalf("envelope = %v, want an ordinary add", env)
		}
		if name, _ := env["name"].(string); name != hubforge.TestShortname+":claude" {
			t.Errorf("name = %q, want the claude strand", name)
		}
	}) {
		return
	}

	// The orch strand stays behind for the dormant-orch step.
	// The claude strand of the first step keeps that step's session alive once the orch pane is gone.
	var orchName, orchGUID string
	if !t.Run("LiveOrchSkipsAndDisturbsNothing", func(t *testing.T) {
		code, orch := unlessRun(t, worktree, "add", "--name", "orch", "--cmd", coldAddLaunchCmd())
		if code != 0 {
			t.Fatalf("add orch = %d, envelope: %v", code, orch)
		}
		orchGUID, _ = orch["guid"].(string)
		orchName, _ = orch["name"].(string)

		guidsBefore, session, _ := unlessStatus(t, worktree, orchName)
		panesBefore := unlessPanes(t, cfg.Tmux, socket, session)

		code, env := unlessRun(t, worktree, "add", "--unless-name", "orch", "--if-absent", "--name", "claude-live", "--cmd", coldAddLaunchCmd())
		if code != 0 {
			t.Fatalf("add --unless-name orch = %d, envelope: %v", code, env)
		}
		if skipped, _ := env["skipped"].(bool); !skipped {
			t.Fatalf("envelope = %v, want skipped: true", env)
		}
		unless, _ := env["unless"].(map[string]any)
		if guid, _ := unless["guid"].(string); guid != orchGUID {
			t.Errorf("unless.guid = %q, want the orch strand's %q", guid, orchGUID)
		}

		guidsAfter, _, _ := unlessStatus(t, worktree, orchName)
		if strings.Join(guidsAfter, ",") != strings.Join(guidsBefore, ",") {
			t.Errorf("strand list after skip = %v, want unchanged %v", guidsAfter, guidsBefore)
		}
		if panesAfter := unlessPanes(t, cfg.Tmux, socket, session); panesAfter != panesBefore {
			t.Errorf("panes after skip = %q, want unchanged %q (height and active pane included)", panesAfter, panesBefore)
		}
	}) {
		return
	}

	t.Run("DormantOrchSkips", func(t *testing.T) {
		guidsBefore, _, orchPane := unlessStatus(t, worktree, orchName)
		if orchPane == "" {
			t.Fatalf("no pane id for %q in status", orchName)
		}
		if err := execkit.Command(cfg.Tmux, "-L", socket, "kill-pane", "-t", orchPane).Run(); err != nil {
			t.Fatalf("tmux kill-pane: %v", err)
		}

		code, env := unlessRun(t, worktree, "add", "--unless-name", "orch", "--if-absent", "--name", "claude-dormant", "--cmd", coldAddLaunchCmd())
		if code != 0 {
			t.Fatalf("add --unless-name orch with a dormant orch = %d, envelope: %v", code, env)
		}
		if skipped, _ := env["skipped"].(bool); !skipped {
			t.Fatalf("envelope = %v, want skipped: true over a dormant orch", env)
		}
		unless, _ := env["unless"].(map[string]any)
		if guid, _ := unless["guid"].(string); guid != orchGUID {
			t.Errorf("unless.guid = %q, want the dormant orch strand's %q", guid, orchGUID)
		}
		guidsAfter, _, _ := unlessStatus(t, worktree, orchName)
		if strings.Join(guidsAfter, ",") != strings.Join(guidsBefore, ",") {
			t.Errorf("strand list after skip = %v, want unchanged %v", guidsAfter, guidsBefore)
		}
	})
}

// runVerb runs one reed verb in worktree and returns the decoded envelope; it fails the test on a non-zero exit.
func runVerb(t *testing.T, worktree string, args ...string) map[string]any {
	t.Helper()
	out := mustRunReed(t, worktree, args...)
	var env map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out), &env); err != nil {
		t.Fatalf("lym reed %v output is not valid JSON: %v; got: %q", args, err, out)
	}
	return env
}

// statusNames returns every strand name `lym reed status` lists in worktree.
func statusNames(t *testing.T, worktree string) []string {
	t.Helper()
	env := runVerb(t, worktree, "status")
	var names []string
	strands, _ := env["strands"].([]any)
	for _, s := range strands {
		strand, _ := s.(map[string]any)
		name, _ := strand["name"].(string)
		names = append(names, name)
	}
	return names
}

// envProbeCmd returns a --cmd that records "$LYM_STRAND_NAME|$LYM_PARENT" into file, then stays alive.
func envProbeCmd(file string) string {
	return "printf '%s|%s' \"$LYM_STRAND_NAME\" \"$LYM_PARENT\" > '" + file + "'; sleep 300"
}

// waitForProbe polls file until it holds content and returns it.
func waitForProbe(t *testing.T, file string) string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(file); err == nil && len(b) > 0 {
			return string(b)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("strand process never wrote %s", file)
	return ""
}

// listRows returns `lym reed list` run in worktree, keyed by strand name.
func listRows(t *testing.T, worktree string) map[string]map[string]any {
	t.Helper()
	env := runVerb(t, worktree, "list")
	rows := map[string]map[string]any{}
	strands, _ := env["strands"].([]any)
	for _, s := range strands {
		row, _ := s.(map[string]any)
		name, _ := row["name"].(string)
		rows[name] = row
	}
	return rows
}

// testStrandsAreNamedListedAndRemoved runs the naming and listing claims against one hub with one task worktree.
// The steps run serially in a fixed order, because they share the hub and its tmux server.
// The prime strand step adds the prime's worker strand.
// The task step adds the task's two workers, which the listing step then reads from the prime.
// The resume step kills the hub's tmux server and resumes only the task worktree.
func testStrandsAreNamedListedAndRemoved(t *testing.T) {
	h := newRigHub(t)
	skipWithoutMultiplexer(t, h)

	const taskSlug = "naming-task"
	hubforge.AddPair(t, h, taskSlug)
	prime := h.PrimeWorktree()
	task := h.PairCodeWorktree(taskSlug)
	downOnCleanup(t, prime)
	downOnCleanup(t, task)

	cfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: h.Location.AnchorPath()}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	primeName := hubforge.TestShortname + ":worker"
	fullFirst := hubforge.TestShortname + ":" + taskSlug + ":worker"
	fullSecond := hubforge.TestShortname + ":" + taskSlug + ":worker-2"
	// The pair is created from the prime, so its parent is the prime's orch strand.
	parent, err := agentname.Format(hubforge.TestShortname, "", agentname.RoleOrch)
	if err != nil {
		t.Fatalf("agentname.Format: %v", err)
	}
	work := t.TempDir()
	first, second := filepath.Join(work, "first.txt"), filepath.Join(work, "second.txt")

	if !t.Run("PrimeStrandHasShortnameAndRoleAndNoParent", func(t *testing.T) {
		probe := filepath.Join(work, "prime.txt")
		env := runVerb(t, prime, "add", "--role", "worker", "--cmd", envProbeCmd(probe))

		if name, _ := env["name"].(string); name != primeName {
			t.Errorf("prime strand name = %q, want %q", name, primeName)
		}
		if got := waitForProbe(t, probe); got != primeName+"|" {
			t.Errorf("prime strand env = %q, want %q (no LYM_PARENT)", got, primeName+"|")
		}
	}) {
		return
	}

	// TaskStrandsGetTheTaskRoleAndTheParent adds the task's two workers and reads them back through status and the process.
	// The second worker is numbered, and the process of the first sees the full name and the prime's orch as parent.
	if !t.Run("TaskStrandsGetTheTaskRoleAndTheParent", func(t *testing.T) {
		runVerb(t, task, "add", "--role", "worker", "--cmd", envProbeCmd(first))
		runVerb(t, task, "add", "--role", "worker", "--cmd", envProbeCmd(second))

		names := statusNames(t, task)
		if !slices.Contains(names, fullFirst) || !slices.Contains(names, fullSecond) {
			t.Fatalf("status names = %v, want %q and %q", names, fullFirst, fullSecond)
		}
		if got, want := waitForProbe(t, first), fullFirst+"|"+parent; got != want {
			t.Errorf("first strand env = %q, want %q", got, want)
		}
	}) {
		return
	}

	// HubWideDirectoryAndDrift relies on the previous steps' strands:
	// the listing from the prime shows its own strand and the task's first worker.
	if !t.Run("HubWideDirectoryAndDrift", func(t *testing.T) {
		rows := listRows(t, prime)
		for _, name := range []string{primeName, fullFirst} {
			row, ok := rows[name]
			if !ok {
				t.Fatalf("list from the prime has no row %q; got %v", name, rows)
			}
			if live, _ := row["live"].(bool); !live {
				t.Errorf("row %q live = false, want true", name)
			}
			if title, _ := row["title"].(string); title != name {
				t.Errorf("row %q title = %q, want its name", name, title)
			}
			if drift, _ := row["drift"].(bool); drift {
				t.Errorf("row %q drift = true before any retitle", name)
			}
			if paneID, _ := row["pane_id"].(string); paneID == "" {
				t.Errorf("row %q has no pane id", name)
			}
		}
		if wt, _ := rows[fullFirst]["worktree"].(string); wt == "" || wt == rows[primeName]["worktree"] {
			t.Errorf("task row worktree = %q, prime row worktree = %v; want each its own", wt, rows[primeName]["worktree"])
		}

		paneID, _ := rows[fullFirst]["pane_id"].(string)
		if err := execkit.Command(cfg.Tmux, "-L", reedengine.ServerName(h.Path), "select-pane", "-t", paneID, "-T", "hand-set").Run(); err != nil {
			t.Fatalf("tmux select-pane: %v", err)
		}

		rows = listRows(t, prime)
		if drift, _ := rows[fullFirst]["drift"].(bool); !drift {
			t.Errorf("retitled row %q drift = false, want true", fullFirst)
		}
		if title, _ := rows[fullFirst]["title"].(string); title != "hand-set" {
			t.Errorf("retitled row title = %q, want %q", title, "hand-set")
		}
		if drift, _ := rows[primeName]["drift"].(bool); drift {
			t.Errorf("untouched row %q drift = true", primeName)
		}
	}) {
		return
	}

	t.Run("ResumeRemoveAndOwnWindowAnchors", func(t *testing.T) {
		// Kill the server, then resume: the replayed process must see the same name and parent.
		if err := execkit.Command(cfg.Tmux, "-L", reedengine.ServerName(h.Path), "kill-server").Run(); err != nil {
			t.Fatalf("tmux kill-server: %v", err)
		}
		if err := os.Remove(first); err != nil {
			t.Fatalf("remove probe: %v", err)
		}
		runVerb(t, task, "resume")
		if got, want := waitForProbe(t, first), fullFirst+"|"+parent; got != want {
			t.Errorf("resumed strand env = %q, want %q", got, want)
		}

		// A role segment and a full name each remove the right strand.
		runVerb(t, task, "remove", "--name", "worker-2")
		names := statusNames(t, task)
		if slices.Contains(names, fullSecond) || !slices.Contains(names, fullFirst) {
			t.Errorf("names after removing worker-2 = %v, want only %q", names, fullFirst)
		}
		runVerb(t, task, "remove", "--name", fullFirst)
		if names = statusNames(t, task); slices.Contains(names, fullFirst) {
			t.Errorf("names after removing the full name = %v, want %q gone", names, fullFirst)
		}

		// An own-window strand is named like any other.
		runVerb(t, task, "add", "--role", "explorer", "--anchor", "own-window", "--cmd", "sleep 300")
		fullExplorer := hubforge.TestShortname + ":" + taskSlug + ":explorer"
		if names = statusNames(t, task); !slices.Contains(names, fullExplorer) {
			t.Errorf("names after adding the own-window strand = %v, want %q", names, fullExplorer)
		}

		// An add with no --anchor opens its strand in a window of its own, with or without a --parent;
		// removing the parent recursively removes both.
		tmuxOut := func(args ...string) string {
			t.Helper()
			out, err := execkit.Command(cfg.Tmux, append([]string{"-L", reedengine.ServerName(h.Path)}, args...)...).Output()
			if err != nil {
				t.Fatalf("tmux %v: %v", args, err)
			}
			return strings.TrimSpace(string(out))
		}
		selvage := selvagePaneID(t, task)
		parentGUID, _ := runVerb(t, task, "add", "--role", "plain", "--cmd", "sleep 300")["guid"].(string)
		childGUID, _ := runVerb(t, task, "add", "--role", "plain-child", "--parent", parentGUID, "--cmd", "sleep 300")["guid"].(string)
		for _, guid := range []string{parentGUID, childGUID} {
			paneID := paneIDForStrandIn(t, task, guid)
			if own := tmuxOut("display-message", "-p", "-t", paneID, "#{@lym_own}"); own != "1" {
				t.Errorf("strand %s window @lym_own = %q, want 1", guid, own)
			}
		}
		if shellPanes := strings.Fields(tmuxOut("list-panes", "-t", selvage, "-F", "#{pane_id}")); !slices.Equal(shellPanes, []string{selvage}) {
			t.Errorf("shell window panes = %v, want only the Selvage pane %s", shellPanes, selvage)
		}
		runVerb(t, task, "remove", "--recursive", parentGUID)
		if names = statusNames(t, task); slices.Contains(names, hubforge.TestShortname+":"+taskSlug+":plain") || slices.Contains(names, hubforge.TestShortname+":"+taskSlug+":plain-child") {
			t.Errorf("names after the recursive remove = %v, want both default-anchor strands gone", names)
		}
	})
}

// testColdAttachAndAddBootTheSubstrate runs the cold-start claims of `attach` and `add` against one hub.
// Each step runs on its own fresh sibling worktree.
// That worktree is never brought up and carries no state file when the step begins.
// A freshly forged worktree refuses the status verb before anything boots,
// so a step derives the socket and session name from the hub and worktree paths.
// The steps share the hub's one tmux server, so they run serially.
func testColdAttachAndAddBootTheSubstrate(t *testing.T) {
	tmuxPath := tmuxBinaryPath(t)
	lymExe := lymbin.Build(t)

	h := newRigHub(t)
	deferHubRelease(t, h.PrimeWorktree())
	stopHubPushersOnCleanup(t, h.Path)
	socket := reedengine.ServerName(h.Path)
	tmuxkit.KillOnCleanup(t, tmuxPath, socket)

	// coldWorktree clones a fresh sibling worktree for the calling step and registers its teardown.
	coldWorktree := func(t *testing.T, name string) string {
		t.Helper()
		worktree := materializeSibling(t, h, name)
		deferHubRelease(t, worktree)
		downOnCleanup(t, worktree)
		return worktree
	}

	// ColdAttachBootsThenFailsOnTheTerminalHandoverNotOnNoSession pins `attach` on a worktree never brought up:
	// run without a controlling terminal, it must fail with the multiplexer's own terminal error.
	// It must never fail with the no-session JSON envelope.
	// The session must exist on the socket afterwards either way.
	// The distinction between those two failure modes is the assertion.
	// A no-session refusal would mean attach never reached the boot at all.
	// The terminal error is reachable only once the boot has succeeded and the handover tail took over stdio.
	if !t.Run("ColdAttachBootsThenFailsOnTheTerminalHandoverNotOnNoSession", func(t *testing.T) {
		worktree := coldWorktree(t, "cold-attach")

		output := runReedCLINoFatal(t, lymExe, worktree, 30*time.Second, "reed", "attach")

		if strings.Contains(output, "no reed session") {
			t.Fatalf("cold attach output = %q; want no trace of the no-session refusal -- attach must boot before it can ever reach that check", output)
		}
		if !strings.Contains(strings.ToLower(output), "not a terminal") {
			t.Errorf("cold attach output = %q; want the multiplexer's own terminal-handover error, proving the boot succeeded and the handover itself was reached", output)
		}

		session := reedengine.SessionName(worktree)
		if !sessionAlive(tmuxPath, socket, session) {
			t.Errorf("session %s not alive on socket %s after a cold attach; want the boot to have deposited it even though the handover then failed", session, socket)
		}
	}) {
		return
	}

	// ColdAddWithIfAbsentRelaunchesOnlyTheMatchedStrand pins what `add --if-absent` does on a cold worktree.
	// With two strands persisted and the server dead, it boots and relaunches exactly the named strand.
	// That strand gets one pane, not two entries under one name, and the other strand stays unrelaunched.
	// A cold boot never replays the whole persisted table.
	// It kills the hub's tmux server, so it runs after the steps that need a live session of their own.
	if !t.Run("ColdAddWithIfAbsentRelaunchesOnlyTheMatchedStrand", func(t *testing.T) {
		worktree := coldWorktree(t, "cold-ifabsent")

		mustRunReed(t, worktree, "up")
		matchedGUID := addStrandIn(t, worktree, smokeReapLaunchCmd(), "--name", "reopen-me")
		otherGUID := addStrandIn(t, worktree, smokeReapLaunchCmd(), "--name", "leave-me-alone")

		socket, session := socketAndSessionIn(t, worktree)
		if err := execkit.Command(tmuxPath, "-L", socket, "kill-server").Run(); err != nil {
			t.Fatalf("kill-server: %v", err)
		}
		waitServerGone(t, tmuxPath, socket, session)

		relaunchedGUID := addStrandIn(t, worktree, smokeReapLaunchCmd(), "--if-absent", "--name", "reopen-me")
		if relaunchedGUID != matchedGUID {
			t.Fatalf("cold add --if-absent guid = %s; want %s (the relaunched match, same guid, not a second strand)", relaunchedGUID, matchedGUID)
		}

		strands, _ := runVerb(t, worktree, "status")["strands"].([]any)

		matchedCount := 0
		var matchedLive, otherLive bool
		for _, s := range strands {
			strand, _ := s.(map[string]any)
			switch strand["guid"] {
			case matchedGUID:
				matchedCount++
				matchedLive, _ = strand["live"].(bool)
			case otherGUID:
				otherLive, _ = strand["live"].(bool)
			}
		}
		if matchedCount != 1 {
			t.Fatalf("status strands carrying guid %s = %d; want exactly 1 -- up semantics never stack a duplicate entry under a matched name", matchedGUID, matchedCount)
		}
		if !matchedLive {
			t.Errorf("status strand %s live = false after the cold add --if-absent relaunched it; want true", matchedGUID)
		}
		if otherLive {
			t.Errorf("status strand %s live = true; want false -- a cold boot clears every persisted binding, and only the --if-absent match is relaunched, never the other persisted strand", otherGUID)
		}

		panes := listPaneLines(t, tmuxPath, socket, session)
		if len(panes) != 2 {
			t.Fatalf("panes after the cold add --if-absent relaunch = %v; want 2 (the header pane plus the one relaunched strand's pane, never a second pane for the untouched strand)", panes)
		}
	}) {
		return
	}

	// ColdAddOnAnUnreadableStateFileBootsThenFailsWithTheResidueAccepted pins the corrupt-state case.
	// A corrupt `reed.json` boots the session first and then fails with the state loader's corrupt-file diagnosis.
	// The failure leaves a bare session behind.
	// On a worktree never brought up whose .lym/reed.json holds truncated bytes, `add` exits non-zero.
	// The error names the file and the teardown verb.
	// Both the non-zero exit and the surviving session are the assertion.
	// The residue is an accepted cost of matching `up`'s behaviour.
	// A later change to that posture must fail this step loudly instead of passing silently.
	t.Run("ColdAddOnAnUnreadableStateFileBootsThenFailsWithTheResidueAccepted", func(t *testing.T) {
		worktree := coldWorktree(t, "cold-unreadable")
		writeTruncatedState(t, filepath.Join(worktree, ".lym", "reed.json"))

		var out bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), worktree, &out, []string{"add", "--cmd", smokeReapLaunchCmd()}); code == 0 {
			t.Fatalf("cold add with an unreadable reed.json = 0; want a failure, output: %s", out.String())
		}
		unreadable := envelopeError(t, out.Bytes())
		for _, want := range []string{"unreadable", "reed.json", "lym reed down"} {
			if !strings.Contains(unreadable, want) {
				t.Errorf("cold add error = %s; want it to contain %q (the state loader's corrupt-file diagnosis, naming the file and the teardown verb)", unreadable, want)
			}
		}

		// The residue is accepted:
		// add boots the session before loading state, matching `up`, so a corrupt reed.json leaves a bare session behind.
		session := reedengine.SessionName(worktree)
		if !sessionAlive(tmuxPath, socket, session) {
			t.Errorf("session %s not alive on socket %s after a cold add on an unreadable state file; want the boot's residue left behind, matching up's own accepted behaviour", session, socket)
		}
	})
}

// debugLogPrefixes are the prefixes of the three log shapes a boot at LYM_REED_DEBUG=2 leaves in the hub's logs dir.
// At -v and above the spawn invocation is both the client and the server it starts.
// A boot therefore leaves a client log as well as a server log, and at -vv the server also writes a protocol-output log.
var debugLogPrefixes = []string{"tmux-server-", "tmux-client-", "tmux-out-"}

// testBootPrunesDebugLogs arms reed.debug_log through LYM_REED_DEBUG on one boot of one hub's prime worktree.
// Three fake logs of each shape sit in the logs dir before the boot.
// The boot must prune the oldest fake of each shape, keep the other two, and write a fresh log of each shape.
// That bounds every shape across repeated boots, since each boot prunes before it adds one.
// The variable is set on the child lym alone.
func testBootPrunesDebugLogs(t *testing.T) {
	tmuxPath := tmuxBinaryPath(t)
	lymExe := lymbin.Build(t)

	h := newRigHub(t)
	prime := h.PrimeWorktree()
	deferHubRelease(t, prime)
	stopHubPushersOnCleanup(t, h.Path)
	downOnCleanup(t, prime)
	logsDir := fabriclayout.HubLogsDir(h.Location.HubPath)
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatalf("mkdir fake logs dir: %v", err)
	}

	now := time.Now()
	for _, prefix := range debugLogPrefixes {
		writeFakeLog(t, filepath.Join(logsDir, prefix+"fake-oldest.log"), now.Add(-3*time.Hour))
		writeFakeLog(t, filepath.Join(logsDir, prefix+"fake-middle.log"), now.Add(-2*time.Hour))
		writeFakeLog(t, filepath.Join(logsDir, prefix+"fake-newest.log"), now.Add(-1*time.Hour))
	}

	output, exitCode, err := lymbin.RunWithEnv(lymExe, prime, []string{"LYM_REED_DEBUG=2"}, 60*time.Second, "reed", "up")
	// Registered after the boot on purpose, because the test asserts the verbose logs reed's own server spawn writes.
	// A pre-started server never writes them.
	tmuxkit.KillOnCleanup(t, tmuxPath, reedengine.ServerName(h.Path))
	if err != nil || exitCode != 0 {
		t.Fatalf("lym reed up with LYM_REED_DEBUG=2 = %d, err %v; want 0, output: %s", exitCode, err, output)
	}

	for _, prefix := range debugLogPrefixes {
		if _, err := os.Stat(filepath.Join(logsDir, prefix+"fake-oldest.log")); !os.IsNotExist(err) {
			t.Errorf("%sfake-oldest.log survived the boot prune (stat err = %v); want removed", prefix, err)
		}
		for _, kept := range []string{"fake-middle.log", "fake-newest.log"} {
			if _, err := os.Stat(filepath.Join(logsDir, prefix+kept)); err != nil {
				t.Errorf("%s%s missing after the boot prune: %v", prefix, kept, err)
			}
		}
		// The server writes these logs asynchronously after `up` returns, so the test polls until a deadline;
		// a fixed sleep would be either flaky or slow.
		if !waitForFreshLog(logsDir, prefix) {
			t.Errorf("no fresh %s*.log appeared in %s within the deadline", prefix, logsDir)
		}
	}
}

// writeFakeLog writes a stand-in server log at path and sets its modification time to mtime.
func writeFakeLog(t *testing.T, path string, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte("fake"), 0o644); err != nil {
		t.Fatalf("write fake log %s: %v", path, err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatalf("chtimes fake log %s: %v", path, err)
	}
}

// waitForFreshLog polls logsDir until a file with the given prefix that is no fake appears.
// It reports false if none appears before the deadline.
func waitForFreshLog(logsDir, prefix string) bool {
	const timeout = 30 * time.Second
	deadline := time.Now().Add(timeout)
	for {
		entries, err := os.ReadDir(logsDir)
		if err == nil {
			for _, entry := range entries {
				name := entry.Name()
				if !entry.IsDir() && strings.HasPrefix(name, prefix) && !strings.HasPrefix(name, prefix+"fake-") {
					return true
				}
			}
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// writeReedConfigWithOverride writes the reed config of h's prime from the full config template.
// Exactly one key's value is replaced, and the file lands in h's Bolt checkout, the tracked config layer the prime loads.
// A single-key fragment would fail LoadOrTemplate's key-completeness check, so the whole template is written.
func writeReedConfigWithOverride(t *testing.T, h *hubforge.Hub, key, value string) {
	t.Helper()
	lines := strings.Split(reedengine.ConfigTemplate(), "\n")
	replaced := false
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " ")
		if strings.HasPrefix(trimmed, key+":") {
			indent := line[:len(line)-len(trimmed)]
			lines[i] = indent + key + ": " + value
			replaced = true
			break
		}
	}
	if !replaced {
		t.Fatalf("reed config template has no %q key to override", key)
	}

	hubforge.SeedBoltConfig(t, h, map[string]string{"reed": strings.Join(lines, "\n")})
}

// testWarmAttachLeavesTheSessionAlone runs the warm-path and terminal-handover claims of `attach` against one hub.
// Its prime worktree is brought up once with two strands, the last of which prints a marker,
// so each step reuses that live session instead of building its own hub and server.
// The steps run serially in a fixed order:
// each leaves the session up with the strands' state intact for the next step, except the last, which tears it down.
func testWarmAttachLeavesTheSessionAlone(t *testing.T) {
	tmuxPath := tmuxBinaryPath(t)
	lymExe := lymbin.Build(t)

	h := newRigHubAndServer(t)
	worktree := h.PrimeWorktree()
	deferHubRelease(t, worktree)
	stopHubPushersOnCleanup(t, h.Path)
	socket := reedengine.ServerName(h.Path)
	downOnCleanup(t, worktree)

	mustRunReed(t, worktree, "up")
	addStrandIn(t, worktree, smokeReapLaunchCmd(), "--name", "warm-strand")
	addStrandIn(t, worktree, smokeMarkerLaunchCmd("ATTACH-MARKER-ALPHA"), "--name", "amarker")

	session := reedengine.SessionName(worktree)
	statePath := filepath.Join(worktree, ".lym", "reed.json")

	// WarmAttachWritesNoStateAndReapsNoPane pins that a warm attach leaves .lym/reed.json untouched.
	// Its modification time and bytes are identical afterward, and an untracked pane stays alive.
	// The pane is created directly through the multiplexer, as an operator's hand-split does, while the session is up.
	// This step fails if the pre-flight is ever routed back through the boot path:
	// upLocked's tail reaches planReconcile, which adds every live non-exempt pane to its kill list once Selvage is alive.
	// It leaves the foreign pane in the session for the steps after it.
	if !t.Run("WarmAttachWritesNoStateAndReapsNoPane", func(t *testing.T) {
		foreign := splitForeignPane(t, tmuxPath, socket, session)
		before, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatalf("read %s: %v", statePath, err)
		}
		beforeInfo, err := os.Stat(statePath)
		if err != nil {
			t.Fatalf("stat %s: %v", statePath, err)
		}

		runReedCLINoFatal(t, lymExe, worktree, 30*time.Second, "reed", "attach")

		after, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatalf("read %s after warm attach: %v", statePath, err)
		}
		afterInfo, err := os.Stat(statePath)
		if err != nil {
			t.Fatalf("stat %s after warm attach: %v", statePath, err)
		}
		if !bytes.Equal(before, after) {
			t.Errorf("reed.json bytes changed after a warm attach; want it untouched (a warm attach must SaveState nothing)")
		}
		if !beforeInfo.ModTime().Equal(afterInfo.ModTime()) {
			t.Errorf("reed.json mtime changed after a warm attach (%s -> %s); want it untouched", beforeInfo.ModTime(), afterInfo.ModTime())
		}
		if !paneLiveOnSession(listPaneLines(t, tmuxPath, socket, session), foreign) {
			t.Errorf("foreign pane %s not alive after a warm attach; want it untouched -- a warm attach must never reconcile", foreign)
		}
	}) {
		return
	}

	// WarmAttachStillRefusesOnAnUnreadableStateFile pins that a warm attach aborts on an unparseable .lym/reed.json.
	// The state file is made unparseable under a live session,
	// and the abort is the JSON envelope with the state loader's diagnosis.
	// This step fails if the Status call is ever dropped from attach's pre-flight:
	// EnsureSession's own early return reads no state at all.
	// It restores the state file afterwards, so the steps after it find the strands' state intact.
	if !t.Run("WarmAttachStillRefusesOnAnUnreadableStateFile", func(t *testing.T) {
		original, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatalf("read %s: %v", statePath, err)
		}
		writeTruncatedState(t, statePath)
		t.Cleanup(func() {
			if err := os.WriteFile(statePath, original, 0o600); err != nil {
				t.Errorf("restore %s: %v", statePath, err)
			}
		})

		var attachOut bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), worktree, &attachOut, []string{"attach"}); code == 0 {
			t.Fatalf("warm attach with an unreadable reed.json = 0; want a failure, output: %s", attachOut.String())
		}
		// Without Status's diagnosis attach would fail later, on the terminal handover, so the wording tells the two apart.
		unreadable := envelopeError(t, attachOut.Bytes())
		for _, want := range []string{"unreadable", "reed.json", "lym reed down"} {
			if !strings.Contains(unreadable, want) {
				t.Errorf("warm attach error = %s; want it to contain %q (Status's state-loader diagnosis)", unreadable, want)
			}
		}
	}) {
		return
	}

	// AttachRendersInsideHarnessPane drives the interactive terminal handover of `lym reed attach`.
	// It runs inside a private harness tmux server whose pane starts in the worktree,
	// so the attach command it runs resolves that worktree.
	if !t.Run("AttachRendersInsideHarnessPane", func(t *testing.T) {
		shellPath := harnessShellBinaryPath(t)
		harness := tmuxkit.Socket(t, tmuxPath)
		if err := execkit.Command(tmuxPath, "-L", harness, "new-session", "-d", "-s", "h", "-c", worktree, "-x", "140", "-y", "42",
			shellPath).Run(); err != nil {
			t.Fatalf("boot harness server: %v", err)
		}
		t.Cleanup(func() {
			reapHarnessServer(t, tmuxPath, harness)
		})
		waitSessionUp(t, tmuxPath, harness, "h")

		harnessPane := harnessOnlyPaneID(t, tmuxPath, harness, "h")
		sendKeysLine(t, tmuxPath, harness, harnessPane, smokeAttachInvokeLine(lymExe))
		pollPaneContains(t, tmuxPath, harness, harnessPane, "ATTACH-MARKER-ALPHA", 20*time.Second)

		// On Unix the attach replaces the lym process with tmux,
		// so the pane's foreground command is tmux and no lym parent is left waiting.
		if runtime.GOOS != "windows" {
			command, err := execkit.Command(tmuxPath, "-L", harness, "display-message", "-p", "-t", harnessPane, "#{pane_current_command}").Output()
			if err != nil {
				t.Fatalf("read the harness pane's current command: %v", err)
			}
			if got := strings.TrimSpace(string(command)); !strings.HasPrefix(got, "tmux") {
				t.Errorf("harness pane's current command = %q; want tmux, the attach having replaced the lym process", got)
			}
		}

		if err := execkit.Command(tmuxPath, "-L", harness, "send-keys", "-t", harnessPane, "C-b", "d").Run(); err != nil {
			t.Fatalf("send detach keys: %v", err)
		}
		pollPaneContains(t, tmuxPath, harness, harnessPane, "ATTACH-EXIT:0", 15*time.Second)

		if !sessionAlive(tmuxPath, socket, session) {
			t.Errorf("reed session %s gone after detach", session)
		}
	}) {
		return
	}

	// WarmAttachSurvivesAConfigErrorButColdStillRefuses pins that the liveness probe runs before config validation.
	// With the session up, an invalid mouse value in this worktree's reed config must not make attach refuse.
	// The cold direction is asserted too: with no session up, the identical bad config must still fire the same error.
	// Together the two pin that EnsureSession's early return is what skips validation, not a weakened check.
	// It ends by bringing the session down.
	t.Run("WarmAttachSurvivesAConfigErrorButColdStillRefuses", func(t *testing.T) {
		writeReedConfigWithOverride(t, h, "mouse", "sideways")

		warmOutput := runReedCLINoFatal(t, lymExe, worktree, 30*time.Second, "reed", "attach")
		if strings.Contains(warmOutput, "invalid mouse value") {
			t.Errorf("warm attach output = %q; want it NOT to refuse with the config error -- the liveness probe must precede the boot path's validation block for an already-live session", warmOutput)
		}

		mustRunReed(t, worktree, "down")

		var coldOut bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), worktree, &coldOut, []string{"attach"}); code == 0 {
			t.Fatalf("cold attach with the same bad config = 0; want a refusal, output: %s", coldOut.String())
		}
		refusal := envelopeError(t, coldOut.Bytes())
		if !strings.Contains(refusal, "invalid mouse value") {
			t.Errorf("cold attach error = %s; want it to contain the config error -- the same bad config must still refuse a boot that has to validate it", refusal)
		}
	})
}

// testSelvageKeepsTheSessionAlive runs the Selvage claims against one session of one hub's prime worktree:
// a session with Selvage in it never dies just because every strand died.
// The guarantee is pinned against the real mechanism: an ordinary shell must survive a killed sibling pane.
// It must also survive Ctrl-C at its own idle prompt, and Ctrl-C to a foreground job running inside it.
// The steps run serially on the session that the one up boots, and none depends on another's results.
func testSelvageKeepsTheSessionAlive(t *testing.T) {
	tmuxPath := tmuxBinaryPath(t)

	h := newRigHubAndServer(t)
	prime := h.PrimeWorktree()
	deferHubRelease(t, prime)
	downOnCleanup(t, prime)

	// up boots Selvage before any strand exists.
	// Read the persisted pane id from reed.json, since status carries no Selvage field.
	// Do not assume which of the session's panes it is.
	mustRunReed(t, prime, "up")
	selvage := selvagePaneID(t, prime)
	socket, session := socketAndSessionIn(t, prime)

	requireSelvageAlive := func(t *testing.T, when string) {
		t.Helper()
		if !sessionAlive(tmuxPath, socket, session) {
			t.Fatalf("session %s died %s; Selvage must have kept it alive", session, when)
		}
		if lines := listPaneLines(t, tmuxPath, socket, session); !paneLiveOnSession(lines, selvage) {
			t.Fatalf("Selvage pane %s not alive %s; panes=%v", selvage, when, lines)
		}
	}

	// StatusLinePinsIdentityAndPosition checks the status-bar pins that pinGeometryOptionsLocked sets after `up`.
	// `#{status}` reads "4" (one per line of the bar) and `#{status-position}` reads "bottom".
	// The bar's content is not a pane, so the assertion is a `display-message -p` readback rather than a pane-content poll.
	//
	// On Windows the identity values are not asserted directly:
	// psmux may refuse some or all of the status-bar set-option calls.
	// reed does not branch to compensate.
	// What is asserted there instead is the self-correcting half: whatever `#{status}` reads back is checked.
	// The reserved-row count it implies must match the window the layout was planned against,
	// so a psmux that refuses the options fails the identity assertion loudly, not silently corrupting the layout.
	if !t.Run("StatusLinePinsIdentityAndPosition", func(t *testing.T) {
		target := "=" + session + ":"

		readOption := func(option string) string {
			t.Helper()
			out, err := execkit.Command(tmuxPath, "-L", socket, "display-message", "-p", "-t", target, "#{"+option+"}").Output()
			if err != nil {
				t.Fatalf("display-message #{%s}: %v", option, err)
			}
			return strings.TrimSpace(string(out))
		}

		if runtime.GOOS == "windows" {
			// The mapping from #{status} to reserved rows, which this test expects:
			// "off" -> 0, "on" -> 1, a non-negative integer string -> that integer verbatim.
			status := strings.ToLower(readOption("status"))
			reserved := 0
			switch status {
			case "off":
				reserved = 0
			case "on":
				reserved = 1
			default:
				n, err := strconv.Atoi(status)
				if err != nil || n < 0 {
					t.Fatalf("#{status} = %q; want off, on, or a non-negative integer", status)
				}
				reserved = n
			}

			windowHeight, err := strconv.Atoi(readOption("window_height"))
			if err != nil {
				t.Fatalf("parse #{window_height}: %v", err)
			}
			lines := listPaneLines(t, tmuxPath, socket, session)
			paneRowsSum := 0
			for _, line := range lines {
				fields := strings.Fields(line)
				if len(fields) < 4 {
					continue
				}
				height, err := strconv.Atoi(fields[3])
				if err != nil {
					t.Fatalf("parse pane_height %q: %v", fields[3], err)
				}
				paneRowsSum += height
			}
			// tmux draws one border row between each pair of vertically stacked panes.
			borders := len(lines) - 1
			if borders < 0 {
				borders = 0
			}
			if paneRowsSum+borders+reserved != windowHeight {
				t.Errorf("panes(%d) + borders(%d) + status-reserved(%d) = %d; want the live window height %d — whatever #{status} reads back must match the window the layout was actually planned against", paneRowsSum, borders, reserved, paneRowsSum+borders+reserved, windowHeight)
			}
			return
		}

		if got := readOption("status"); got != "4" {
			t.Errorf("#{status} = %q; want \"4\"", got)
		}
		if got := readOption("status-position"); got != "bottom" {
			t.Errorf("#{status-position} = %q; want \"bottom\"", got)
		}
	}) {
		return
	}

	// SurvivesCtrlCAtIdlePromptAndKillsOnlyAForegroundJob checks Ctrl-C sent directly to Selvage.
	// At its idle prompt it never kills the pane, and the session that Selvage anchors survives as well.
	// Interactive bash ignores SIGINT while it waits at its own prompt, and that is what the survival rests on.
	// Sent to a foreground job typed into Selvage's own shell, it kills only that job.
	// reed does not start the job.
	if !t.Run("SurvivesCtrlCAtIdlePromptAndKillsOnlyAForegroundJob", func(t *testing.T) {
		// Bash ignores SIGINT only once it sits at its prompt;
		// a Ctrl-C that lands during startup kills it, so wait for the prompt to render.
		waitForCondition(t, 10*time.Second, func() bool {
			return strings.TrimSpace(capturePane(t, tmuxPath, socket, selvage)) != ""
		})
		if err := execkit.Command(tmuxPath, "-L", socket, "send-keys", "-t", selvage, "C-c").Run(); err != nil {
			t.Fatalf("send-keys C-c to idle Selvage %s: %v", selvage, err)
		}
		// The shell answering a command typed after the Ctrl-C proves it survived;
		// the empty subexpression keeps the typed text from containing the output it waits for.
		// A key that reaches the shell while it still handles the Ctrl-C can be discarded,
		// so the line is typed again until the shell answers it.
		// No tail of the line opens a quote or a parenthesis that would swallow the next copy.
		deadline := time.Now().Add(10 * time.Second)
		for {
			sendKeysLine(t, tmuxPath, socket, selvage, `echo SURVI$()VED`)
			if paneEventuallyContains(t, tmuxPath, socket, selvage, "SURVIVED", 2*time.Second) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("Selvage %s never answered a command typed after Ctrl-C within 10s; last capture:\n%s",
					selvage, capturePane(t, tmuxPath, socket, selvage))
			}
		}
		requireSelvageAlive(t, "after Ctrl-C at Selvage's idle prompt")

		// Baseline: Selvage's own shell and whatever it has spawned before the foreground job starts.
		// panePaneSubtree returns the descendant closure of the pane, read from /proc on linux and from WMI on windows.
		before := map[int]bool{}
		for _, pid := range panePaneSubtree(t, tmuxPath, socket, session, selvage) {
			before[pid] = true
		}
		sendKeysLine(t, tmuxPath, socket, selvage, smokeReapLaunchCmd())

		// The Ctrl-C waits until the job owns the pane's foreground under its own name.
		// Sent while the shell's forked child has not yet run the job, it reaches a process that survives it,
		// and the job then runs on.
		// On Windows the job is a pwsh like Selvage's own shell, so the foreground name cannot tell them apart,
		// and the wait is for a new descendant alone.
		jobCommand := strings.Fields(smokeReapLaunchCmd())[0]
		jobOwnsForeground := func() bool {
			if runtime.GOOS == "windows" {
				return true
			}
			out, err := execkit.Command(tmuxPath, "-L", socket, "display-message", "-p", "-t", selvage,
				"#{pane_current_command}").Output()
			if err != nil {
				t.Fatalf("read Selvage %s's foreground command: %v", selvage, err)
			}
			return strings.TrimSpace(string(out)) == jobCommand
		}
		var jobPIDs []int
		deadline = time.Now().Add(10 * time.Second)
		for {
			if jobOwnsForeground() {
				for _, pid := range panePaneSubtree(t, tmuxPath, socket, session, selvage) {
					if !before[pid] {
						jobPIDs = append(jobPIDs, pid)
					}
				}
			}
			if len(jobPIDs) > 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("Selvage's foreground job never showed up as a new descendant owning the foreground within 10s")
			}
			time.Sleep(100 * time.Millisecond)
		}

		if err := execkit.Command(tmuxPath, "-L", socket, "send-keys", "-t", selvage, "C-c").Run(); err != nil {
			t.Fatalf("send-keys C-c to Selvage %s running a foreground job: %v", selvage, err)
		}
		for _, pid := range jobPIDs {
			pollProcessGone(t, pid, 10*time.Second)
		}
		requireSelvageAlive(t, "after Ctrl-C killed Selvage's foreground job")
	}) {
		return
	}

	// SurvivesAndStaysSoleAcrossAddRemoveAndReconcile pins Selvage's keepalive and placement guarantees.
	// The states are several adds, removes down to zero strands, a reconciling up, a further add,
	// and every strand pane force-killed through tmux directly, not through reed's own remove.
	// Selvage must survive every reconcile and stay alive when the strand table drops to zero.
	// Every strand lands in a window of its own.
	// Selvage is therefore never a strand's pane and stays the shell window's only pane in every state along the way.
	// The checks run tmux list-panes against the real binary, not reed's own reporting.
	t.Run("SurvivesAndStaysSoleAcrossAddRemoveAndReconcile", func(t *testing.T) {
		requireSelvageAliveAndSole := func(when string) {
			t.Helper()
			requireSelvageAlive(t, when)
			// A pane target without -s lists only the panes of the window holding that pane.
			out, err := execkit.Command(tmuxPath, "-L", socket, "list-panes", "-t", selvage, "-F", "#{pane_id}").Output()
			if err != nil {
				t.Fatalf("%s: list-panes -t %s: %v", when, selvage, err)
			}
			if got := strings.TrimSpace(string(out)); got != selvage {
				t.Errorf("%s: shell window panes = %q; want only Selvage %s", when, got, selvage)
			}
		}
		// requireLiveStrandApart reads the strand's status row.
		// The row must be live on a pane other than Selvage, and not marked as retiring.
		requireLiveStrandApart := func(guid string) {
			t.Helper()
			strand, found := statusStrand(t, mustRunReed(t, prime, "status"), guid)
			if !found {
				t.Fatalf("status missing strand %s", guid)
			}
			if live, _ := strand["live"].(bool); !live {
				t.Errorf("strand %s live = false; want true", guid)
			}
			if retiring, present := strand["retiring"].(bool); !present || retiring {
				t.Errorf("strand %s retiring = %v (present %v); want a present false", guid, retiring, present)
			}
			if paneID, _ := strand["paneId"].(string); paneID == "" || paneID == selvage {
				t.Errorf("strand %s paneId = %q; want a real, non-Selvage pane id", guid, paneID)
			}
		}
		requireSelvageAliveAndSole("right after up (zero strands)")

		first := addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "first")
		requireSelvageAliveAndSole("after adding the first strand")
		requireLiveStrandApart(first)

		second := addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "second")
		requireSelvageAliveAndSole("after adding a second strand")
		requireLiveStrandApart(second)

		mustRunReed(t, prime, "remove", first)
		requireSelvageAliveAndSole("after removing the first strand")

		// remove down to zero strands: Selvage, a permanent extra pane, must keep the session and itself alive.
		mustRunReed(t, prime, "remove", second)
		requireSelvageAliveAndSole("after removing the last strand (zero strands tracked)")

		// A reconciling up with zero strands must not disturb Selvage.
		mustRunReed(t, prime, "up")
		requireSelvageAliveAndSole("after a reconciling up with zero strands")

		// The session Selvage keeps alive stays usable for new strands, and survives every strand pane being killed.
		guids := []string{
			addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "third"),
			addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "fourth"),
		}
		requireSelvageAliveAndSole("after adding strands with the table empty before them")
		requireLiveStrandApart(guids[0])
		for _, guid := range guids {
			paneID := paneIDForStrandIn(t, prime, guid)
			if err := execkit.Command(tmuxPath, "-L", socket, "kill-pane", "-t", paneID).Run(); err != nil {
				t.Fatalf("kill-pane %s (strand %s): %v", paneID, guid, err)
			}
		}
		requireSelvageAliveAndSole("after killing every strand pane")
		// status must still answer after the strand panes are gone.
		mustRunReed(t, prime, "status")
	})
}

// statusStrandCount returns how many strands a `status` envelope lists.
func statusStrandCount(t *testing.T, statusJSON []byte) int {
	t.Helper()
	var listed struct {
		Strands []json.RawMessage `json:"strands"`
	}
	if err := json.Unmarshal(statusJSON, &listed); err != nil {
		t.Fatalf("parse status result %s: %v", statusJSON, err)
	}
	return len(listed.Strands)
}

// testUpReapsForeignPanesAndAddStaysIdempotent runs the reconcile and idempotent-add claims on one session of one hub.
// The steps run serially on the session that the one up boots, and each leaves it usable for the next.
// Every step drives reed through clihelp.ExecuteIn.
// That seeds the worktree into the execution context without moving the process.
// So the anchor reed is told to use and the test process's own working directory are two different directories.
func testUpReapsForeignPanesAndAddStaysIdempotent(t *testing.T) {
	tmuxPath := tmuxBinaryPath(t)
	lymExe := lymbin.Build(t)

	h := newRigHubAndServer(t)
	prime := h.PrimeWorktree()
	deferHubRelease(t, prime)
	stopHubPushersOnCleanup(t, h.Path)
	downOnCleanup(t, prime)

	// Up boots the always-present Selvage pane before any strand exists.
	// With zero strands tracked, the newly alive Selvage authorizes reconcile's untracked-pane reap (reconcile.go),
	// so the session's pre-Selvage pane does not survive this first up.
	mustRunReed(t, prime, "up")
	selvage := selvagePaneID(t, prime)
	socket, session := socketAndSessionIn(t, prime)

	// ForeignPaneIsReapedByUpAndNeverAdoptedByAdd pins that a pane an operator splits in by hand is reaped.
	// An up reaps it with zero strands tracked, leaving exactly Selvage and no zero-pane wedge.
	// An add reaps it too, and binds its strand to a pane of its own instead.
	// The adoption bug fires only when the sole alive non-Selvage pane is the foreign one, which is this state.
	// The foreign pane's #{pane_pid} is captured before the add and polled gone afterward.
	// kill-pane terminates a pane's process asynchronously.
	// The pid check is the load-bearing assertion:
	// a pane-id check alone would pass under the adoption bug if ids were recycled.
	if !t.Run("ForeignPaneIsReapedByUpAndNeverAdoptedByAdd", func(t *testing.T) {
		splitForeignPane(t, tmuxPath, socket, session)
		mustRunReed(t, prime, "up")
		if panes := listPaneLines(t, tmuxPath, socket, session); len(panes) != 1 || !paneLiveOnSession(panes, selvage) {
			t.Fatalf("up with only a foreign pane must reap it, leaving exactly Selvage %s alive; got panes=%v", selvage, panes)
		}

		foreign := splitForeignPane(t, tmuxPath, socket, session)
		foreignPID := paneRootPID(t, tmuxPath, socket, session, foreign)
		guid := addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "after-foreign")

		strand, found := statusStrand(t, mustRunReed(t, prime, "status"), guid)
		if !found {
			t.Fatalf("status missing strand %s", guid)
		}
		if live, _ := strand["live"].(bool); !live {
			t.Errorf("strand added after a foreign pane: live = false; want true")
		}
		strandPane, _ := strand["paneId"].(string)
		if strandPane == foreign {
			t.Fatalf("strand %s was bound to the foreign pane %s; the foreign pane must be reaped, never adopted", guid, foreign)
		}
		panes := listPaneLines(t, tmuxPath, socket, session)
		if len(panes) != 2 || !paneLiveOnSession(panes, strandPane) || !paneLiveOnSession(panes, selvage) {
			t.Errorf("after add, session panes = %v; want exactly the strand's pane %s and Selvage %s", panes, strandPane, selvage)
		}
		pollProcessGone(t, foreignPID, 20*time.Second)
	}) {
		return
	}

	// IfAbsentReopenIsIdempotent smokes the repeated reopen sequence that --if-absent exists for.
	// A live match no-ops, a dead match relaunches under the same guid, and status never grows a second strand.
	// It runs add --if-absent twice while the strand is alive, kills the strand's pane, and runs it a third time.
	// Liveness is asserted rather than pane presence:
	// tmux keeps a session's sole pane on screen after its process dies, so presence would pass without the relaunch.
	if !t.Run("IfAbsentReopenIsIdempotent", func(t *testing.T) {
		launch := smokeReapLaunchCmd()
		before := statusStrandCount(t, mustRunReed(t, prime, "status"))
		firstGUID := addStrandIn(t, prime, launch, "--if-absent", "--name", "claude")
		if secondGUID := addStrandIn(t, prime, launch, "--if-absent", "--name", "claude"); secondGUID != firstGUID {
			t.Fatalf("second add --if-absent guid = %s; want %s (the live match, left unchanged)", secondGUID, firstGUID)
		}
		if got := statusStrandCount(t, mustRunReed(t, prime, "status")); got != before+1 {
			t.Fatalf("status strands after two add --if-absent = %d; want %d (a repeated add must never stack a duplicate)", got, before+1)
		}

		// Kill the strand's pane directly, not via remove: the strand must stay tracked in reed's state.
		paneID := paneIDForStrandIn(t, prime, firstGUID)
		if err := execkit.Command(tmuxPath, "-L", socket, "kill-pane", "-t", paneID).Run(); err != nil {
			t.Fatalf("kill-pane %s: %v", paneID, err)
		}
		if thirdGUID := addStrandIn(t, prime, launch, "--if-absent", "--name", "claude"); thirdGUID != firstGUID {
			t.Fatalf("third add --if-absent guid = %s; want %s (the relaunched match, same guid, not a second strand)", thirdGUID, firstGUID)
		}
		statusOut := mustRunReed(t, prime, "status")
		if got := statusStrandCount(t, statusOut); got != before+1 {
			t.Fatalf("status strands after the relaunch = %d; want %d", got, before+1)
		}
		if strand, _ := statusStrand(t, statusOut, firstGUID); strand["live"] != true {
			t.Fatalf("status after the relaunch: strand %s live = %v; want true", firstGUID, strand["live"])
		}
	}) {
		return
	}

	// StrandPaneSpawnsAtToldAnchorNotProcessCwd guards against a strand pane opening in the wrong directory.
	// launchStrandLocked must pass -c with the anchor when it creates the pane.
	// Without -c, tmux takes the new pane's cwd from the calling process, not from the anchor.
	// Running through clihelp.ExecuteIn seeds the cwd into the execution context without moving the process,
	// so a process that stands in the anchor would hide this defect.
	// Both strands open a window of their own: the first beside the strands of earlier steps, the second beside the first.
	if !t.Run("StrandPaneSpawnsAtToldAnchorNotProcessCwd", func(t *testing.T) {
		anchor := h.Location.AnchorPath()
		for _, name := range []string{"anchor-first", "anchor-second"} {
			guid := addStrandIn(t, anchor, smokeReapLaunchCmd(), "--name", name)
			paneID := paneIDForStrandIn(t, anchor, guid)
			if got := paneCurrentPath(t, tmuxPath, socket, paneID); got != anchor {
				t.Errorf("pane %s of %s current path = %q; want the told anchor %q", paneID, name, got, anchor)
			}
		}
	}) {
		return
	}

	// RemoveByNameDetachedFromInsideStrand runs `lym reed remove --name <n> --detach` from inside the strand it removes.
	// The detached child must outlive the pane it kills and wait for the invoking process to exit.
	// It then removes the strand: reed.json stops listing it, the other strands stay live,
	// and the remaining panes are laid out with no dead pane and every pane at some height.
	t.Run("RemoveByNameDetachedFromInsideStrand", func(t *testing.T) {
		keeper := addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "keeper")
		selfName := "selfrm"
		self := addStrandIn(t, prime, smokeInvokeLine(lymExe, "reed", "remove", "--name", selfName, "--detach"), "--name", selfName)

		var statusOut []byte
		deadline := time.Now().Add(60 * time.Second)
		for {
			statusOut = mustRunReed(t, prime, "status")
			if _, listed := statusStrand(t, statusOut, self); !listed {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("strand %s still listed 60s after its own detached remove; status: %s", self, statusOut)
			}
			time.Sleep(100 * time.Millisecond)
		}

		if strand, found := statusStrand(t, statusOut, keeper); !found || strand["live"] != true {
			t.Fatalf("keeper %s after the detached remove = %v (found %v); want it listed and live", keeper, strand, found)
		}
		for _, l := range listPaneLines(t, tmuxPath, socket, session) {
			f := strings.Fields(l)
			if len(f) != 4 {
				t.Fatalf("unexpected list-panes row %q", l)
			}
			if f[1] != "0" {
				t.Errorf("dead pane left after removal: %q", l)
			}
			if f[3] == "0" {
				t.Errorf("pane has no height after re-layout: %q", l)
			}
		}
		if !sessionAlive(tmuxPath, socket, session) {
			t.Errorf("reed session %s gone after self-removal", session)
		}
	})
}

// testUpRefusesAWorktreeNameTmuxWouldRewrite guards against booting a worktree whose name tmux would rewrite.
// It drives the CLI seam an operator uses.
//
// Without the refusal, in a hub with a sibling worktree named "svc.v2", `lym reed up` hangs until the boot timeout.
// It then leaves a session named "svc_v2" on the hub's shared per-hub server, where `lym reed status` cannot see it,
// and `lym reed down`, which targets the exact name "=svc.v2", cannot kill it.
// There is one row per rewrite class, because a single case cannot stand in for all of them.
//
// The load-bearing assertion is that no session under the rewritten name exists on the hub's socket after the refusal.
// A fix that merely produced a nicer error message fails there, rather than reporting a false green.
// So does a fix that sanitized the name instead of refusing it.
//
// The prime worktree is brought up first; the hub's shared tmux server is then live when the bad worktree boots.
// Each row gets its own sibling worktree, and the rows run serially because they share the hub and its server.
func testUpRefusesAWorktreeNameTmuxWouldRewrite(t *testing.T) {
	tmuxPath := tmuxBinaryPath(t)

	h := newRigHubAndServer(t)
	prime := h.PrimeWorktree()
	deferHubRelease(t, prime)
	downOnCleanup(t, prime)

	// Brings up the hub's shared tmux server, which the bad worktree boots against.
	mustRunReed(t, prime, "up")
	socket, primeSession := socketAndSessionIn(t, prime)

	tests := []struct {
		name string
		// worktreeName is the sibling worktree's directory name, and so the session name reed is told.
		worktreeName string
		// rewrittenSession is the name tmux would silently create the session under instead.
		rewrittenSession string
		// posixOnly marks a name Windows cannot hold as a directory name at all, so Windows generates no subtest for it.
		posixOnly bool
	}{
		{"dot is substituted", "rewritable.v2", "rewritable_v2", false},
		{"backslash is doubled", `rewritable\v2`, `rewritable\\v2`, true},
	}
	for _, tt := range tests {
		if tt.posixOnly && runtime.GOOS == "windows" {
			continue
		}
		t.Run(tt.name, func(t *testing.T) {
			rewritable := materializeSibling(t, h, tt.worktreeName)
			deferHubRelease(t, rewritable)

			var out bytes.Buffer
			if code := clihelp.ExecuteIn(Command(), rewritable, &out, []string{"up"}); code == 0 {
				t.Fatalf("up in worktree %q = 0; want a non-zero refusal, output: %s", tt.worktreeName, out.String())
			}
			// The envelope is decoded because the backslash row's offending byte is JSON-escaped on the wire,
			// so a raw match would fail on a refusal that is worded correctly.
			if refusal := envelopeError(t, out.Bytes()); !strings.Contains(refusal, tt.worktreeName) {
				t.Errorf("up refusal = %q; want it to name the offending worktree/session %q so the operator can act on it", refusal, tt.worktreeName)
			}

			// Reed's own targets cannot see the stray session, so read the socket's whole session list.
			// Probing the rewritten name through reed would miss it.
			sessions, err := execkit.Command(tmuxPath, "-L", socket, "list-sessions", "-F", "#{session_name}").Output()
			if err != nil {
				t.Fatalf("list-sessions on socket %s: %v", socket, err)
			}
			names := strings.Fields(strings.TrimSpace(string(sessions)))
			if slices.Contains(names, tt.rewrittenSession) {
				t.Errorf("socket %s carries session %q after the refusal (sessions: %v); reed must never create substrate it cannot address or tear down", socket, tt.rewrittenSession, names)
			}
			if !slices.Contains(names, primeSession) {
				t.Errorf("socket %s lost the prime worktree's session %q (sessions: %v); the refusal must not disturb a sibling worktree", socket, primeSession, names)
			}
		})
	}
}

// testRemoveAndDownReapEveryProcess pins what is true the moment remove and down return, over three cycles.
// Each cycle is up, add, remove and down.
// kill-pane terminates a pane's children asynchronously.
// On Windows the process holding the worktree directory is a deep descendant of #{pane_pid},
// so a remove that returned early could leave it alive and keep the directory busy.
// remove snapshots the removed pane's process subtree before kill-pane and waits for it to exit.
// So once remove returns, every descendant of the removed pane must be gone, while the sibling strand stays live.
// Once down returns, the tmux server is gone, every pane descendant is gone,
// and no tmux process, the main server and its __warm__ helper included, names this worktree's socket.
// The tmux server is spawned with the worktree as its cwd,
// so a server that outlives down keeps the worktree directory busy.
// Several cycles give the async kill-server a chance to lag, so no step sleeps before asserting.
func testRemoveAndDownReapEveryProcess(t *testing.T) {
	tmuxPath := tmuxBinaryPath(t)
	h := newRigHubAndServer(t)
	prime := h.PrimeWorktree()
	deferHubRelease(t, prime)
	downOnCleanup(t, prime)

	launch := smokeReapLaunchCmd()
	for cycle := 0; cycle < 3; cycle++ {
		mustRunReed(t, prime, "up")
		keeper := addStrandIn(t, prime, launch, "--name", "keeper")
		victim := addStrandIn(t, prime, launch, "--name", "victim")
		socket, session := socketAndSessionIn(t, prime)
		serverPid := serverPID(t, tmuxPath, socket, session)

		vs, ok := statusStrand(t, mustRunReed(t, prime, "status"), victim)
		if !ok {
			t.Fatalf("cycle %d: status missing victim %s", cycle, victim)
		}
		victimPane, _ := vs["paneId"].(string)
		if victimPane == "" {
			t.Fatalf("cycle %d: victim %s has no pane", cycle, victim)
		}
		victimPids := panePaneSubtree(t, tmuxPath, socket, session, victimPane)
		if len(victimPids) == 0 {
			t.Fatalf("cycle %d: victim pane %s reported no process subtree", cycle, victimPane)
		}

		mustRunReed(t, prime, "remove", victim)
		// No sleep: every descendant of the removed pane must already be gone the instant remove returned.
		for _, pid := range victimPids {
			if !processGone(pid) {
				t.Fatalf("cycle %d: removed pane %s subtree pid %d still running immediately after remove returned", cycle, victimPane, pid)
			}
		}
		if ks, ok := statusStrand(t, mustRunReed(t, prime, "status"), keeper); !ok {
			t.Fatalf("cycle %d: keeper %s gone after removing victim", cycle, keeper)
		} else if live, _ := ks["live"].(bool); !live {
			t.Errorf("cycle %d: keeper %s live = false after removing victim; want true", cycle, keeper)
		}

		pids := paneProcessTree(t, tmuxPath, socket, session)
		if len(pids) == 0 {
			t.Fatalf("cycle %d: session reported no pane process subtree", cycle)
		}
		mustRunReed(t, prime, "down")
		if !processGone(serverPid) {
			t.Fatalf("cycle %d: tmux server (pid %d) still running immediately after down returned", cycle, serverPid)
		}
		for _, pid := range pids {
			if !processGone(pid) {
				t.Fatalf("cycle %d: pane subtree pid %d still running immediately after down returned", cycle, pid)
			}
		}
		if tmuxPids := tmuxSocketPids(t, tmuxPath, socket); len(tmuxPids) != 0 {
			t.Fatalf("cycle %d: tmux still on socket %s after down returned: pids=%v", cycle, socket, tmuxPids)
		}
	}
}

// testDownLeavesSiblingSessionAlive pins the cross-worktree scope of down.
// The tmux server identity is per hub: the -L socket derives from the hub and is shared by sibling worktrees.
// So down in one worktree must tear down only its own session,
// and it must never touch a sibling's session, panes, or agents on that socket.
// (The psmux port backs each session with its own `psmux.exe server -s <session> -L <socket>` process,
// so "no duplicate server" is checked per session: one backing process per live session, none once killed.)
// Two worktrees under one hub `up` share the socket and have distinct sessions, one backing process each.
// Each adds a live strand.
// Worktree A goes down.
// Then B's session, pane, agent subtree, and single backing server must all still be live.
// A's session and pane subtree must be gone.
// B then goes down last, and the socket must be free of every tmux.
// The core assertion is B's continued liveness after A's down:
// an implementation that kills the whole socket's server set fails here rather than reporting a false green.
func testDownLeavesSiblingSessionAlive(t *testing.T) {
	tmuxPath := tmuxBinaryPath(t)
	h := newRigHubAndServer(t)
	prime := h.PrimeWorktree()
	deferHubRelease(t, prime)
	downOnCleanup(t, prime)
	// Named "sibling", not "hub-b": tmux's has-session and kill-session fuzzy-match an unambiguous prefix.
	// With "hub-b" still alive, has-session -t hub keeps succeeding after hub is killed,
	// so the post-down waitServerGone(sessionA) check would hang for its full timeout.
	// A name with no shared prefix avoids depending on tmux's target matching.
	sibling := materializeSibling(t, h, "sibling")

	// Release the sibling worktree dir before the framework's TempDir RemoveAll.
	// Registered before the down cleanup so it runs after it (LIFO).
	deferHubRelease(t, sibling)

	// Best-effort teardown net: down the sibling even if an assertion aborts the body partway,
	// so no server or session leaks.
	downOnCleanup(t, sibling)

	launch := smokeReapLaunchCmd()

	mustRunReed(t, prime, "up")
	socketA, sessionA := socketAndSessionIn(t, prime)
	aGuid := addStrandIn(t, prime, launch, "--name", "agent-a")
	aPane := paneIDForStrandIn(t, prime, aGuid)

	mustRunReed(t, sibling, "up")
	socketB, sessionB := socketAndSessionIn(t, sibling)
	bGuid := addStrandIn(t, sibling, launch, "--name", "agent-b")
	bPane := paneIDForStrandIn(t, sibling, bGuid)

	if socketA != socketB {
		t.Fatalf("worktree A socket %q != worktree B socket %q; siblings on one hub must share the per-hub socket", socketA, socketB)
	}
	if sessionA == sessionB {
		t.Fatalf("worktree A and B both resolved session %q; each worktree must own a distinct session", sessionA)
	}
	socket := socketA

	// Both sessions live on the one socket.
	waitSessionUp(t, tmuxPath, socket, sessionA)
	waitSessionUp(t, tmuxPath, socket, sessionB)

	// Exactly one backing server process per session on the shared socket.
	// No duplicate is spawned for either session.
	waitServerProcCountForSession(t, tmuxPath, socket, sessionA, 1)
	waitServerProcCountForSession(t, tmuxPath, socket, sessionB, 1)

	// B's backing-server pid, for the post-down stability check.
	// It must be unchanged after A's down, so B's server is neither killed nor restarted.
	bServerPID := serverPID(t, tmuxPath, socket, sessionB)

	// Snapshot before A's down, while both panes still exist to enumerate:
	// worktree A's whole pane process subtree, which must read gone after A's down.
	// A transient child that already exited still reads gone, so this is not flaky.
	// Worktree B's pane root pid, which must read alive after A's down.
	// Only the stable root is taken, never its come-and-go descendants, so the liveness check is robust.
	aSubtree := panePaneSubtree(t, tmuxPath, socket, sessionA, aPane)
	if len(aSubtree) == 0 {
		t.Fatalf("worktree A pane %s reported no process subtree", aPane)
	}
	bPanePID := paneRootPID(t, tmuxPath, socket, sessionB, bPane)

	// --- down in worktree A ---
	mustRunReed(t, prime, "down")

	// A's own session is gone and its pane subtree reaped.
	// down reaps this session's pane children before it returns, so no sleep is needed.
	waitServerGone(t, tmuxPath, socket, sessionA)
	for _, pid := range aSubtree {
		if !processGone(pid) {
			t.Fatalf("worktree A pane subtree pid %d still running immediately after A down returned", pid)
		}
	}
	// A's own backing server process is gone too.
	waitServerProcCountForSession(t, tmuxPath, socket, sessionA, 0)

	// Worktree B must keep its session, pane, backing-server pid, and agent root process live.
	// A down that tore down the shared socket's server set would trip this check.
	// Otherwise the test would report a false green.
	assertSiblingStaysLive(t, tmuxPath, socket, sessionB, bPane, bServerPID, bPanePID, 2*time.Second)

	// And still exactly one backing server for B: no duplicate was spawned during the A up/down churn.
	// The process-table check runs once here, rather than inside the stability loop.
	if got := serverProcCountForSession(t, tmuxPath, socket, sessionB); got != 1 {
		t.Fatalf("worktree B backing-server count = %d after A down; want exactly 1 (0 = killed, 2 = duplicate)", got)
	}

	// --- down in worktree B (the last session): server torn down, socket clear ---
	mustRunReed(t, sibling, "down")
	waitSocketFreeOfTmux(t, tmuxPath, socket)
}
