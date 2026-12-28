// ownuser_integration_linux_test.go starts an installed farm server in own-user mode, as the test's own user.
// It reads what a peer's run reaches there.
// It also reads what a machine that cannot start a runner is told.

package farmserve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// operatorSecret is an entry of the server's environment that no run may read.
const operatorSecret = "OPERATOR_SECRET=hunter2"

// requireSubordinateIDs returns the test user's account and subordinate ids.
// It skips the test, naming what the host lacks, where this process can map none.
func requireSubordinateIDs(t *testing.T) (*user.User, SubordinateIDs) {
	t.Helper()
	account, err := user.Current()
	mustDo(t, err)
	ids, err := IDFiles{}.Read(account.Username, os.Getuid())
	if err != nil {
		t.Skipf("the test's user has no subordinate ids: %v", err)
	}
	for _, program := range []string{uidMapProgram, gidMapProgram} {
		if _, err := exec.LookPath(program); err != nil {
			t.Skipf("the host lacks %s of the uidmap package", program)
		}
	}
	if bound, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0); err != nil || bound != 0 {
		t.Skip("the test runs with no_new_privs set, under which newuidmap maps no subordinate id")
	}
	return account, ids
}

// ownUserMachine is a machine whose operator serves one peer in own-user mode.
type ownUserMachine struct {
	binary, home, stateHome string
	probeFlags              []string
}

// stateDir is the machine's per-user lym state directory.
func (m ownUserMachine) stateDir() string { return filepath.Join(m.stateHome, "lym") }

// installDir is the server's install directory as the host sees it.
func (m ownUserMachine) installDir() string {
	return filepath.Join(m.stateDir(), netdirs.OwnFarmInstallDirName)
}

// start starts the machine's own-user server, whose standard error goes to the test's log when the test fails.
func (m ownUserMachine) start(t *testing.T) *exec.Cmd {
	t.Helper()
	stderr := &bytes.Buffer{}
	// Registered before the start, so it runs once the server has ended and nothing writes the buffer.
	t.Cleanup(func() {
		if t.Failed() {
			log, _ := os.ReadFile(filepath.Join(m.installDir(), netdirs.FarmLogName))
			t.Logf("own-user server stderr:\n%s\nlog:\n%s", stderr, log)
		}
	})
	argv := slices.Concat(
		[]string{"env", "HOME=" + m.home, "LYM_STATE_HOME=" + m.stateHome, operatorSecret, m.binary}, OwnUserServeArgs(),
		[]string{"-test-root", t.TempDir(), "-test-bound", "1"}, m.probeFlags)
	return farmstart.StartUnprivilegedFarm(t, argv, stderr)
}

