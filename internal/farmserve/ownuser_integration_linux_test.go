// ownuser_integration_linux_test.go starts a built farm server in own-user mode, as the test's own user.
// It reads what a peer's run reaches there and what the server keeps of a peer.
// It also reads what a machine that lacks the mode's needs is told.

package farmserve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/peerengine"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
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
	return filepath.Join(m.stateDir(), lymdirs.OwnFarmInstallDirName)
}

// start starts the machine's own-user server, whose standard error goes to the test's log when the test fails.
func (m ownUserMachine) start(t *testing.T) *exec.Cmd {
	t.Helper()
	stderr := &bytes.Buffer{}
	// Registered before the start, so it runs once the server has ended and nothing writes the buffer.
	t.Cleanup(func() {
		if t.Failed() {
			log, _ := os.ReadFile(filepath.Join(m.installDir(), lymdirs.FarmLogName))
			t.Logf("own-user server stderr:\n%s\nlog:\n%s", stderr, log)
		}
	})
	argv := slices.Concat(
		[]string{"env", "HOME=" + m.home, "LYM_STATE_HOME=" + m.stateHome, operatorSecret, m.binary}, OwnUserServeArgs(),
		[]string{farmwire.SlotsFlag, "1", "-test-root", t.TempDir(), "-test-bound", "1"}, m.probeFlags)
	return lymbin.StartUnprivilegedFarm(t, argv, nil, stderr)
}

