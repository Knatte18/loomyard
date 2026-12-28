// smoke_driverstrand_test.go drives "loom start" three times against a real reed session:
// each must leave the llm-seeded worktree exactly one driver strand and one status strand.
// A stub provider that finishes leaves its pane live, since each launch line is typed into the pane's plain shell.

package loomcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// stubRecordSessionStart is the shell a stubbed claude runs on its own arguments before it draws its first box.
// It appends the startup SessionStart payload to the events file named by the --settings recording hooks.
// A real launch's SessionStart hook does the same.
// A claude run starts only once its events file holds a session start beside the ready pane.
const stubRecordSessionStart = `record_session_start() {
  while [ $# -gt 0 ]; do
    if [ "$1" = --settings ]; then
      printf '%s\n' '` + claudeengine.SessionStartupPayloadFixture + `' >> "$(grep -o "[^']*events\.jsonl" "$2" | head -1)"
    fi
    shift
  done
}
record_session_start "$@"
`

// writeStubDriverScript writes a POSIX shell script that stands in for the claude binary and returns its path.
// The script records a session start, prints an idle input box and then sleeps far longer than the test.
// It reads no input, since nothing is typed into the driver session, and it uses its arguments only for that record.
// It needs the box: without it the session never reads as ready or idle, and "loom start" refuses.
// Never spawn a real `claude` in its place, which is a live, billed session,
// nor this test binary: the Live-Substrate Spawn Observability invariant forbids re-executing it under go test.
func writeStubDriverScript(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stub-claude.sh")
	script := `#!/bin/sh
` + stubRecordSessionStart + `box() { printf '%s\n' '` + claudeengine.IdleInputBoxFixture + `'; }
box
sleep 3600
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write stub driver script: %v", err)
	}
	return path
}

// driverShuttleConfig returns shuttle's shipped config template
// with shuttle.startup_timeout_s lowered from 90 to 10 and shuttle.liveness_every_n_polls from 10 to 1.
// The short window makes a readiness regression, a ready marker never observed, surface as a refusal
// before the per-invocation timeout of "loom start" can mask it.
// At the shipped cadence each start would wait ten polls however fast the provider is ready.
func driverShuttleConfig(tb testing.TB) string {
	tb.Helper()
	cfg := shuttleengine.ConfigTemplate()
	// Each key is checked before its replacement, so that template drift cannot silently keep a shipped value.
	const timeoutKey = "startup_timeout_s: 90"
	if !strings.Contains(cfg, timeoutKey) {
		tb.Fatalf("shuttle config template drift: %q not found", timeoutKey)
	}
	cfg = strings.Replace(cfg, timeoutKey, "startup_timeout_s: 10", 1)
	const livenessKey = "liveness_every_n_polls: 10 "
	if !strings.Contains(cfg, livenessKey) {
		tb.Fatalf("shuttle config template drift: %q not found", livenessKey)
	}
	return strings.Replace(cfg, livenessKey, "liveness_every_n_polls: 1 ", 1)
}

// verbsDriverStrandSlug is the pair the stub-driver template holds.
const verbsDriverStrandSlug = "loom-smoke-driver-task"

// verbsDriverStrandRegistration is the template of a hub for a stub driver provider, with a fast discussion deadline.
// It also has a short shuttle startup window that probes on every poll.
var verbsDriverStrandRegistration = verbsStubProviderRegistration("loomcli-verbs-driver-strand", verbsDriverStrandSlug,
	func(tb testing.TB) map[string]string {
		return map[string]string{"motif": fastDeadlineMotifConfig(), "shuttle": driverShuttleConfig(tb)}
	})

// driverStrand returns eng's tracked driver strand, and whether one was found.
func driverStrand(t *testing.T, eng *reedengine.Engine) (reedengine.StrandStatus, bool) {
	t.Helper()
	status, err := eng.Status()
	if err != nil {
		t.Fatalf("reed status: %v", err)
	}
	return findDriverStrand(status.Strands)
}

// waitDriverStrandDead blocks, for at most timeout,
// until eng reports the driver strand still tracked but no longer live, its pane dead.
func waitDriverStrandDead(t *testing.T, eng *reedengine.Engine, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if strand, found := driverStrand(t, eng); found && !strand.Live {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("driver strand %q never went dead within %s", driverStrandDisplayName, timeout)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// reedAttachedClients returns the tmux clients attached to the reed session on reed's own server.
func reedAttachedClients(t *testing.T, tmuxPath string, eng *reedengine.Engine) []string {
	t.Helper()
	out, err := execkit.Command(tmuxPath, "-L", eng.Socket(), "list-clients", "-t", "="+eng.SessionName(), "-F", "#{client_name}").Output()
	if err != nil {
		t.Fatalf("list-clients on reed's server: %v", err)
	}
	return strings.Fields(string(out))
}

func TestSmokeDriverStrand_ReentrantAcrossThreeBootstraps(t *testing.T) {
	tiergate.Require(t, 2)
	tmuxPath := tmuxBinaryPath(t)
	t.Parallel()
	// Every start runs the built binary, never in-process:
	// only a subprocess keeps this test binary out of the driver pane's launch line.
	exe := lymbin.Build(t)

	stubPath := writeStubDriverScript(t)

	h := copyHubTemplate(t, verbsDriverStrandRegistration)
	worktree := h.PairCodeWorktree(verbsDriverStrandSlug)

	loc, err := lymcwd.Resolve(worktree)
	if err != nil {
		t.Fatalf("lymcwd.Resolve(%s): %v", worktree, err)
	}
	startEnv := append(append([]string{verbsStubClaudeEnv + "=" + stubPath}, skipWalkPush...), loggedInAccountEnv(t)...)
	registerBootstrapTeardown(t, loc, worktree)
	seedLLMDriver(t, loc)

	eng := probeReedEngine(t, loc)

	// (1) a first bootstrap leaves exactly one strand under the driver name, live.
	// A start refuses a provider that never becomes ready, so each exit code check catches a readiness regression.
	firstOut, firstExit, err := runLoomCLIWithEnvNoFatal(exe, worktree, startEnv, loomStartTimeout, "loom", "start")
	if err != nil {
		t.Fatalf("first loom start: %v; output: %s", err, firstOut)
	}
	if firstExit != 0 {
		t.Fatalf("first loom start exited %d; want 0 -- output: %s", firstExit, firstOut)
	}
	strand, found := driverStrand(t, eng)
	if !found || !strand.Live {
		t.Fatalf("driver strand after the first bootstrap = (found=%v live=%v); want a live strand", found, found && strand.Live)
	}
	if count := driverStrandCount(t, eng); count != 1 {
		t.Fatalf("driver strands after the first bootstrap = %d; want exactly 1", count)
	}
	if count := statusStrandCount(t, eng, statusStrandDisplayName); count != 1 {
		t.Fatalf("status strands after the first bootstrap = %d; want exactly 1 -- an llm-seeded start ensures the status strand", count)
	}
	if count := statusStrandCount(t, eng, "loom-operator"); count != 0 {
		t.Errorf("loom-operator strands after start = %d; want 0 -- Selvage is the operator's terminal, not a strand", count)
	}

	// (2) a second bootstrap while the first driver's pane is still alive must leave exactly one
	// strand and must not touch the live pane the first bootstrap already spawned.
	// Follow goes off first: a start that enters a run with a live driver is the path a parked run's resume takes,
	// and that path re-arms follow.
	setFollow(t, eng, "off")
	tmuxEnv, err := execkit.Command(tmuxPath, "-L", eng.Socket(), "display-message", "-p", "-t", "="+eng.SessionName(), "#{socket_path},#{pid},0").Output()
	if err != nil {
		t.Fatalf("read reed's server identity: %v", err)
	}
	clientsBefore := reedAttachedClients(t, tmuxPath, eng)
	// The subprocess alone gets the variable, so the test stays parallel.
	// $TMUX naming reed's own server is the case that would switch the caller's client.
	// The smoke run has no TTY, so a start that still attached would exit non-zero.
	secondEnv := append(append([]string{}, startEnv...), "TMUX="+strings.TrimSpace(string(tmuxEnv)))
	secondOut, secondExit, err := runLoomCLIWithEnvNoFatal(exe, worktree, secondEnv, loomStartTimeout, "loom", "start")
	if err != nil {
		t.Fatalf("second loom start: %v; output: %s", err, secondOut)
	}
	if secondExit != 0 || !strings.Contains(secondOut, `"ok":true`) {
		t.Fatalf("second loom start exited %d; want 0 with an ok envelope -- output: %s", secondExit, secondOut)
	}
	if clientsAfter := reedAttachedClients(t, tmuxPath, eng); strings.Join(clientsAfter, ",") != strings.Join(clientsBefore, ",") {
		t.Errorf("reed session's attached clients = %v after start inside its server; want %v unchanged", clientsAfter, clientsBefore)
	}
	if count := driverStrandCount(t, eng); count != 1 {
		t.Fatalf("driver strands after the second bootstrap = %d; want exactly 1 -- a do-not-spawn verdict must leave reed holding one strand, not two", count)
	}
	if count := statusStrandCount(t, eng, statusStrandDisplayName); count != 1 {
		t.Fatalf("status strands after the second bootstrap = %d; want exactly 1 -- an llm-seeded start ensures the status strand", count)
	}
	strand, found = driverStrand(t, eng)
	if !found || !strand.Live {
		t.Fatalf("driver strand after the second bootstrap = (found=%v live=%v); want it still live and untouched by the second bootstrap's own no-op", found, found && strand.Live)
	}
	if got := readFollow(t, eng); got != "on" {
		t.Errorf("@lym_follow after the second bootstrap = %q; want on", got)
	}
	if got, want := windowID(t, eng, "="+eng.SessionName()+":"), windowID(t, eng, strand.PaneID); got != want {
		t.Errorf("current window after the second bootstrap = %s; want the live driver strand's window %s, the newest live agent", got, want)
	}

	// The stub process runs inside the pane's shell (see the file-level doc comment),
	// so its finishing leaves the shell alive and the pane reported live indefinitely.
	// Only killing the pane produces the dead-but-tracked corpse that the third bootstrap must remove.
	if err := execkit.Command(tmuxPath, "-L", eng.Socket(), "kill-pane", "-t", strand.PaneID).Run(); err != nil {
		t.Fatalf("kill-pane %s: %v", strand.PaneID, err)
	}
	waitDriverStrandDead(t, eng, 10*time.Second)

	// (3) a third bootstrap removes the dead entry and relaunches, never leaving a corpse beside a live pane.
	// The strand count tells that from a second add, since reed's add has no upsert.
	// It runs promptly after the pane's kill on purpose, to relaunch within one second of the corpse's removal:
	// the random suffix of a stop report's name exists for that case,
	// since two report paths composed in the same clock second would otherwise collide.
	thirdOut, thirdExit, err := runLoomCLIWithEnvNoFatal(exe, worktree, startEnv, loomStartTimeout, "loom", "start")
	if err != nil {
		t.Fatalf("third loom start: %v; output: %s", err, thirdOut)
	}
	if thirdExit != 0 {
		t.Fatalf("third loom start exited %d; want 0 -- output: %s", thirdExit, thirdOut)
	}
	if count := driverStrandCount(t, eng); count != 1 {
		t.Fatalf("driver strands after the third bootstrap = %d; want exactly 1 -- corpse removal must replace the dead entry, never add a second one beside it", count)
	}
	if count := statusStrandCount(t, eng, statusStrandDisplayName); count != 1 {
		t.Fatalf("status strands after the third bootstrap = %d; want exactly 1 -- an llm-seeded start ensures the status strand", count)
	}
}
