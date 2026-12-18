// farmlink_integration_linux_test.go checks the relay an own-user runner reaches a sender's hub through.
// The runner is a built farm server in own-user mode, and the sender is a farm rig's hub.

package gatecli

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/sshkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

const (
	// linkRunnerName is the machine name the sender's record gives the own-user runner.
	linkRunnerName = "osl46"
	// linkSenderSSH is the destination the runner's record gives the sender, which the stand-in for sshd ignores.
	linkSenderSSH = "ssh://operator@127.0.0.1:2222"
	// linkHubsRecheck is the wait between the runner's asks of the sender for its hubs.
	linkHubsRecheck = "1s"
)

// requireSubordinateIDs skips the test, naming what the host lacks, where this process can map no subordinate id.
func requireSubordinateIDs(t *testing.T) {
	t.Helper()
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (farmserve.IDFiles{}).Read(account.Username, os.Getuid()); err != nil {
		t.Skipf("the test's user has no subordinate ids: %v", err)
	}
	for _, program := range []string{"newuidmap", "newgidmap"} {
		if _, err := exec.LookPath(program); err != nil {
			t.Skipf("the host lacks %s of the uidmap package", program)
		}
	}
	if bound, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0); err != nil || bound != 0 {
		t.Skip("the test runs with no_new_privs set, under which newuidmap maps no subordinate id")
	}
}