func TestOwnUserServerConfinesAPeersRun(t *testing.T) {
	tiergate.Require(t, 1)
	farmkit.SkipInsideFarmRun(t, "a farm run may map no subordinate id")
	t.Parallel()
	account, ids := requireSubordinateIDs(t)
	identity, _ := ids.identityAt(0)
	m := ownUserMachine{
		binary: lymbin.InstallFarm(t, lymbin.Build(t)), home: t.TempDir(), stateHome: t.TempDir(), probeFlags: farmkit.ProbeFlags(t),
	}
	stores := filepath.Join(m.installDir(), lymdirs.OwnFarmStoresDirName)
	// The caches belong to a subordinate id, so a test that fails before the server removes them leaves them to this.
	t.Cleanup(func() {
		if out, err := exec.Command("unshare", "--map-auto", "--map-root-user", "rm", "-rf", stores).CombinedOutput(); err != nil {
			t.Errorf("remove the peers' caches: %v: %s", err, out)
		}
	})
	homeFile, outsideFile := filepath.Join(m.home, "key"), filepath.Join(t.TempDir(), "key")
	mustDo(t, os.WriteFile(homeFile, []byte("secret"), 0o644))
	mustDo(t, os.WriteFile(outsideFile, []byte("secret"), 0o600))
	// A distribution the machine keeps, whose program says that the run reached it.
	const version = "go1.99.0"
	program := filepath.Join(m.stateDir(), lymdirs.OwnFarmToolchainDirName, lymdirs.FarmToolchainDirName("go"), version, "bin", "go")
	mustDo(t, os.MkdirAll(filepath.Dir(program), 0o755))
	lymbin.CopyExecutable(t, "/bin/true", program)
	farmkit.WriteSenderRecord(t, m.stateDir(), peerengine.Peer{
		Name: farmkit.Peer, Mode: peerengine.ModeNone, Hubs: []peerengine.AcceptedHub{{Origin: farmkit.Origin}}, Slots: 1,
	})
	listener, _ := farmkit.StartOnFreePort(t, farmkit.ShortPaths(t))
	pairing, err := farmwire.DecodePairing(bytes.NewReader(farmkit.Pairing(t, farmkit.Token, m.installDir(), listener.Addr)))
	mustDo(t, err)
	mustDo(t, storePairing(m.installDir(), pairing))
	server := m.start(t)
	farmkit.WaitState(t, listener.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })

	statusDir := filepath.Join(m.stateDir(), lymdirs.OwnFarmStatusDirName)
	if _, serving, err := ReadPeerRuns(statusDir); err != nil || !serving {
		t.Errorf("ReadPeerRuns() = serving %v, %v; want the record of the live server", serving, err)
	}
	if info, err := os.Stat(statusDir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the status directory = %v, %v; want mode 0700", info, err)
	}

	// run runs script in a run of its own lease and returns the `key=value` lines it printed.
	run := func(script ...string) map[string]string {
		t.Helper()
		lease := leaseThrough(t, listener.Paths)
		request := commandRequest(lease.Answer().Tree, strings.Join(script, "\n"))
		request.Toolchain.Version = version
		request.TimeoutSeconds = 60
		var output bytes.Buffer
		result, ok, err := lease.Run(context.Background(), request, noTree, &output)
		if err != nil || !ok || result.Refusal != "" {
			t.Fatalf("Run() = %+v, %v, %v; want a result\n%s", result, ok, err, output.String())
		}
		mustDo(t, lease.Release())
		facts := map[string]string{"run": filepath.Base(filepath.Dir(lease.Answer().Tree))}
		for line := range strings.Lines(output.String()) {
			if key, value, found := strings.Cut(strings.TrimSuffix(line, "\n"), "="); found {
				facts[key] = value
			}
		}
		return facts
	}
	readable := func(key, path string) string {
		return fmt.Sprintf(`if cat '%s' >/dev/null 2>&1; then echo %s=read; else echo %s=refused; fi`, path, key, key)
	}

	got := run(
		`echo "ids=$(id -u):$(id -g):$(id -G)"`,
		readable("home-file", homeFile), readable("outside-file", outsideFile), readable("system-file", "/etc/passwd"),
		readable("status-record", filepath.Join(statusDir, lymdirs.FarmStatusRecordName)),
		// An emptied home lists as empty, where a home that its mode alone closes refuses to be listed.
		`if names=$(ls -A '`+account.HomeDir+`'); then echo "account-home=[$names]"; fi`,
		`echo "install=$(ls -A '`+lymdirs.OwnFarmInstallMount+`')"`,
		`echo "ramroot=$(LC_ALL=C ls -A '`+lymdirs.FarmRAMRootDir+`' | tr '\n' ' ')"`,
		`echo "secrets=$(cat /proc/1/environ /proc/$PPID/environ | tr '\0' '\n' | grep -c OPERATOR_SECRET)"`,
		`echo "capeff=$(awk '/^CapEff:/ { print $2 }' /proc/self/status)"`,
		`if touch made; then echo tree=writable; fi`,
		`if go; then echo toolchain=ran; fi`,
		`if head -c 2097152 /dev/zero >"$GOCACHE/blob"; then echo cache=writable; fi`,
	)

	seen := append(sharedDirNames(), got["run"])
	slices.Sort(seen)
	want := map[string]string{
		"ids":           fmt.Sprintf("%d:%d:%d", identity.uid, identity.gid, identity.gid),
		"status-record": "refused", "home-file": "refused", "outside-file": "refused", "system-file": "read", "account-home": "[]", "install": "",
		"ramroot": strings.Join(seen, " ") + " ", "secrets": "0", "capeff": "0000000000000000",
		"tree": "writable", "toolchain": "ran", "cache": "writable",
	}
	for key, value := range want {
		if found, ok := got[key]; !ok || found != value {
			t.Errorf("%s = %q (printed %v); want %q", key, found, ok, value)
		}
	}
	if uid, err := ownerOf(filepath.Join(stores, farmkit.Peer)); err != nil || uid != identity.uid {
		t.Errorf("the owner of the peer's caches = %d, %v; want its identity %d", uid, err, identity.uid)
	}
	// The blob passes the caches' bound, so the next grant trims it, which takes the peer's identity.
	if got := run(`if [ -e "$GOCACHE/blob" ]; then echo blob=kept; else echo blob=trimmed; fi`); got["blob"] != "trimmed" {
		t.Errorf("the build cache's blob at the second run = %q; want it trimmed", got["blob"])
	}

	// The operator's user cannot remove what a subordinate id owns, so the server's next start does for a revoked peer.
	mustDo(t, server.Process.Signal(syscall.SIGTERM))
	if err := server.Wait(); err != nil {
		t.Errorf("the server ended with %v after a SIGTERM; want exit 0", err)
	}
	farmkit.WriteSenderRecord(t, m.stateDir())
	m.start(t)
	waitUntil(t, "the removal of the revoked peer's caches and pairings", func() bool {
		_, storesErr := os.Lstat(filepath.Join(stores, farmkit.Peer))
		_, pairingsErr := os.Lstat(filepath.Join(pairingsDir(m.installDir()), farmkit.Peer))
		return errors.Is(storesErr, fs.ErrNotExist) && errors.Is(pairingsErr, fs.ErrNotExist)
	})
}