func TestOwnUserServerConfinesAPeersRun(t *testing.T) {
	tiercheck.Require(t, 1)
	farmkit.SkipInsideFarmRun(t, "a farm run may map no subordinate id")
	t.Parallel()
	account, ids := requireSubordinateIDs(t)
	identity, _ := ids.identityAt(0)
	// Swap is on, and the cgroup of the unit the server runs in keeps it out of it.
	cgroups := farmkit.WriteCgroups(t, "0", "cpu memory pids")
	m := ownUserMachine{
		binary: farmstart.Install(t), home: t.TempDir(), stateHome: farmkit.ShortDir(t),
		probeFlags: append(farmkit.ProbeFlags(t),
			"-test-swaps", farmkit.Probes(t).NeveSwaps, "-test-cgroup", cgroups.Listing, "-test-cgroup-root", cgroups.Root),
	}
	stores := filepath.Join(m.installDir(), netdirs.OwnFarmStoresDirName)
	disk := filepath.Join(m.installDir(), netdirs.FarmDiskRootDirName)
	// The peers' files belong to a subordinate id, so a test that fails before the server removes them leaves them to this.
	t.Cleanup(func() {
		if out, err := exec.Command("unshare", "--map-auto", "--map-root-user", "rm", "-rf", stores, disk).CombinedOutput(); err != nil {
			t.Errorf("remove the peers' files: %v: %s", err, out)
		}
	})
	// A distribution the machine keeps, which the run asks for.
	const version = "go1.99.0"
	program := filepath.Join(m.stateDir(), netdirs.OwnFarmToolchainDirName, netdirs.FarmToolchainDirName("go"), version, "bin", "go")
	mustDo(t, os.MkdirAll(filepath.Dir(program), 0o755))
	farmstart.CopyExecutable(t, "/bin/true", program)
	farmkit.WriteSenderRecord(t, m.stateDir(), peerengine.Peer{
		Name: farmkit.Peer, Mode: peerengine.ModeNone, Hubs: []peerengine.AcceptedHub{{Origin: farmkit.Origin}},
	})
	listener, _ := farmkit.Listen(t, farmkit.ShortPaths(t))
	// The probe that a start through the unit runs first, outside the unit's cgroup.
	probe := slices.Concat([]string{farmwire.FarmCommand, probeMode, OwnUserFlag, AheadOfUnitFlag, "-test-root", t.TempDir()}, m.probeFlags)
	env := []string{"HOME=" + m.home, "LYM_STATE_HOME=" + m.stateHome}
	if _, stderr, code, err := farmstart.Run(m.binary, m.home, env, farmServerBound, probe...); err != nil || code != 0 {
		t.Fatalf("lym farm --probe -own-user -ahead-of-unit = exit %d, %v; want exit 0\n%s", code, err, stderr)
	}
	m.start(t)
	statusDir := filepath.Join(m.stateDir(), netdirs.OwnFarmStatusDirName)
	farmkit.Carry(t, listener.Paths.Farms, serverAt(statusDir), farmkit.Pairing(farmkit.Token))
	farmkit.WaitState(t, listener.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })

	// A record that is not there would read as refused, mask or no mask.
	if status, err := ReadPeerStatus(statusDir); err != nil || !status.Serving {
		t.Fatalf("ReadPeerStatus() = %+v, %v; want the record of the live server", status, err)
	}

	lease := farmkit.LeaseIn(t, listener.Paths, farmwire.StorageDisk)
	script := []string{
		// The temporary files of a run on disk lie in the RAM root, on another device than its tree.
		`if touch "$TMPDIR/made" && [ "$(stat -c %d "$TMPDIR")" != "$(stat -c %d .)" ]; then echo temp=in-ram; fi`,
		`echo "ids=$(id -u):$(id -g):$(id -G)"`,
		`if cat '` + filepath.Join(statusDir, netdirs.FarmStatusRecordName) + `' >/dev/null 2>&1; then echo status-record=read; else echo status-record=refused; fi`,
		// An emptied home lists as empty, where a home that its mode alone closes refuses to be listed.
		`if names=$(ls -A '` + account.HomeDir + `'); then echo "account-home=[$names]"; fi`,
		`echo "secrets=$(cat /proc/1/environ /proc/$PPID/environ | tr '\0' '\n' | grep -c OPERATOR_SECRET)"`,
	}
	request := farmkit.CommandRequest(lease.Answer().Tree, strings.Join(script, "\n"))
	request.Toolchain.Version = version
	request.TimeoutSeconds = 60
	var output bytes.Buffer
	result, ok, err := lease.Run(context.Background(), request, farmkit.NoTree, &output)
	if err != nil || !ok || result.Refusal != "" {
		t.Fatalf("Run() = %+v, %v, %v; want a result\n%s", result, ok, err, output.String())
	}
	got := map[string]string{}
	for line := range strings.Lines(output.String()) {
		if key, value, found := strings.Cut(strings.TrimSuffix(line, "\n"), "="); found {
			got[key] = value
		}
	}
	want := map[string]string{
		"ids":           fmt.Sprintf("%d:%d:%d", identity.uid, identity.gid, identity.gid),
		"status-record": "refused", "account-home": "[]", "secrets": "0", "temp": "in-ram",
	}
	for key, value := range want {
		if found, ok := got[key]; !ok || found != value {
			t.Errorf("%s = %q (printed %v); want %q", key, found, ok, value)
		}
	}
}

func TestOwnUserModeRefusesAMachineThatLacksItsNeeds(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	ids := filepath.Join(t.TempDir(), "ranges")
	mustDo(t, os.WriteFile(ids, fmt.Appendf(nil, "%d:100000:65536\n", os.Getuid()), 0o644))
	home := t.TempDir()
	// The limit is lowered in a user namespace of the test's, so the kernel refuses every one below it.
	argv := slices.Concat(
		[]string{"sh", "-c", `echo 0 >/proc/sys/user/max_user_namespaces && exec "$@"`, "sh"},
		[]string{"/usr/bin/env", "HOME=" + home, "LYM_STATE_HOME=" + home, farmstart.Install(t)}, OwnUserServeArgs(),
		[]string{"-test-root", t.TempDir(), "-test-subuid", ids, "-test-subgid", ids}, farmkit.ProbeFlags(t))
	var stderr bytes.Buffer

	err := farmstart.StartFarm(t, argv, &stderr).Wait()

	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != farmwire.ProbeMachineExit {
		t.Errorf("lym farm serve -own-user = %v; want exit %d\n%s", err, farmwire.ProbeMachineExit, stderr.String())
	}
	if !strings.Contains(stderr.String(), "a user namespace was refused") {
		t.Errorf("the refusal = %q; want it to name the refused user namespace", stderr.String())
	}
}