// TestAnOwnUserRunnerTakesRunsOverThePeerLink drives a sender's hub and an own-user runner through the peer link.
// The sender refuses the hub until its gate.farm.peers names the runner.
// The runner starts before any hub names it, so only a later ask for the sender's hubs finds the hub.
// A pairing with no --ssh readies the sender's listener alone, and the runner connects to it over the sender's relay.
// A tier run sent to the runner passes there.
// Once the sender revokes the runner, its key line is gone and the relay refuses a new session.
//
//lym:only finalize
func TestAnOwnUserRunnerTakesRunsOverThePeerLink(t *testing.T) {
	tiergate.Require(t, 1)
	farmkit.SkipInsideFarmRun(t, "a farm run may map no subordinate id")
	t.Parallel()
	requireSubordinateIDs(t)
	rig := newFarmRig(t)
	senderHome := t.TempDir()
	senderState := filepath.Join(rig.stateHome, "lym")
	senderCall := callEnv("HOME="+senderHome, rig.stateHomeEntry())

	// The sender's hub is on the machine's record of hubs, and its record approves the runner as an own-user server.
	rig.listen(t)
	registry, err := hubregistry.Open(senderState)
	if err != nil {
		t.Fatal(err)
	}
	entry := hubregistry.Entry{HubPath: rig.hub.Location.HubPath, Shortname: hubforge.TestShortname, RecordedAt: time.Now()}
	if err := registry.Record(entry); err != nil {
		t.Fatal(err)
	}
	writeSenderRecord(t, rig.stateHome, peerengine.Peer{Name: linkRunnerName, Mode: peerengine.ModeOwnUser, Slots: 1})
	asked := func(command string) (string, int) {
		t.Helper()
		env := slices.Concat(senderCall, []string{
			peerengine.OriginalCommandEnv + "=" + command, peerengine.ConnectionEnv + "=127.0.0.1 1 127.0.0.1 22",
		})
		out, code, err := lymbin.RunWithEnv(rig.lym, rig.prime, env, time.Minute, "peer", "link", linkRunnerName)
		if err != nil {
			t.Fatalf("peer link: %v", err)
		}
		return out, code
	}
	hubCommand := peerengine.LinkHub + " " + hubforge.TestShortname
	if out, code := asked(hubCommand); code == 0 || !strings.Contains(out, gateslot.FarmPeersKeyName()) {
		t.Errorf("peer link %q while gate.farm.peers names no peer = exit %d, %s; want a refusal naming %s",
			hubCommand, code, out, gateslot.FarmPeersKeyName())
	}

	// The runner reaches the sender through a stand-in for sshd that runs the sender's forced command.
	installedSSH, err := exec.LookPath(sshProgram)
	if err != nil {
		t.Fatal(err)
	}
	// The stand-in starts the forced command inside the runner's user namespace, as sshd never does.
	// A listener the relay started there could not read the gate call's namespaces and would take it for a tented one,
	// so a hub's session waits for the listener the pairing starts.
	relayGate := filepath.Join(t.TempDir(), "relay-go")
	const holdHubSession = `case "$SSH_ORIGINAL_COMMAND" in hub\ *) until [ -e "$1" ]; do sleep 1; done;; esac; shift; exec "$@"`
	forced := sshkit.ForcedCommand(t, installedSSH, slices.Concat(
		[]string{"sh", "-c", holdHubSession, "hold", relayGate, "env"}, senderCall, []string{rig.lym, "peer", "link", linkRunnerName})...)
	origin, err := fabricengine.HubOriginURL(rig.hub.Location.HubPath)
	if err != nil {
		t.Fatal(err)
	}
	runnerHome, runnerStateHome := t.TempDir(), t.TempDir()
	runnerState := filepath.Join(runnerStateHome, "lym")
	farmkit.WriteSenderRecord(t, runnerState, peerengine.Peer{
		Name: rig.machine, SSH: linkSenderSSH, Mode: peerengine.ModeNone, Slots: 1,
		Hubs: []peerengine.AcceptedHub{{Origin: peerengine.StripOriginCredentials(origin)}},
	})
	installDir := filepath.Join(runnerState, lymdirs.OwnFarmInstallDirName)
	stores := filepath.Join(installDir, lymdirs.OwnFarmStoresDirName)
	// The caches belong to a subordinate id, so a test that fails before the server removes them leaves them to this.
	t.Cleanup(func() {
		if out, err := execkit.Command("unshare", "--map-auto", "--map-root-user", "rm", "-rf", stores).CombinedOutput(); err != nil {
			t.Errorf("remove the peers' caches: %v: %s", err, out)
		}
	})
	stderr, readStderr := captureStderr(t)
	t.Cleanup(func() {
		if t.Failed() {
			log, _ := os.ReadFile(filepath.Join(installDir, lymdirs.FarmLogName))
			t.Logf("own-user runner stderr:\n%s\nlog:\n%s", readStderr(), log)
		}
	})
	argv := slices.Concat(
		[]string{
			"env", "HOME=" + runnerHome, standalonestate.StateHomeEnv + "=" + runnerStateHome, forced,
			lymbin.InstallFarm(t, lymbin.Build(t)),
		},
		farmserve.OwnUserServeArgs(),
		[]string{
			"-test-root", newFarmTestRoot(t), "-test-bound", "1",
			"-test-backoff", farmTestWait, "-test-hubs-recheck", linkHubsRecheck,
		},
		farmkit.ProbeFlagsWithPolicy(t, farmkit.PolicyFile(t, farmkit.PeerPolicy(1))),
	)
	lymbin.StartUnprivilegedFarm(t, argv, nil, stderr)
	pidFile := filepath.Join(installDir, lymdirs.FarmServerPidName)
	eventuallyAt(t, "the runner serves", pidFile, func() bool {
		_, err := os.Stat(pidFile)
		return err == nil
	})

	// The hub names the runner only now, and a pairing that names no --ssh asks nothing of a farm machine's sshd.
	setGateKey(t, rig.hub, configengine.LayerMachine, gateslot.FarmPeersKey, "["+linkRunnerName+"]")
	pairEnv := []string{"HOME=" + senderHome, farmWaitEnv, rig.stateHomeEntry()}
	out, code, err := lymbin.RunWithEnv(rig.lym, rig.prime, pairEnv, farmCallBound, "gate", "farm", "pair")
	if err != nil || code != 0 || strings.Contains(out, "setup script") {
		t.Fatalf("gate farm pair = exit %d, %v, %s; want a listener readied and no setup script named", code, err, out)
	}
	if err := os.WriteFile(relayGate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rig.awaitState(t, "the runner connects over the relay", func(s farmlisten.State) bool { return len(s.Farms) == 1 })

	before := len(rig.records(t))
	output := rig.mustGate(t, 0, "--tier", "0", "--no-carry", "--"+hostFlag, beamsetting.GateHostFarm)
	records := rig.records(t)
	if len(records) != before+1 || records[before].Host != rig.machine {
		t.Errorf("gate call = %d run records, the last on %q; want one more than %d, on the runner %q, output %s",
			len(records), records[len(records)-1].Host, before, rig.machine, output)
	}

	// The relay's key line is the sender's way of letting the runner in, and a revoke takes it away with the approval.
	dirs := peerengine.Dirs{
		State: senderState, PolicyFile: filepath.Join(t.TempDir(), "policy"), Lym: rig.lym,
		AuthorizedKeys: filepath.Join(senderHome, ".ssh", "authorized_keys"), Path: os.Getenv("PATH"),
	}
	if err := peerengine.SyncLinkLine(dirs, linkRunnerName); err != nil {
		t.Fatal(err)
	}
	if held, err := peerengine.HasLinkLine(dirs, linkRunnerName); err != nil || !held {
		t.Fatalf("HasLinkLine() = %v, %v after SyncLinkLine; want the runner's line", held, err)
	}
	out, code, err = lymbin.RunWithEnv(rig.lym, rig.prime, senderCall, time.Minute, "peer", "revoke", linkRunnerName)
	if err != nil || code != 0 {
		t.Fatalf("peer revoke = exit %d, %v, %s", code, err, out)
	}
	if held, err := peerengine.HasLinkLine(dirs, linkRunnerName); err != nil || held {
		t.Errorf("HasLinkLine() = %v, %v after the revoke; want no line", held, err)
	}
	if out, code := asked(peerengine.LinkHubs); code == 0 || !strings.Contains(out, "does not approve") {
		t.Errorf("peer link %q after the revoke = exit %d, %s; want a refusal that the record does not approve the runner",
			peerengine.LinkHubs, code, out)
	}
}