func TestOwnUserModeRefusesAMachineThatLacksItsNeeds(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	binary := lymbin.InstallFarm(t, lymbin.Build(t))
	ranges, none := filepath.Join(t.TempDir(), "ranges"), filepath.Join(t.TempDir(), "none")
	mustDo(t, os.WriteFile(ranges, fmt.Appendf(nil, "%d:100000:65536\n", os.Getuid()), 0o644))
	mustDo(t, os.WriteFile(none, nil, 0o644))
	tests := []struct {
		name string
		// ahead are the arguments ahead of the server's command line.
		ahead []string
		// ids is the file the subordinate ranges are read from.
		ids   string
		start func(testing.TB, []string, []byte, *bytes.Buffer) *exec.Cmd
		// wantCause is the cause the refusal names ahead of what to check.
		wantCause string
	}{
		{
			// The limit is lowered in a user namespace of the test's, so the kernel refuses every one below it.
			"NoUnprivilegedUserNamespaces", []string{"sh", "-c", `echo 0 >/proc/sys/user/max_user_namespaces && exec "$@"`, "sh"}, ranges,
			func(tb testing.TB, argv []string, stdin []byte, stderr *bytes.Buffer) *exec.Cmd {
				return lymbin.StartFarm(tb, argv, stdin, stderr)
			}, "a user namespace was refused",
		},
		{"NoSubordinateRange", nil, none, unprivileged, "no subordinate range"},
		{"NoUIDMapPackage", []string{"env", "PATH=" + t.TempDir()}, ranges, unprivileged, "find " + uidMapProgram},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			argv := slices.Concat(tt.ahead, []string{"/usr/bin/env", "HOME=" + home, "LYM_STATE_HOME=" + home, binary}, OwnUserServeArgs(),
				[]string{"-test-root", t.TempDir(), "-test-subuid", tt.ids, "-test-subgid", tt.ids}, farmkit.ProbeFlags(t))
			var stderr bytes.Buffer

			err := tt.start(t, argv, nil, &stderr).Wait()

			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != farmwire.ProbeMachineExit {
				t.Errorf("lym farm serve -own-user = %v; want exit %d\n%s", err, farmwire.ProbeMachineExit, stderr.String())
			}
			for _, named := range []string{
				tt.wantCause, "kernel.unprivileged_userns_clone", "kernel.apparmor_restrict_unprivileged_userns",
				"/etc/subuid", "/etc/subgid", "newuidmap", "newgidmap", "uidmap package",
			} {
				if !strings.Contains(stderr.String(), named) {
					t.Errorf("the refusal = %q; want it to name %q", stderr.String(), named)
				}
			}
		})
	}
}

// unprivileged starts argv as the test's own user with no capability.
func unprivileged(tb testing.TB, argv []string, stdin []byte, stderr *bytes.Buffer) *exec.Cmd {
	return lymbin.StartUnprivilegedFarm(tb, argv, stdin, stderr)
}
