// farmrun_integration_linux_test.go runs `lym gate test` against a real listener and farm server.
// The listener's life cycle, from its first start to its replacement, has a hub and a farm of its own.
// The other flows run on two more hubs and farms, side by side, each running its flows in turn.
// One takes the flows that place, lease and end runs.
// Among them are the farm's status while a call waits and a stalled client,
// and its last flows cut the server and lose the listener.
// The other takes the flows that check a run against the worktree:
// a run that matches a local one, the worktree's files and the modules a farm lacks.
// The prime of each hub holds a fixture Go module.
// It also holds the rig the package's Linux farm tests build on.

package gatecli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/mod/sumdb/dirhash"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tenterkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

const (
	// farmCallBound bounds one `lym` call of these tests, a farm run's cold build included.
	farmCallBound = 5 * time.Minute
	// farmSocketLimit is the longest unix socket path the listener can listen on.
	farmSocketLimit = 107
)

// farmTestWait is the wait the flows give a listener's drain, a pair's wait for that drain and a farm server's redial.
// It stands in place of their production waits, which start at a second and double while nothing changes.
const farmTestWait = "1s"

// farmWaitEnv is the environment entry that gives a listener a call starts, and a pair's wait for a drain, farmTestWait.
var farmWaitEnv = farmlisten.TestWaitEnv + "=" + farmTestWait

// farmSharedDir is a directory the non-root farm servers of this test binary share, made on first use.
// It lies in the binary's run directory, which is removed after the run.
type farmSharedDir struct {
	// pattern is the directory's name pattern, as lymtemp.MkdirTemp takes it.
	pattern string
	once    sync.Once
	dir     string
	err     error
}

// path returns the directory, which the first call makes.
func (d *farmSharedDir) path(t testing.TB) string {
	t.Helper()
	d.once.Do(func() { d.dir, d.err = lymtemp.MkdirTemp(d.pattern) })
	if d.err != nil {
		t.Fatalf("make the farm servers' shared directory %s: %v", d.pattern, d.err)
	}
	return d.dir
}

// farmToolchains is the toolchain parent the farm servers of this test binary share,
// so the toolchain a listener sends a new farm is sent and unpacked once per binary, not once per server.
var farmToolchains = &farmSharedDir{pattern: "tc-"}

// farmCaches holds every language's caches for the farm servers of this test binary,
// so a server's run finds the builds and the modules or packages an earlier server's runs left.
var farmCaches = &farmSharedDir{pattern: "cc-"}

// sharedFarmFlags returns the serve flags that give a test server the toolchain parent this test binary's servers share.
// Unless ownCaches is set, they give it the binary's shared caches too.
func sharedFarmFlags(t testing.TB, ownCaches bool) []string {
	t.Helper()
	flags := []string{farmwire.TestToolchainsFlag, farmToolchains.path(t)}
	if !ownCaches {
		flags = append(flags, farmwire.TestCachesFlag, farmCaches.path(t))
	}
	return flags
}

// farmFixtureModule is the module file of the fixture, whose path is the one a linked build identity names.
const farmFixtureModule = "module github.com/Knatte18/loomyard\n\ngo 1.24\n"

// farmFixturePackage is the import path of the fixture's one package.
const farmFixturePackage = "github.com/Knatte18/loomyard/pkg"

// farmPassingTest is the fixture package's one passing test.
const farmPassingTest = "package pkg\n\nimport \"testing\"\n\nfunc TestPasses(t *testing.T) {}\n"

// farmRig is a hub, the `lym` its calls run and its farm server runs as, and the directory its farm server keeps runs in.
type farmRig struct {
	hub              *hubforge.Hub
	prime, lym, farm string
	// testRoot is the farm server's test root, and ramRoot its in-memory root below it.
	testRoot, ramRoot string
	paths             farmlisten.Paths
	machine           string
	// server is the farm server last started on the listener of port.
	server *exec.Cmd
	// port is the port of the paired listener that server dials.
	port int
	// ownCaches keeps the caches of the rig's farm servers unshared in their RAM roots.
	// A test that reads what a farm with empty caches lacks sets it.
	ownCaches bool
	// serverUmask, when set, is the umask in octal the rig's farm servers start under.
	// The test process keeps its own.
	serverUmask string
	// serverRuntimeDir, when set, is the XDG_RUNTIME_DIR the rig's farm servers start with.
	// The test process keeps its own.
	serverRuntimeDir string
	// listenerEnv holds environment entries the listener a pairing starts runs with, beside the pairing's own.
	listenerEnv []string
	// stateHome is the rig's own state home, where its pairing writes the record that approves the rig's farm peer.
	stateHome string
}

// rigPeerName is the machine name of the peer a farm rig's record approves.
const rigPeerName = farmkit.FarmPeer

// stateHomeEntry returns the environment entry that points a call at the rig's own state home.
func (r *farmRig) stateHomeEntry() string {
	return standalonestate.StateHomeEnv + "=" + r.stateHome
}

// shortDirTB is a testing.TB whose TempDir is dir.
// A hub copied under it keeps the listener's socket path short, which a directory named after the test would not.
type shortDirTB struct {
	testing.TB
	dir string
}

// TempDir implements testing.TB.
func (s shortDirTB) TempDir() string { return s.dir }

// newShortHub copies a hub into a short temp directory that is removed with the test.
func newShortHub(t *testing.T) *hubforge.Hub {
	t.Helper()
	dir, err := lymtemp.MkdirTemp("f-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove the hub directory: %v", err)
		}
	})
	h := hubforge.CopyHub(shortDirTB{TB: t, dir: dir}, hubforge.Shape{Anchor: "."})
	testmain.KillPushersOnCleanup(t, h.Path)
	return h
}

// newFarmRig builds the binaries and a hub whose gate config declares tier0 over ./pkg.
func newFarmRig(t *testing.T) *farmRig {
	t.Helper()
	holdHeavyTree(t, farmTreeUnits)
	farm := lymbin.InstallFarm(t, lymbin.Build(t))
	h := newShortHub(t)
	testRoot := newFarmTestRoot(t)
	machine, err := machinename.Name()
	if err != nil {
		t.Fatal(err)
	}
	rig := &farmRig{
		hub: h, prime: h.PrimeWorktree(), lym: farm, farm: farm, testRoot: testRoot,
		ramRoot: filepath.Join(testRoot, "ram"), paths: farmPaths(h.Location), machine: machine, stateHome: t.TempDir(),
	}
	if len(rig.paths.Socket) > farmSocketLimit {
		t.Fatalf("the listener socket path %s passes the limit of %d bytes", rig.paths.Socket, farmSocketLimit)
	}
	t.Cleanup(func() { rig.endListener(t) })
	rig.declareTier(t, "tier0", `command: "go test -json {targets}", all_targets: ./pkg`)
	rig.write(t, "go.mod", farmFixtureModule)
	rig.write(t, "pkg/p_test.go", farmPassingTest)
	return rig
}

// newFarmTestRoot makes a farm server's test root, which is removed with the test.
// Its path is short, since unix socket paths of a run lie below it.
func newFarmTestRoot(t *testing.T) string {
	t.Helper()
	testDir, err := lymtemp.MkdirTemp("t-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(testDir); err != nil {
			t.Errorf("remove the farm's test root: %v", err)
		}
	})
	testRoot, err := filepath.EvalSymlinks(testDir)
	if err != nil {
		t.Fatal(err)
	}
	return testRoot
}

// farmStatusDoc is the farm object of `lym gate status`.
type farmStatusDoc struct {
	Address   string `json:"address"`
	Live      bool   `json:"live"`
	BindCause string `json:"bind_cause"`
	Farms     []struct {
		Machine string `json:"machine"`
		Slots   int    `json:"slots"`
		BuildID string `json:"build_id"`
	} `json:"farms"`
	Up      bool   `json:"up"`
	Reason  string `json:"reason"`
	Slots   int    `json:"slots"`
	Holders []struct {
		Host            string `json:"host"`
		Worktree        string `json:"worktree"`
		Tier            string `json:"tier"`
		Started         string `json:"started"`
		ExpectedSeconds int    `json:"expected_seconds"`
	} `json:"holders"`
	Queue   int `json:"queue"`
	Refused *struct {
		Machine    string `json:"machine"`
		At         string `json:"at"`
		WayForward string `json:"way_forward"`
	} `json:"refused"`
}

// requireRefusal runs the `lym gate farm <leaf>` of bin in dir and checks that it refuses naming want.
func requireRefusal(t *testing.T, bin, dir, leaf, want string) {
	t.Helper()
	out, code, err := lymbin.Run(bin, dir, time.Minute, "gate", "farm", leaf)
	if err != nil {
		t.Fatal(err)
	}
	if code == 0 || !strings.Contains(out, want) {
		t.Errorf("gate farm %s in %s = exit %d, %s; want a refusal naming %q", leaf, dir, code, out, want)
	}
}

// farmStatusBound is how long a test waits for the listener's record or status to show what it waits for.
const farmStatusBound = 30 * time.Second

// waitFarmStatus runs `lym gate status` in dir until its farm object satisfies holds, and returns it.
// It runs the status again on each change to the state record or socket at paths, and once a second without one.
func waitFarmStatus(t *testing.T, bin, dir string, paths farmlisten.Paths, holds func(farmStatusDoc) bool) farmStatusDoc {
	t.Helper()
	var last string
	var status farmStatusDoc
	satisfied := func() bool {
		out, code, err := lymbin.Run(bin, dir, time.Minute, "gate", "status")
		if err != nil || code != 0 {
			t.Fatalf("gate status = exit %d, %v, %s", code, err, out)
		}
		last = out
		for line := range strings.Lines(out) {
			var envelope struct {
				Farm *farmStatusDoc `json:"farm"`
			}
			if json.Unmarshal([]byte(line), &envelope) == nil && envelope.Farm != nil {
				status = *envelope.Farm
				return holds(status)
			}
		}
		t.Logf("gate status output with no farm object: %s", last)
		return false
	}
	names := []string{filepath.Base(paths.State), filepath.Base(paths.Socket)}
	if !awaitChange(filepath.Dir(paths.State), names, farmStatusBound, satisfied) {
		t.Fatalf("timed out waiting for gate status to show what the test waits for; last output: %s", last)
	}
	return status
}

// freePort returns a port nothing listens on.
func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

// captureStderr returns a file a started process's stderr goes to, and a reader of what it holds so far.
func captureStderr(t *testing.T) (*os.File, func() string) {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return file, func() string {
		data, err := os.ReadFile(file.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

// endProcess sends cmd the signal and waits for it to exit.
func endProcess(t *testing.T, cmd *exec.Cmd, signal syscall.Signal) {
	t.Helper()
	if cmd.ProcessState != nil {
		return
	}
	if err := cmd.Process.Signal(signal); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("signal %d: %v", cmd.Process.Pid, err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Wait()
	}()
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Errorf("process %d did not exit", cmd.Process.Pid)
		_ = cmd.Process.Kill()
		<-done
	}
}

// reflectingClient sends the listener at address a challenge of its own and answers with the listener's own proof.
// The listener sends its challenge only once a peer's opening bytes have told it from a bootstrap request.
// It returns the error of the read that follows them.
func reflectingClient(t *testing.T, address string) error {
	t.Helper()
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(make([]byte, farmwire.ChallengeBytes)); err != nil {
		t.Fatalf("write to the listener: %v", err)
	}
	if _, err := io.ReadFull(conn, make([]byte, farmwire.ChallengeBytes)); err != nil {
		t.Fatalf("read the listener's challenge: %v", err)
	}
	// The proof is as long as a challenge.
	proof := make([]byte, farmwire.ChallengeBytes)
	if _, err := io.ReadFull(conn, proof); err != nil {
		t.Fatalf("read the listener's proof: %v", err)
	}
	if _, err := conn.Write(proof); err != nil {
		t.Fatalf("write to the listener: %v", err)
	}
	n, err := conn.Read(make([]byte, 1))
	if n != 0 {
		t.Errorf("the listener sent a frame to a client that reflected its proof")
	}
	return err
}

// flipConn is a net.Conn that, once armed, flips one byte of the next thing written to it.
type flipConn struct {
	net.Conn
	armed atomic.Bool
}

// Write implements net.Conn.
func (c *flipConn) Write(p []byte) (int, error) {
	if c.armed.CompareAndSwap(true, false) {
		p = bytes.Clone(p)
		p[len(p)-1] ^= 1
	}
	return c.Conn.Write(p)
}

// dotnetFarmRig is a farm rig whose prime holds the C# fixture, with the calls that restore and gate it.
type dotnetFarmRig struct {
	*farmRig
	// hubCache is this machine's global packages folder for every dotnet the rig runs, so the operator's stays untouched.
	hubCache string
	// restore restores the fixture from the feed and the test packages into hubCache, which writes its lock files.
	restore func(t *testing.T)
	// gate runs tier0 with args, wants it to exit with want, and returns its output and the run records of the call.
	// The records are those sharing the call id of the hub's latest, in the order they were written.
	// There are none while the hub holds no record, as after a call refused before any run.
	gate func(t *testing.T, want int, args ...string) (string, []gateslot.RunRecord)
}

// newDotnetFarmRig builds a farm rig holding the C# fixture and a tier0 over its test project, with no farm started.
// It skips the test when dotnet is not on PATH.
func newDotnetFarmRig(t *testing.T) *dotnetFarmRig {
	t.Helper()
	dotnet, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet is not on PATH")
	}
	framework, machinePackages := requireDotnetTestPackages(t, dotnet)
	feed, err := filepath.Abs(filepath.Join("testdata", "nugetfeed"))
	if err != nil {
		t.Fatal(err)
	}
	rig := newFarmRig(t)
	for name, content := range farmDotnetFixture(framework, filepath.Join(t.TempDir(), "absent")) {
		rig.write(t, farmDotnetDir+"/"+name, content)
	}
	setGateKey(t, rig.hub, configengine.LayerDefault, "scoper", "dotnet")
	setGateKey(t, rig.hub, configengine.LayerDefault, "tiers.tier0",
		`{command: "dotnet test {targets}", all_targets: `+farmDotnetTestProject+`, dir: `+farmDotnetDir+`, counter: vstest, timeout_min: 5}`)
	hubCache := t.TempDir()
	dotnetCallEnv := append(dotnetEnv(), "NUGET_PACKAGES="+hubCache)
	for _, off := range proc.BuildServerOffEnv {
		dotnetCallEnv = append(dotnetCallEnv, off.Name+"="+off.Value)
	}
	return &dotnetFarmRig{
		farmRig:  rig,
		hubCache: hubCache,
		restore: func(t *testing.T) {
			t.Helper()
			cmd := execkit.Command(dotnet, "restore", farmDotnetTestProject, "--source", feed, "--source", machinePackages)
			cmd.Dir, cmd.Env = filepath.Join(rig.prime, farmDotnetDir), append(os.Environ(), dotnetCallEnv...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("dotnet restore of the fixture: %v\n%s", err, out)
			}
		},
		gate: func(t *testing.T, want int, args ...string) (string, []gateslot.RunRecord) {
			t.Helper()
			out, code, err := rig.gate(callEnv(dotnetCallEnv...), append([]string{"--tier", "0"}, args...)...)
			if err != nil || code != want {
				t.Fatalf("gate test %q = exit %d, %v, %s; want exit %d; the run records are %+v", args, code, err, out, want, rig.records(t))
			}
			records := rig.records(t)
			if len(records) == 0 {
				return out, nil
			}
			callID := records[len(records)-1].CallID
			return out, slices.DeleteFunc(records, func(record gateslot.RunRecord) bool { return record.CallID != callID })
		},
	}
}

// awaitProvisioned waits until the farm the listener holds has met the hub's provisioning or refused it.
// A refusal fails the test at once, naming the farm's cause,
// so no gate call waits out its timeout on a farm that is down.
func (r *farmRig) awaitProvisioned(t *testing.T) {
	t.Helper()
	state := awaitListenerState(t, "the farm to meet or refuse the hub's provisioning", r.paths, farmProvisionBound,
		func(s farmlisten.State) bool {
			return len(s.Farms) == 1 && (s.Farms[0].Down != "" || s.Farms[0].Provisioned)
		})
	if down := state.Farms[0].Down; down != "" {
		t.Fatalf("the farm refused the hub's provisioning: %s", down)
	}
}

// writeProxyModule lays out the module at path, whose one package returns value, in the module proxy directory proxy.
// It returns the module's two go.sum lines.
func writeProxyModule(t *testing.T, proxy, path, value string) string {
	t.Helper()
	dir := filepath.Join(proxy, filepath.FromSlash(path), "@v")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(path)
	goMod := "module " + path + "\n\ngo 1.24\n"
	files := map[string]string{
		"go.mod":     goMod,
		name + ".go": "package " + name + "\n\nfunc Value() string { return \"" + value + "\" }\n",
	}
	archivePath := filepath.Join(dir, proxyVersion+".zip")
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(archiveFile)
	for file, content := range files {
		entry, err := archive.Create(path + "@" + proxyVersion + "/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := archiveFile.Close(); err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string]string{
		"list":                 proxyVersion + "\n",
		proxyVersion + ".info": `{"Version":"` + proxyVersion + `","Time":"2026-01-01T00:00:00Z"}`,
		proxyVersion + ".mod":  goMod,
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	zipHash, err := dirhash.HashZip(archivePath, dirhash.Hash1)
	if err != nil {
		t.Fatal(err)
	}
	modHash, err := dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(goMod)), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return path + " " + proxyVersion + " " + zipHash + "\n" + path + " " + proxyVersion + "/go.mod " + modHash + "\n"
}

// approve rewrites the sender's record to approve peers.
func (l *peerLink) approve(t *testing.T, peers ...peerengine.Peer) {
	t.Helper()
	writeSenderRecord(t, l.rig.stateHome, peers...)
}

// setKeys sets the hub's gate.farm.enabled, gate.farm.ssh and gate.farm.peers.
// An empty ssh leaves gate.farm.ssh as it is, and peers is a YAML list.
func (l *peerLink) setKeys(t *testing.T, enabled, ssh, peers string) {
	t.Helper()
	setGateKey(t, l.rig.hub, configengine.LayerDefault, gateslot.FarmEnabledKey, enabled)
	if ssh != "" {
		setGateKey(t, l.rig.hub, configengine.LayerMachine, gateslot.FarmSSHKey, ssh)
	}
	setGateKey(t, l.rig.hub, configengine.LayerMachine, gateslot.FarmPeersKey, peers)
}

// callOn runs a gate call of tier with args and returns its output and the machine its one run went to.
// The machine is empty for a run on this machine.
func (l *peerLink) callOn(t *testing.T, tier string, args ...string) (output, machine string) {
	t.Helper()
	before := len(l.rig.records(t))
	output = l.rig.mustGate(t, 0, append([]string{"--tier", tier, "--no-carry"}, args...)...)
	records := l.rig.records(t)
	if len(records) != before+1 {
		t.Fatalf("gate call = %d run records; want one more than %d, output %s", len(records), before, output)
	}
	return output, records[before].Host
}

// writeHoldingFixture writes the package hold, whose one test holds a run on a farm until the release file exists.
// A run on this machine passes at once.
// The tier that runs it counts nothing from a cache, so every call runs the test.
func (l *peerLink) writeHoldingFixture(t *testing.T) {
	t.Helper()
	marks := t.TempDir()
	l.holdMarker, l.holdRelease = filepath.Join(marks, "running"), filepath.Join(marks, "release")
	l.rig.write(t, "hold/hold_test.go", `package hold

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestHoldsOnTheFarm(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(dir, `+"`"+l.rig.testRoot+"`"+`) {
		return
	}
	if err := os.WriteFile(`+"`"+l.holdMarker+"`"+`, []byte("running"), 0o644); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Minute); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(`+"`"+l.holdRelease+"`"+`); err == nil {
			return
		}
	}
	t.Fatal("the run was never released")
}
`)
	l.rig.declareTier(t, "tier1", `command: "go test -count=1 -json {targets}", all_targets: ./hold`)
}

// startFarm pairs the hub and starts the farm server on a policy that accepts the kit's peer for one slot.
// It then waits for the server's report.
// The server's pool is the sum of the policy's caps, so the peer's cap of one is the slot count the listener records.
func (l *peerLink) startFarm(t *testing.T) {
	t.Helper()
	l.policyPath = farmkit.PolicyFile(t, peerPolicy(farmkit.Origin, 1))
	l.serverFlags = []string{"-test-policy", l.policyPath, "-test-policy-recheck", "1s"}
	l.setKeys(t, "true", "", "[]")
	l.rig.startFarm(t, l.serverFlags...)
	l.awaitAdmitted(t)
}

// setPolicy rewrites the policy the running server reads.
func (l *peerLink) setPolicy(t *testing.T, policy peerengine.Policy) {
	t.Helper()
	farmkit.WritePolicy(t, l.policyPath, policy)
}

// onFarm returns a shell piece that runs then on the farm alone, whose runs lie under the rig's test root.
func (r *farmRig) onFarm(then string) string {
	return fmt.Sprintf(`case "$PWD" in %s/*) %s ;; esac`, r.testRoot, then)
}

// makeUnreadable writes a file into the worktree that nothing can read, so the worktree cannot be sent.
func (r *farmRig) makeUnreadable(t *testing.T) {
	t.Helper()
	r.write(t, "unreadable.txt", "secret\n")
	path := filepath.Join(r.prime, "unreadable.txt")
	t.Cleanup(func() {
		if err := os.Remove(path); err != nil {
			t.Error(err)
		}
	})
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
}

// sshPairing returns the environment entries and the arguments after `lym gate farm pair` that pair h's farm over SSH.
// The destination is a loopback port where nothing listens, so pair's start over SSH finds the farm machine unreachable.
// A start stamp dated a day ahead keeps the hub's gate calls from starting the farm in the background.
func sshPairing(t *testing.T, h *hubforge.Hub) (env, args []string) {
	t.Helper()
	destination := "ssh://lymfarm@127.0.0.1:" + strconv.Itoa(freePort(t))
	env = sshHome(t)
	stamp := filepath.Join(filepath.Dir(farmPaths(h.Location).Lock), lymdirs.FarmStartStampName)
	if err := os.MkdirAll(filepath.Dir(stamp), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stamp, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ahead := time.Now().Add(24 * time.Hour)
	if err := os.Chtimes(stamp, ahead, ahead); err != nil {
		t.Fatal(err)
	}
	return env, []string{"--ssh", destination}
}

// runTierShell runs command as the shell of a tier with no `gate.tiers.<tier>.memory_mb`.
func runTierShell(t *testing.T, dir, command string, env []string, stderr io.Writer) (tierResult, bool) {
	t.Helper()
	request := testRequest{root: dir, stderr: stderr, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay}
	run := tierRun{number: 1, tier: gateslot.Tier{Command: command, Counter: counterGoJSON, TimeoutMin: 1}, invocations: []invocation{{dir: dir}}}
	result := runTier(context.Background(), io.Discard, run, env, request)
	return result, result.refusal == "" && result.record.ExitCode == 0
}

// runBuildShell runs command as the shell of the hub's build step.
func runBuildShell(t *testing.T, dir, command string, env []string, stderr io.Writer) (tierResult, bool) {
	t.Helper()
	e := &execution{
		ctx:       context.Background(),
		out:       io.Discard,
		request:   testRequest{root: dir, stderr: stderr, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay},
		cfg:       gateslot.Config{Build: gateslot.BuildStep{Command: command, Dir: dir, TimeoutMin: 1}},
		runLogDir: t.TempDir(),
	}
	return e.runBuild(tierRun{number: 0}, env)
}

// declareTier writes the tier named name with the keys of fields beside its counter and timeout.
func (r *farmRig) declareTier(t *testing.T, name, fields string) {
	t.Helper()
	setGateKey(t, r.hub, configengine.LayerDefault, "tiers."+name, "{"+fields+", timeout_min: 5, counter: go-json}")
}

// write writes content to the slash path name under the prime.
func (r *farmRig) write(t *testing.T, name, content string) {
	t.Helper()
	path := filepath.Join(r.prime, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (r *farmRig) endListener(t *testing.T) {
	t.Helper()
	if _, err := runproc.EndRole(fabriclayout.RunProcDir(r.hub.Location.HubPath), runproc.HubOwner, runproc.RoleFarmListener, os.Getpid()); err != nil {
		t.Errorf("EndRole() error = %v", err)
	}
}

// listen sets both farm keys to a free port, which it returns.
func (r *farmRig) listen(t *testing.T) int {
	t.Helper()
	port := freePort(t)
	setGateKey(t, r.hub, configengine.LayerDefault, gateslot.FarmEnabledKey, "true")
	setGateKey(t, r.hub, configengine.LayerMachine, gateslot.FarmListenKey, "0.0.0.0:"+strconv.Itoa(port))
	return port
}

// pair sets both farm keys and pairs, which leaves a live listener, and returns its port.
func (r *farmRig) pair(t *testing.T) int {
	t.Helper()
	port := r.listen(t)
	env, args := sshPairing(t, r.hub)
	// The peer's destination is the --ssh the pairing passes, which the rig's record approves.
	writeSenderRecord(t, r.stateHome, peerengine.Peer{Name: rigPeerName, SSH: args[1], Mode: peerengine.ModeFarmUser})
	env = slices.Concat(env, []string{farmWaitEnv, r.stateHomeEntry()}, r.listenerEnv)
	out, code, err := lymbin.RunWithEnv(r.lym, r.prime, env, farmCallBound, append([]string{"gate", "farm", "pair"}, args...)...)
	if err != nil || code != 0 {
		t.Fatalf("gate farm pair = exit %d, %v, %s", code, err, out)
	}
	return port
}

// replaceListener runs `lym gate farm replace-listener` in the prime, in the environment a pairing runs under.
// It returns the call's output.
func (r *farmRig) replaceListener(t *testing.T) string {
	t.Helper()
	env, _ := sshPairing(t, r.hub)
	env = slices.Concat(env, []string{farmWaitEnv, r.stateHomeEntry()}, r.listenerEnv)
	out, code, err := lymbin.RunWithEnv(r.lym, r.prime, env, farmCallBound, "gate", "farm", farmlisten.ReplaceListenerVerb)
	if err != nil || code != 0 {
		t.Fatalf("gate farm replace-listener = exit %d, %v, %s", code, err, out)
	}
	return out
}

// recordAnotherBinary rewrites the listener's state record to name another lym binary than the installed one.
// It returns the record as it read before.
func (r *farmRig) recordAnotherBinary(t *testing.T) farmlisten.State {
	t.Helper()
	record, found, err := farmlisten.ReadState(r.paths)
	if err != nil || !found {
		t.Fatalf("ReadState() = %v, %v; want the listener's record", found, err)
	}
	changed := record
	changed.BinarySHA256 = strings.Repeat("0", 64)
	if err := state.WriteJSON(r.paths.State, r.paths.State+".lock", changed); err != nil {
		t.Fatal(err)
	}
	return record
}

// replaceAnIdleListenerOfAnotherBinary checks a replacing start of an idle listener whose record names another binary.
// The call must end that listener and start one that records the installed lym.
func (r *farmRig) replaceAnIdleListenerOfAnotherBinary(t *testing.T) {
	t.Helper()
	old := r.recordAnotherBinary(t)
	if out := r.replaceListener(t); !strings.Contains(out, `"listener":"end-and-start"`) {
		t.Errorf("gate farm replace-listener with no active run = %s; want end-and-start", out)
	}
	installed, err := lymrelease.FileSHA256(r.lym)
	if err != nil {
		t.Fatal(err)
	}
	if record, _, err := farmlisten.ReadState(r.paths); err != nil || record.PID == old.PID || record.BinarySHA256 != installed {
		t.Errorf("listener state = %+v, %v; want another pid than %d on binary %s", record, err, old.PID, installed)
	}
}

// startServer starts a farm server that dials the listener on port, with flags beside the test root testRoot.
// The server keeps its toolchains where the test binary's servers share them.
// It keeps its caches there too, unless the rig keeps its own.
func (r *farmRig) startServer(t *testing.T, binary, testRoot string, port int, flags ...string) *exec.Cmd {
	t.Helper()
	pairing, stderr := r.serverInput(t, binary, port)
	argv := slices.Concat(
		[]string{binary, farmwire.FarmCommand, farmwire.ServeMode, "-test-root", testRoot, "-test-backoff", farmTestWait},
		sharedFarmFlags(t, r.ownCaches), farmkit.ProbeFlags(t), flags,
	)
	if r.serverRuntimeDir != "" {
		// env execs the server in its place, so the server keeps the pid StartFarm returns.
		argv = slices.Concat([]string{"env", "XDG_RUNTIME_DIR=" + r.serverRuntimeDir}, argv)
	}
	if r.serverUmask != "" {
		// The shell sets the umask and execs the server in its place, so the server keeps the pid StartFarm returns.
		argv = slices.Concat([]string{"/bin/sh", "-c", "umask " + r.serverUmask + ` && exec "$0" "$@"`}, argv)
	}
	return lymbin.StartFarm(t, argv, pairing, stderr)
}

// serverInput returns the pairing a farm server installed at binary reads to dial the listener on port,
// and the file its stderr goes to, which the test logs once it failed.
func (r *farmRig) serverInput(t *testing.T, binary string, port int) ([]byte, *os.File) {
	t.Helper()
	token, err := readFarmToken(farmTokenPath(r.hub.Location))
	if err != nil {
		t.Fatal(err)
	}
	pairing := farmkit.Pairing(t, token, filepath.Dir(binary), "127.0.0.1:"+strconv.Itoa(port))
	stderr, read := captureStderr(t)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("farm server stderr:\n%s", read())
		}
	})
	return pairing, stderr
}

// startFarm pairs, starts the farm server with flags and waits until the listener holds it.
func (r *farmRig) startFarm(t *testing.T, flags ...string) *exec.Cmd {
	t.Helper()
	r.port = r.pair(t)
	r.connect(t, flags...)
	return r.server
}

// connect starts the farm server with flags on the listener of the rig's port, and waits until the listener holds it.
func (r *farmRig) connect(t *testing.T, flags ...string) {
	t.Helper()
	r.server = r.startServer(t, r.farm, r.testRoot, r.port, flags...)
	r.awaitState(t, "the farm is connected", func(s farmlisten.State) bool { return len(s.Farms) == 1 })
}

// peerCapFlags returns the serve flag that gives the server a policy capping the kit's peer at slots, the farm's pool.
// A flag given after the kit's own policy flag wins.
func peerCapFlags(t *testing.T, slots int) []string {
	t.Helper()
	return []string{"-test-policy", farmkit.PolicyFile(t, farmkit.PeerPolicy(slots))}
}

// reconnect starts a farm server again on the listener the rig paired, once the listener holds no farm.
// It waits until the listener holds the new one.
func (r *farmRig) reconnect(t *testing.T, flags ...string) {
	t.Helper()
	r.awaitState(t, "the lost farm is dropped", func(s farmlisten.State) bool { return len(s.Farms) == 0 })
	r.server = r.startServer(t, r.farm, r.testRoot, r.port, flags...)
	r.awaitState(t, "the farm is connected again", func(s farmlisten.State) bool { return len(s.Farms) == 1 })
}

// killServer ends a farm server with its whole process group, and returns once it is gone.
func killServer(t *testing.T, server *exec.Cmd) {
	t.Helper()
	if err := syscall.Kill(-server.Process.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	// The wait's error is the kill itself.
	_ = server.Wait()
}

// awaitState waits until the listener's state record satisfies holds.
func (r *farmRig) awaitState(t *testing.T, what string, holds func(farmlisten.State) bool) {
	t.Helper()
	awaitListenerState(t, what, r.paths, farmStatusBound, holds)
}

// awaitListenerState returns the state record of the listener at paths once holds reports true of it.
// It reads the record again on each rewrite, and fails the test, naming what, once bound passes.
func awaitListenerState(t *testing.T, what string, paths farmlisten.Paths, bound time.Duration, holds func(farmlisten.State) bool) farmlisten.State {
	t.Helper()
	var record farmlisten.State
	var found bool
	held := awaitChange(filepath.Dir(paths.State), []string{filepath.Base(paths.State)}, bound, func() bool {
		var err error
		if record, found, err = farmlisten.ReadState(paths); err != nil {
			t.Fatal(err)
		}
		return found && holds(record)
	})
	if !held {
		t.Fatalf("timed out after %s waiting for %s; the last state read is %+v, found %v", bound, what, record, found)
	}
	return record
}

// callEnv keeps a call these tests start from reading as an agent's or as one inside an enclosing slot.
// It also clears every lym variable the test process inherited, so the session that runs the tests steers no call.
// It gives a listener the call starts the flows' short drain wait.
func callEnv(extra ...string) []string {
	env := []string{agentname.StrandNameEnv + "=", gateslot.InheritEnv + "="}
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, envconfig.ReservedPrefix) {
			env = append(env, name+"=")
		}
	}
	return append(append(env, farmWaitEnv), extra...)
}

// gate runs `lym gate test` with args in the prime and returns its output and exit code.
// It calls no method that must run on the test's goroutine.
func (r *farmRig) gate(env []string, args ...string) (string, int, error) {
	// The state home entry follows the call's own entries, whose clearing of every lym variable it must win over.
	env = append(slices.Clone(env), r.stateHomeEntry())
	return lymbin.RunWithEnv(r.lym, r.prime, env, farmCallBound, append([]string{"gate", "test"}, args...)...)
}

// mustGate runs `lym gate test` with args and fails the test unless it exits with want.
func (r *farmRig) mustGate(t *testing.T, want int, args ...string) string {
	t.Helper()
	out, code, err := r.gate(callEnv(), args...)
	if err != nil || code != want {
		t.Fatalf("gate test %q = exit %d, %v, %s; want exit %d", args, code, err, out, want)
	}
	return out
}

// records returns the hub's run records in the order their waits began.
func (r *farmRig) records(t *testing.T) []gateslot.RunRecord {
	t.Helper()
	records, err := gateslot.ReadRunRecords(runLogDirOf(r.hub.Location, true))
	if err != nil {
		t.Fatal(err)
	}
	// Record files are named by the second and the process id, so two calls within one second list in pid order.
	slices.SortStableFunc(records, func(a, b gateslot.RunRecord) int { return a.WaitStart.Compare(b.WaitStart) })
	return records
}

// awaitIdleFarm waits until the farm holds no run and queues none.
// A tier with runs on record goes to the farm only while the farm is no later than this machine,
// so a holder of an earlier run that has not yet left the farm's queue would send the next call here.
func (r *farmRig) awaitIdleFarm(t *testing.T) {
	t.Helper()
	waitFarmStatus(t, r.lym, r.prime, r.paths, func(s farmStatusDoc) bool { return len(s.Holders) == 0 && s.Queue == 0 })
}

// awaitFile waits for a file at path, which a farm run makes once its cold build is done.
func awaitFile(t *testing.T, path string) []byte {
	t.Helper()
	var data []byte
	written := awaitChange(filepath.Dir(path), []string{filepath.Base(path)}, farmCallBound, func() bool {
		var err error
		data, err = os.ReadFile(path)
		return err == nil && len(data) > 0
	})
	if !written {
		t.Fatalf("no file at %s within %s", path, farmCallBound)
	}
	return data
}

// leaseRun is one run the test itself holds through the listener's socket.
type leaseRun struct {
	result   farmwire.RunResult
	finished bool
	err      error
}

// startLeaseRun leases one slot and runs line on the farm over the prime's tree, writing its output to output.
// The lease is released once the run ends, so the farm holds its slot no longer.
// The returned channel yields how the run ended.
func (r *farmRig) startLeaseRun(t *testing.T, line string, output io.Writer) <-chan leaseRun {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), farmCallBound)
	t.Cleanup(cancel)
	lease, err := farmlisten.RequestFarmLease(ctx, r.paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier0"})
	if err != nil {
		t.Fatalf("RequestFarmLease() error = %v", err)
	}
	ended := make(chan leaseRun, 1)
	request := farmwire.RunRequest{
		Tier: "tier0", Commands: []farmwire.TierCommand{{Line: line, Dir: lease.Answer().Tree}},
		TimeoutSeconds: 600, GraceSeconds: 5, PipeWaitDelay: 5 * time.Second,
	}
	go func() {
		// The request names no base tree, so the whole worktree is sent.
		sendWhole := func(w io.Writer) error { return worktreeTree{root: r.prime}.Write(w, treeDelta{}) }
		result, finished, err := lease.Run(ctx, request, sendWhole, output)
		// A run that ended with a result leaves the lease held.
		if releaseErr := lease.Release(); err == nil {
			err = releaseErr
		}
		ended <- leaseRun{result, finished, err}
	}()
	return ended
}

// blockedWriter takes nothing until release is closed, and then fails.
type blockedWriter struct{ release chan struct{} }

func (w blockedWriter) Write([]byte) (int, error) {
	<-w.release
	return 0, errors.New("the test takes no output")
}

// gateCall is how a `lym gate test` call a test runs in the background ended.
type gateCall struct {
	out  string
	code int
	err  error
}

// TestFarmListenerLifeCycle follows one hub's listener from its first start to its replacement.
// On the way concurrent calls start it, it refuses a second farm and it drains.
// A call over two shared-build tiers builds once on the farm it then connects.
// A replacing start ends an idle listener of another binary and leaves one with an active run.
// A farm-first call started while the listener drains for a replaced lym binary runs on the farm of the next listener.
// The listener's move to another address happens while a run is active.
//
//lym:only finalize
func TestFarmListenerLifeCycle(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	rig := newFarmRig(t)
	rig.declareTier(t, "tier6", `command: "true {targets}", all_targets: ./pkg`)

	rig.checkNoListenerStartsWithoutBothFarmKeys(t)
	port := rig.pair(t)
	rig.replaceAnIdleListenerOfAnotherBinary(t)
	rig.endListener(t)
	rig.startOnceUnderConcurrentCalls(t)
	servers := rig.refuseASecondFarmAndDrain(t, port)
	// A server left running would take the next pairing instead of dialing it.
	for _, server := range servers {
		killServer(t, server)
	}
	rig.runOnTheFarmThroughAListenerRestart(t)
	rig.replaceTheListenerAfterItsActiveRun(t)
}

// runOnTheFarmThroughAListenerRestart replaces the lym binary while a run holds the farm, so the listener drains.
// A farm-first call started during the drain must wait, start the next listener once the drain ends and run on the farm.
// The farm server runs from an install of its own, which the replace leaves as it is.
// The server is killed at the end, so a later pairing takes a server of its own.
func (r *farmRig) runOnTheFarmThroughAListenerRestart(t *testing.T) {
	t.Helper()
	r.farm = lymbin.InstallFarm(t, r.lym)
	server := r.startFarm(t)
	marks := t.TempDir()
	started, release := filepath.Join(marks, "started"), filepath.Join(marks, "release")
	ended := r.startLeaseRun(t, "echo up > '"+started+"'; while [ ! -e '"+release+"' ]; do sleep 0.1; done", io.Discard)
	awaitFile(t, started)
	next := r.lym + ".next"
	lymbin.CopyExecutable(t, r.lym, next)
	if err := os.Rename(next, r.lym); err != nil {
		t.Fatal(err)
	}
	r.awaitState(t, "the listener drains for the replaced binary", func(s farmlisten.State) bool {
		return s.Draining && s.DrainCause == "the lym binary was replaced"
	})

	output, read := captureStderr(t)
	ctx, cancel := context.WithTimeout(context.Background(), farmCallBound)
	t.Cleanup(cancel)
	call := execkit.CommandContext(ctx, r.lym, "gate", "test", "--"+hostFlag, beamsetting.GateHostFarmFirst, "--tier", "6", "--no-carry")
	call.Dir, call.Stdout, call.Stderr = r.prime, output, output
	call.Env = slices.Concat(os.Environ(), callEnv(), []string{r.stateHomeEntry()})
	if err := call.Start(); err != nil {
		t.Fatal(err)
	}
	called := make(chan error, 1)
	go func() { called <- call.Wait() }()
	eventually(t, "the call waits for the listener", func() bool { return strings.Contains(read(), "tier6 waits for a listed peer that can take it") })
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if got := <-ended; got.err != nil || !got.finished || got.result.ExitCode != 0 {
		t.Errorf("active run = %+v; want a passing result", got)
	}
	if err := <-called; err != nil {
		t.Fatalf("gate test = %v, %s; want a pass", err, read())
	}
	records := r.records(t)
	if last := records[len(records)-1]; last.Tier != 6 || last.Host != r.machine || last.Placement == nil || last.Placement.Machine != gateslot.MachineFarm.String() {
		t.Errorf("last record = %+v; want the call's tier6 run on the farm %s; the call printed:\n%s", last, r.machine, read())
	}
	killServer(t, server)
}

// checkNoListenerStartsWithoutBothFarmKeys checks that a call starts no listener with no listen address or the farm off.
// A join stamp dated a day ahead keeps a call with no listen address from pairing the hub in the background.
// Such a pairing would take the farm machine another test's pairing records in the shared state directory.
func (r *farmRig) checkNoListenerStartsWithoutBothFarmKeys(t *testing.T) {
	t.Helper()
	stamp := filepath.Join(filepath.Dir(r.paths.Lock), lymdirs.FarmJoinStampName)
	if err := os.MkdirAll(filepath.Dir(stamp), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stamp, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ahead := time.Now().Add(24 * time.Hour)
	if err := os.Chtimes(stamp, ahead, ahead); err != nil {
		t.Fatal(err)
	}
	requireNoListener := func(when string) {
		t.Helper()
		r.mustGate(t, 0, "--tier", "6")
		for _, path := range []string{r.paths.State, r.paths.Log} {
			if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("stat %s %s = %v; want no listener ever started", path, when, err)
			}
		}
	}
	setGateKey(t, r.hub, configengine.LayerDefault, gateslot.FarmEnabledKey, "true")
	requireNoListener("with no listen address")
	setGateKey(t, r.hub, configengine.LayerDefault, gateslot.FarmEnabledKey, "false")
	setGateKey(t, r.hub, configengine.LayerMachine, gateslot.FarmListenKey, "0.0.0.0:"+strconv.Itoa(freePort(t)))
	requireNoListener("with the farm off")
}

// startOnceUnderConcurrentCalls checks that four calls made at once, with no listener running, start one.
func (r *farmRig) startOnceUnderConcurrentCalls(t *testing.T) {
	t.Helper()
	failures := make(chan string, 4)
	for range cap(failures) {
		go func() {
			out, code, err := r.gate(callEnv(), "--tier", "6")
			if err != nil || code != 0 {
				failures <- fmt.Sprintf("exit %d, %v, %s", code, err, out)
				return
			}
			failures <- ""
		}()
	}
	for range cap(failures) {
		if failure := <-failures; failure != "" {
			t.Errorf("concurrent gate test = %s; want exit 0", failure)
		}
	}
	if log, err := os.ReadFile(r.paths.Log); err != nil || strings.Contains(string(log), "already running") {
		t.Errorf("listener log = %q, %v; want no second listener", log, err)
	}
}

// refuseASecondFarmAndDrain connects one farm to the listener on port and has a second refused.
// It drains the listener while a run is active.
// It checks the status after each change, and returns the two servers it started.
func (r *farmRig) refuseASecondFarmAndDrain(t *testing.T, port int) []*exec.Cmd {
	t.Helper()
	first := r.startServer(t, r.farm, r.testRoot, port)
	r.awaitState(t, "the farm is connected", func(s farmlisten.State) bool { return len(s.Farms) == 1 })
	// The second server's install directory holds a lock of its own, and its RAM root is a tmpfs of its own mount namespace.
	second := r.startServer(t, lymbin.InstallFarm(t, r.farm), r.testRoot, port)
	r.awaitState(t, "a second farm is refused", func(s farmlisten.State) bool { return s.Refused != nil && len(s.Farms) == 1 })
	refused := waitFarmStatus(t, r.lym, r.prime, r.paths, func(farmStatusDoc) bool { return true }).Refused
	if refused == nil || refused.Machine != r.machine || refused.At == "" || refused.WayForward != "stop the farm server on that machine, or end the connected one" {
		t.Errorf("farm status refused = %+v; want %s refused with the way forward", refused, r.machine)
	}

	marks := t.TempDir()
	started, release := filepath.Join(marks, "started"), filepath.Join(marks, "release")
	ended := r.startLeaseRun(t, "echo up > '"+started+"'; while [ ! -e '"+release+"' ]; do sleep 0.1; done", io.Discard)
	awaitFile(t, started)
	setGateKey(t, r.hub, configengine.LayerDefault, gateslot.FarmEnabledKey, "false")
	r.awaitState(t, "the listener drains", func(s farmlisten.State) bool { return s.Draining })
	if got := waitFarmStatus(t, r.lym, r.prime, r.paths, func(farmStatusDoc) bool { return true }); got.Up || !got.Live || !strings.HasPrefix(got.Reason, "the farm listener is draining: ") {
		t.Errorf("farm status while draining = %+v; want a live listener that is down for its drain", got)
	}

	_, err := farmlisten.RequestFarmLease(context.Background(), r.paths.Socket, farmwire.LeaseRequest{Slots: 1})
	var refusal *farmlisten.FarmRefusal
	if !errors.As(err, &refusal) || !strings.Contains(refusal.Reason, "draining") {
		t.Errorf("RequestFarmLease() while draining error = %v; want a refusal naming the drain", err)
	}
	if out := r.mustGate(t, 0, "--tier", "6"); strings.Contains(out, "farm") {
		t.Errorf("gate test with the farm off = %s; want no word of the farm", out)
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := <-ended; got.err != nil || !got.finished || got.result.ExitCode != 0 {
		t.Errorf("active run = %+v; want a passing result", got)
	}
	eventually(t, "the drained listener exits", func() bool {
		held, err := farmlisten.Held(r.paths)
		if err != nil {
			t.Fatal(err)
		}
		return !held
	})
	// The record the listener left names a farm refusal, which a listener that is not live shows no longer.
	if got := waitFarmStatus(t, r.lym, r.prime, r.paths, func(farmStatusDoc) bool { return true }); got.Up || got.Live || len(got.Farms) != 0 || got.Refused != nil ||
		!strings.Contains(got.Reason, "next `lym gate test` call") {
		t.Errorf("farm status with no listener = %+v; want it down with no farm and no refusal", got)
	}

	holder, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	held := "0.0.0.0:" + strconv.Itoa(holder.Addr().(*net.TCPAddr).Port)
	setGateKey(t, r.hub, configengine.LayerDefault, gateslot.FarmEnabledKey, "true")
	setGateKey(t, r.hub, configengine.LayerMachine, gateslot.FarmListenKey, held)
	out := r.mustGate(t, 0, "--tier", "6")
	for _, want := range []string{"cannot start the farm listener", "cannot listen on " + held, "not the farm"} {
		if !strings.Contains(out, want) {
			t.Errorf("gate test with the port held = %s; want it to hold %q", out, want)
		}
	}
	return []*exec.Cmd{first, second}
}

// declareTiersOfOneBuild declares a build that writes into an ignored directory.
// It also declares tier8 and tier9, which share that build and pass only from its output.
// The build's output holds `build-42-ran`, which its command line does not.
func (r *farmRig) declareTiersOfOneBuild(t *testing.T) {
	t.Helper()
	r.write(t, "built/.gitignore", "*\n!.gitignore\n")
	setGateKey(t, r.hub, configengine.LayerDefault, "build", `{command: "echo build-$((40+2))-ran; : > built/output", timeout_min: 1}`)
	for _, name := range []string{"tier8", "tier9"} {
		r.declareTier(t, name, `command: "test -f built/output && true {targets}", all_targets: ./pkg, shared_build: true`)
	}
}

// buildOnceForTwoTiers checks that one call which sends both shared-build tiers to the farm builds once there.
func (r *farmRig) buildOnceForTwoTiers(t *testing.T) {
	t.Helper()
	out := r.mustGate(t, 0, "--host", "farm", "--tier", "8", "--tier", "9")

	if got := strings.Count(out, "build-42-ran"); got != 1 {
		t.Errorf("gate test of two shared-build tiers on the farm = %s; want the build's output once, got %d", out, got)
	}
	log, err := os.ReadFile(summaryLogPath(t, out, 9))
	if err != nil {
		t.Fatal(err)
	}
	if want := "tier9 on the farm reused the build an earlier run of this call left there"; !strings.Contains(string(log), want) {
		t.Errorf("tier9 log = %q; want %q; the gate call printed:\n%s", log, want, out)
	}
}

// replaceTheListenerAfterItsActiveRun checks that a pair which moves the listener's address waits for the active run.
// The pair then leaves a new listener on the moved address.
// Before that, the farm it connects takes a call whose tiers share one build.
func (r *farmRig) replaceTheListenerAfterItsActiveRun(t *testing.T) {
	t.Helper()
	// The tiers are declared before the farm connects:
	// the listener can read a config file half rewritten as one with the farm off, and drain.
	r.declareTiersOfOneBuild(t)
	r.startFarm(t)
	r.buildOnceForTwoTiers(t)
	marks := t.TempDir()
	started, release := filepath.Join(marks, "started"), filepath.Join(marks, "release")
	ended := r.startLeaseRun(t, "echo up > '"+started+"'; while [ ! -e '"+release+"' ]; do sleep 0.1; done", io.Discard)
	awaitFile(t, started)
	// The listener rewrites its record with its own binary on every change, so the farm's report of the run comes first.
	r.awaitState(t, "the run is recorded", func(s farmlisten.State) bool {
		return s.ActiveRuns == 1 && s.Queue != nil && len(s.Queue.Holders) == 1
	})
	old := r.recordAnotherBinary(t)
	if out := r.replaceListener(t); !strings.Contains(out, `"listener":"leave"`) {
		t.Errorf("gate farm replace-listener with an active run = %s; want leave", out)
	}
	if record, _, err := farmlisten.ReadState(r.paths); err != nil || record.PID != old.PID {
		t.Errorf("listener state = %+v, %v; want the listener of pid %d left", record, err, old.PID)
	}
	moved := "0.0.0.0:" + strconv.Itoa(freePort(t))
	setGateKey(t, r.hub, configengine.LayerMachine, gateslot.FarmListenKey, moved)

	output, read := captureStderr(t)
	ctx, cancel := context.WithTimeout(context.Background(), farmCallBound)
	t.Cleanup(cancel)
	env, args := sshPairing(t, r.hub)
	pair := execkit.CommandContext(ctx, r.lym, append([]string{"gate", "farm", "pair"}, args...)...)
	pair.Dir, pair.Stdout, pair.Stderr, pair.Env = r.prime, output, output, append(append(os.Environ(), env...), farmWaitEnv, r.stateHomeEntry())
	if err := pair.Start(); err != nil {
		t.Fatal(err)
	}
	paired := make(chan error, 1)
	go func() { paired <- pair.Wait() }()
	eventually(t, "pair waits for the drain", func() bool { return strings.Contains(read(), "to end its 1 active runs") })
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if got := <-ended; got.err != nil || !got.finished || got.result.ExitCode != 0 {
		t.Errorf("active run = %+v; want a passing result", got)
	}
	if err := <-paired; err != nil {
		t.Fatalf("gate farm pair = %v, %s", err, read())
	}
	if record, _, err := farmlisten.ReadState(r.paths); err != nil || record.Address != moved {
		t.Errorf("listener state = %+v, %v; want a new listener on %s", record, err, moved)
	}
}

// durationPattern matches the elapsed times in a test run's output.
var durationPattern = regexp.MustCompile(`\d+(\.\d+)?m?s\b`)

// TestFarmLeaseFlowsOnOneLiveFarm runs, in turn, the flows that place a tier run, lease the farm or end a run on it.
// They share one hub, listener and farm server, so the toolchain the listener sends a new farm is paid once.
// The fallback rows that need a listener with no farm run first, before the server connects.
// Every tier the flows run is declared, and the gate's one local slot set, before the listener starts:
// the listener can read a config file half rewritten as one with the farm off, and drain.
// The flows that cut the server and kill the listener run last, the server started again between them.
//
//lym:only finalize
func TestFarmLeaseFlowsOnOneLiveFarm(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	rig := newFarmRig(t)
	blocked := rig.writeBlockingFixture(t)
	rig.declareTier(t, "tier8", `command: "go test -json {targets}", all_targets: ./cut`)
	rig.declareTier(t, "tier9", `command: "go test -json {targets}", all_targets: ./pkg`)
	// One local slot lets the status flow hold every slot of this machine.
	setGateKey(t, rig.hub, configengine.LayerDefault, gateslot.SlotsKey, "1")
	rig.port = rig.pair(t)
	cases := fallbackCases()

	t.Run("FallsBackWithNoFarm", func(t *testing.T) {
		for _, tt := range cases {
			if tt.noFarm {
				t.Run(tt.name, func(t *testing.T) { rig.runFallbackCase(t, tt) })
			}
		}
	})
	// A policy capping the peer at two slots lets a stalled run and a run beside it hold the farm at once.
	rig.connect(t, peerCapFlags(t, 2)...)
	t.Run("FarmAttempt", func(t *testing.T) { runAttemptRows(t, rig) })
	t.Run("FallsBackAndRerunsLocally", func(t *testing.T) {
		for _, tt := range cases {
			if !tt.noFarm && tt.farm == nil {
				t.Run(tt.name, func(t *testing.T) { rig.runFallbackCase(t, tt) })
			}
		}
	})
	t.Run("CancelsAStalledClientAndCarriesAPass", rig.cancelAStalledClientAndCarryAPass)
	t.Run("StatusShowsAWaitThatMovesToThisMachine", rig.showAWaitThatMovesToThisMachine)
	t.Run("RerunsLocallyAfterTheServerIsCut", func(t *testing.T) { rig.rerunLocallyAfterTheServerIsCut(t, blocked) })
	rig.reconnect(t, peerCapFlags(t, 2)...)
	t.Run("EndsARunOfALostListener", rig.endARunOfALostListener)
}

// TestFarmWorktreeFlowsOnOneLiveFarm runs, in turn, the flows that check a run against the worktree on one live farm:
// runs that match local ones and see the worktree, then runs that get the modules the farm lacks.
// Every tier the flows run is declared before the listener starts:
// the listener can read a config file half rewritten as one with the farm off, and drain.
// The farm server sees a tenter start registered, as on a machine whose agents run tented,
// and its git still lists the worktree's untracked files.
//
//lym:only finalize
func TestFarmWorktreeFlowsOnOneLiveFarm(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	rig := newFarmRig(t)
	rig.serverRuntimeDir = t.TempDir()
	tenterkit.RegisterStaleStart(t, rig.serverRuntimeDir, t.TempDir())
	rig.declareTier(t, "tier4", `command: "go test -json {targets}", all_targets: ./tagged`)
	rig.declareTier(t, "tier5", `command: "go test -json {targets}", all_targets: ./..., dir: sub`)
	rig.declareTier(t, "tier6", `command: "\"$LYM_PREBUILT_LYM\"", prebuilt_lym: true`)
	rig.declareTier(t, "tier7", `command: "go test -json {targets}", all_targets: ./wt`)
	rig.startFarm(t)

	t.Run("MatchesLocalAndSeesTheWorktree", func(t *testing.T) { matchLocalAndSeeTheWorktree(t, rig) })
	t.Run("GetsTheModulesItLacks", func(t *testing.T) { getTheModulesItLacks(t, rig) })
}

// writeBlockingFixture writes the package cut, whose one test blocks for an hour when it runs on the farm.
// It returns the file that test writes once it blocks.
func (r *farmRig) writeBlockingFixture(t *testing.T) string {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "running")
	r.write(t, "cut/cut_test.go", fmt.Sprintf(`package cut

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestBlocksOnTheFarm(t *testing.T) {
	if dir, err := os.Getwd(); err != nil {
		t.Fatal(err)
	} else if strings.HasPrefix(dir, %q) {
		os.WriteFile(%q, []byte("running"), 0o644)
		time.Sleep(time.Hour)
	}
}
`, r.testRoot, marker))
	return marker
}

// matchLocalAndSeeTheWorktree runs tiers on this machine and then on the rig's live farm,
// and both must give the same logs and records.
// It then checks a run whose build identity is the caller's.
// It ends with a run over a worktree of edited, removed, untracked and linked files.
func matchLocalAndSeeTheWorktree(t *testing.T, rig *farmRig) {
	t.Helper()
	rig.write(t, "pkg/p_test.go", `package pkg

import "testing"

func TestPasses(t *testing.T) {}

func TestFails(t *testing.T) { t.Error("got 1; want 2") }
`)
	dirs := filepath.Join(t.TempDir(), "dirs")
	rig.write(t, "tagged/doc.go", "package tagged\n")
	rig.write(t, "tagged/t_test.go", "//go:build tier4\n\npackage tagged\n\nimport \"testing\"\n\nfunc TestTagged(t *testing.T) {}\n")
	rig.write(t, "sub/go.mod", "module example.com/sub\n\ngo 1.24\n")
	rig.write(t, "sub/s_test.go", fmt.Sprintf(`package sub

import (
	"os"
	"testing"
)

func TestDir(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(%q, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	file.WriteString(dir + "\n")
}
`, dirs))

	// outcome is what a tier's run gives: its log without elapsed times and its record's verdict.
	// A run that must stay on this machine names it as the call's host, since the farm is live.
	outcome := func(tier, wantCode int, wantHost string) (string, gateslot.RunRecord) {
		t.Helper()
		args := []string{"--tier", strconv.Itoa(tier)}
		if wantHost != "" {
			rig.awaitIdleFarm(t)
		} else {
			args = append(args, "--"+hostFlag, beamsetting.GateHostLocal)
		}
		out := rig.mustGate(t, wantCode, args...)
		log, err := os.ReadFile(summaryLogPath(t, out, tier))
		if err != nil {
			t.Fatal(err)
		}
		records := rig.records(t)
		record := records[len(records)-1]
		if record.Host != wantHost {
			t.Errorf("tier%d ran on %q; want %q, output %s", tier, record.Host, wantHost, out)
		}
		return durationPattern.ReplaceAllString(string(log), "N"), record
	}
	tiers := []struct{ tier, code int }{{0, 1}, {4, 1}, {5, 0}}
	var localLogs []string
	var localRecords []gateslot.RunRecord
	for _, tt := range tiers {
		log, record := outcome(tt.tier, tt.code, "")
		localLogs, localRecords = append(localLogs, log), append(localRecords, record)
	}
	if !strings.Contains(localLogs[0], "got 1; want 2") || !strings.Contains(localLogs[1], "lacks its tag") {
		t.Fatalf("local logs = %q; want the failing test's line and the missing tag's", localLogs)
	}

	for i, tt := range tiers {
		log, record := outcome(tt.tier, tt.code, rig.machine)
		if log != localLogs[i] {
			t.Errorf("tier%d log on the farm = %q; want the local %q", tt.tier, log, localLogs[i])
		}
		local := localRecords[i]
		if record.Command != local.Command || record.RunDir != local.RunDir || record.Passed != local.Passed ||
			record.Failed != local.Failed || !slices.Equal(record.Failures, local.Failures) {
			t.Errorf("tier%d record on the farm = %+v; want the local %+v", tt.tier, record, local)
		}
	}
	ran, err := os.ReadFile(dirs)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(ran))
	if len(lines) != 2 || lines[0] != filepath.Join(rig.prime, "sub") ||
		!strings.HasPrefix(lines[1], rig.ramRoot+"/") || !strings.HasSuffix(lines[1], "/tree/sub") {
		t.Errorf("tier5 ran in %q; want the prime's sub, then sub under a run's tree", lines)
	}

	rig.prebuiltCarriesTheCallersIdentity(t)
	rig.seeTheWorktree(t)
}

// prebuiltCarriesTheCallersIdentity checks that a farm run of the prebuilt `lym` reports the caller's revision and dirt.
func (r *farmRig) prebuiltCarriesTheCallersIdentity(t *testing.T) {
	t.Helper()
	root, err := scankit.ModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	sources, err := filepath.Glob(filepath.Join(root, "internal", "buildvcs", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		content, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		r.write(t, "internal/buildvcs/"+filepath.Base(source), string(content))
	}
	r.write(t, "cmd/lym/main.go", `package main

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/buildvcs"
)

func main() {
	id := buildvcs.Running()
	fmt.Printf("identity %s %t\n", id.Revision, id.Modified)
}
`)
	head := strings.TrimSpace(gitkit.Git(t, r.prime, "rev-parse", "HEAD"))
	// Tier6 has no run on record, so the call goes to the farm only while the farm is no later than this machine.
	r.awaitIdleFarm(t)

	out := r.mustGate(t, 0, "--tier", "6")

	log, err := os.ReadFile(summaryLogPath(t, out, 6))
	if err != nil {
		t.Fatal(err)
	}
	// The prime holds the fixture's uncommitted files, so it is dirty.
	if want := "identity " + head + " true"; !strings.Contains(string(log), want) {
		t.Errorf("log = %q; want %q", log, want)
	}
	if records := r.records(t); records[len(records)-1].Host != r.machine {
		t.Errorf("tier6 record = %+v; want a run on %s; the gate call printed:\n%s", records[len(records)-1], r.machine, out)
	}
}

// seeTheWorktree checks that a farm run sees the prime's edited, removed, untracked and linked files.
// It checks that the run sees the prime's ignore rules.
// It also checks that the run's new file comes back to the caller's worktree, as a run there leaves it.
// The run's ignored files do not come back, and the run removes its run directory.
func (r *farmRig) seeTheWorktree(t *testing.T) {
	t.Helper()
	r.write(t, "data.txt", "committed\n")
	r.write(t, "gone.txt", "committed\n")
	gitkit.Git(t, r.prime, "add", "data.txt", "gone.txt")
	gitkit.Git(t, r.prime, "commit", "-m", "fixture data")
	r.write(t, "data.txt", "edited\n")
	if err := os.Remove(filepath.Join(r.prime, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	r.write(t, "extra.txt", "untracked\n")
	if err := os.Symlink("data.txt", filepath.Join(r.prime, "data-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.prime, "run.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// One pattern lives in the repository's own exclude file and one in a global one, both outside the tree.
	infoExclude := strings.TrimSpace(gitkit.Git(t, r.prime, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude"))
	patterns, err := os.ReadFile(infoExclude)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.WriteFile(infoExclude, append(patterns, "\n*.by-info\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	globalExclude := filepath.Join(t.TempDir(), "excludes")
	if err := os.WriteFile(globalExclude, []byte("*.by-global\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitkit.Git(t, r.prime, "config", "core.excludesFile", globalExclude)
	marker := filepath.Join(t.TempDir(), "dir")
	r.write(t, "wt/wt_test.go", fmt.Sprintf(`package wt

import (
	"os"
	"strings"
	"testing"
)

func TestSeesTheWorktree(t *testing.T) {
	for name, want := range map[string]string{"../data.txt": "edited\n", "../extra.txt": "untracked\n"} {
		if got, err := os.ReadFile(name); err != nil || string(got) != want {
			t.Errorf("%%s = %%q, %%v; want %%q", name, got, err, want)
		}
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(dir, %q) {
		if target, err := os.Readlink("../data-link"); err != nil || target != "data.txt" {
			t.Errorf("link = %%q, %%v; want a link to data.txt", target, err)
		}
		if info, err := os.Stat("../run.sh"); err != nil || info.Mode()&0o111 == 0 {
			t.Errorf("run.sh = %%v, %%v; want an executable file", info, err)
		}
		if _, err := os.Stat("../gone.txt"); err == nil {
			t.Errorf("gone.txt exists; want the committed file the worktree lacks removed")
		}
		os.WriteFile(%q, []byte(dir), 0o644)
		os.WriteFile("left.txt", nil, 0o644)
		os.WriteFile("left.by-info", nil, 0o644)
		os.WriteFile("left.by-global", nil, 0o644)
	}
}
`, r.testRoot, marker))
	r.awaitIdleFarm(t)

	out := r.mustGate(t, 1, "--tier", "7")

	want := `gate test: tier7 left new untracked files in the worktree: "wt/left.txt";`
	if !strings.Contains(out, want) {
		t.Errorf("gate test = %s; want %q, naming that file alone", out, want)
	}
	if _, err := os.Stat(filepath.Join(r.prime, "wt", "left.txt")); err != nil {
		t.Errorf("stat of the stray file in the caller's worktree = %v; want it copied back, as a run there leaves it", err)
	}
	if err := os.Remove(filepath.Join(r.prime, "wt", "left.txt")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
	for _, ignored := range []string{"left.by-info", "left.by-global"} {
		if _, err := os.Stat(filepath.Join(r.prime, "wt", ignored)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat of the ignored file %s in the caller's worktree = %v; want it absent", ignored, err)
		}
	}
	if records := r.records(t); records[len(records)-1].Host != r.machine || records[len(records)-1].Passed != 1 {
		t.Errorf("last record = %+v; want a run on %s with its test passed; the gate call printed:\n%s", records[len(records)-1], r.machine, out)
	}
	// The RAM root is mounted in the server's own namespace, which its root directory in /proc reaches.
	serverRoot := filepath.Join("/proc", strconv.Itoa(r.server.Process.Pid), "root")
	if _, err := os.Stat(filepath.Join(serverRoot, r.ramRoot)); err != nil {
		t.Fatalf("stat of the farm's RAM root: %v", err)
	}
	// A tree listed as held shows the run took the base-tree path, which a whole-tree fallback never lists.
	peers := filepath.Join(serverRoot, r.ramRoot, lymdirs.FarmPeersDirName)
	held, err := filepath.Glob(filepath.Join(peers, "*", lymdirs.FarmTreeStoreDirName, "*", lymdirs.FarmTreeListName))
	if err != nil || len(held) != 1 {
		t.Errorf("the farm's tree store lists = %q, %v; want one hub's list of held trees", held, err)
	}
	// The test ran in the tree's wt directory, two levels below the run's directory.
	// The server keeps that directory under the same name in its peer's.
	run := filepath.Base(filepath.Dir(filepath.Dir(string(awaitFile(t, marker)))))
	eventually(t, "the run directory is gone", func() bool {
		left, err := filepath.Glob(filepath.Join(peers, "*", run))
		return err == nil && len(left) == 0
	})
}

// cancelAStalledClientAndCarryAPass checks that a client that takes no output has its run cancelled.
// A run beside it keeps its whole output.
// It also checks that a pass the farm gave is carried on a clean tree, which it commits.
func (r *farmRig) cancelAStalledClientAndCarryAPass(t *testing.T) {
	marks := t.TempDir()
	pidFile, started, release := filepath.Join(marks, "pid"), filepath.Join(marks, "started"), filepath.Join(marks, "release")
	stalled := blockedWriter{release: make(chan struct{})}
	var besideOutput bytes.Buffer
	beside := r.startLeaseRun(t, "echo up > '"+started+"'; while [ ! -e '"+release+"' ]; do sleep 0.1; done; echo beside; exit 3", &besideOutput)
	awaitFile(t, started)

	ended := r.startLeaseRun(t, "echo up > '"+pidFile+"'; ln -s /dev/zero '"+pidFile+".zero'; exec head -c 16777216 '"+pidFile+".zero'", stalled)
	awaitFile(t, pidFile)
	eventually(t, "the stalled run's command ends", func() bool { return len(farmkit.ProcessesNaming(t, pidFile)) == 0 })
	close(stalled.release)
	if got := <-ended; got.finished {
		t.Errorf("stalled run = %+v; want no result", got)
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := <-beside; got.err != nil || !got.finished || got.result.ExitCode != 3 || besideOutput.String() != "beside\n" {
		t.Errorf("run beside the stalled one = %+v with output %q; want its whole output and exit 3", got, besideOutput.String())
	}

	// A committed fixture leaves the tree clean, so a pass can be carried.
	gitkit.Git(t, r.prime, "add", "-A")
	gitkit.Git(t, r.prime, "commit", "-m", "fixture")
	before := len(r.records(t))
	r.awaitIdleFarm(t)

	first := r.mustGate(t, 0, "--tier", "0")
	second := r.mustGate(t, 0, "--tier", "0")
	records := r.records(t)[before:]
	if len(records) != 2 || records[0].Outcome != "passed" || records[0].Host != r.machine || records[0].Carried || !records[1].Carried {
		t.Errorf("records = %+v; want a passing run on %s, then a carried tier; the first gate call printed:\n%s\nthe second:\n%s",
			records, r.machine, first, second)
	}
}

// rerunLocallyAfterTheServerIsCut kills the farm server while a call's run of the blocking fixture, at marker, holds it.
// It checks that the call runs the tier once more on this machine, and that the farm's status then names no farm.
func (r *farmRig) rerunLocallyAfterTheServerIsCut(t *testing.T, marker string) {
	t.Helper()
	before := len(r.records(t))
	r.awaitIdleFarm(t)
	called := make(chan gateCall, 1)
	go func() {
		out, code, err := r.gate(callEnv(), "--tier", "8")
		called <- gateCall{out, code, err}
	}()
	awaitFile(t, marker)
	killServer(t, r.server)
	got := <-called

	if got.err != nil || got.code != 0 || !strings.Contains(got.out, "had no verdict on the farm; running it once more") {
		t.Fatalf("gate test = exit %d, %v, %s; want a local rerun that passes", got.code, got.err, got.out)
	}
	records := r.records(t)[before:]
	if len(records) != 2 || records[0].Outcome != gateslot.OutcomeNoVerdict || records[0].Host != r.machine || records[0].Failed != 0 ||
		records[1].Outcome != "passed" || !records[1].Rerun || records[1].Host != "" {
		t.Errorf("records = %+v; want a no-verdict one on %s with no failed test, then a passing local rerun; the gate call printed:\n%s",
			records, r.machine, got.out)
	}
	down := waitFarmStatus(t, r.lym, r.prime, r.paths, func(s farmStatusDoc) bool { return !s.Up })
	if !strings.HasPrefix(down.Reason, "no farm is connected") {
		t.Errorf("farm status after the farm was killed = %+v; want the no-farm reason", down)
	}
}

// endARunOfALostListener kills the listener while a run is on the farm.
// It checks that the run ends with no result and that the farm ends its command and removes its directory.
func (r *farmRig) endARunOfALostListener(t *testing.T) {
	marks := t.TempDir()
	pidFile, treeFile := filepath.Join(marks, "pid"), filepath.Join(marks, "tree")

	ended := r.startLeaseRun(t, "pwd > '"+treeFile+"'; echo up > '"+pidFile+"'; exec tail -f '"+pidFile+"'", io.Discard)
	awaitFile(t, pidFile)
	runDir := filepath.Dir(strings.TrimSpace(string(awaitFile(t, treeFile))))
	record, _, err := farmlisten.ReadState(r.paths)
	if err != nil {
		t.Fatal(err)
	}
	// A listener that is told to end cancels its runs itself, so it is killed outright and only the connection is lost.
	if err := syscall.Kill(record.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}

	if got := <-ended; got.finished {
		t.Errorf("run = %+v; want no result", got)
	}
	eventually(t, "the run's command ends", func() bool { return len(farmkit.ProcessesNaming(t, pidFile)) == 0 })
	// The RAM root is mounted in the server's own namespace, which its root directory in /proc reaches.
	onServer := filepath.Join("/proc", strconv.Itoa(r.server.Process.Pid), "root", runDir)
	eventually(t, "the run directory is gone", func() bool {
		_, err := os.Stat(onServer)
		return errors.Is(err, fs.ErrNotExist)
	})
}

// showAWaitThatMovesToThisMachine has a call of tier9 wait on the farm, whose slots a lease of the test holds.
// This machine's one slot is held for longer.
// It checks what `lym gate status` shows of the farm, the held slot and the waits.
// Once the local slot frees, the call must move its wait to this machine and pass there.
func (r *farmRig) showAWaitThatMovesToThisMachine(t *testing.T) {
	r.awaitIdleFarm(t)
	ctx, cancel := context.WithTimeout(context.Background(), farmCallBound)
	t.Cleanup(cancel)
	// A request for more slots than the farm has takes every one of them for an expected 100 s, so the call below queues.
	lease, err := farmlisten.RequestFarmLease(ctx, r.paths.Socket, farmwire.LeaseRequest{Slots: 1 << 16, Tier: "tier9", Worktree: r.prime, ExpectedSeconds: 100})
	if err != nil {
		t.Fatalf("RequestFarmLease() error = %v", err)
	}
	t.Cleanup(func() { _ = lease.Release() })
	// This machine's one slot is held by a tier1 run that an earlier tier1 run of 600 s says is long,
	// and an earlier tier9 run of 10 s gives both machines the same run time,
	// so the call below waits on the farm and moves to this machine once the slot frees.
	slot, err := hubgeom.GateSlots(r.hub.Location).Acquire(ctx, gateslot.Holder{Worktree: r.prime, Site: "parent", Tier: "tier1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = slot.Release() })
	for i, earlier := range []gateslot.RunRecord{{Tier: 1, WallSec: 600}, {Tier: 9, WallSec: 10}} {
		earlier.Command, earlier.Outcome = "true", "passed"
		earlier.Start = time.Now().Add(-time.Duration(i+1) * time.Hour)
		earlier.End = earlier.Start.Add(time.Minute)
		if _, err := gateslot.WriteRunRecord(runLogDirOf(r.hub.Location, true), earlier, nil, time.Now()); err != nil {
			t.Fatal(err)
		}
	}

	called := make(chan gateCall, 1)
	go func() {
		// The tree is clean and an earlier flow passed the same command on it, so only a live run waits.
		out, code, err := r.gate(callEnv(), "--tier", "9", "--no-carry")
		called <- gateCall{out, code, err}
	}()

	// A wait for a farm of another name, which only the record's own host can give status.
	elsewhere, err := gateslot.WriteWait(gateslot.WaitDir(r.prime), gateslot.Wait{Site: "elsewhere", PID: os.Getpid(), Started: time.Now(), Host: "another-farm"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(elsewhere) })

	farm := waitFarmStatus(t, r.lym, r.prime, r.paths, func(s farmStatusDoc) bool { return len(s.Holders) == 1 && s.Queue == 1 })
	if got := farm.Holders[0]; !farm.Up || farm.Reason != "" || got.Host != r.machine || got.Worktree != r.prime || got.Tier != "tier9" {
		t.Errorf("farm status = %+v; want an up farm held by tier9 of %s on %s", farm, r.prime, r.machine)
	}
	if got := farm.Holders[0]; got.Started == "" || got.ExpectedSeconds != 100 || farm.Slots != farm.Farms[0].Slots {
		t.Errorf("farm status = %+v; want the holder's start and expected 100 s, and the farm's slot count", farm)
	}
	out, code, err := lymbin.Run(r.lym, r.prime, farmCallBound, "gate", "status")
	if err != nil || code != 0 {
		t.Fatalf("gate status = exit %d, %v, %s", code, err, out)
	}
	var status struct {
		Held []struct {
			Host string `json:"host"`
			Site string `json:"site"`
		} `json:"held"`
		Waits []struct {
			Host string `json:"host"`
			Site string `json:"site"`
		} `json:"waits"`
	}
	for line := range strings.Lines(out) {
		if json.Unmarshal([]byte(line), &status) == nil && status.Held != nil {
			break
		}
	}
	if len(status.Held) != 1 || status.Held[0].Site != "parent" || status.Held[0].Host != r.machine {
		t.Errorf("gate status = %s; want the held local slot with host %s", out, r.machine)
	}
	waitHosts := map[bool][]string{}
	for _, wait := range status.Waits {
		waitHosts[wait.Site == "elsewhere"] = append(waitHosts[wait.Site == "elsewhere"], wait.Host)
	}
	if !slices.Equal(waitHosts[false], []string{r.machine}) || !slices.Equal(waitHosts[true], []string{"another-farm"}) {
		t.Errorf("gate status = %s; want one wait for the farm on %s and one on another-farm", out, r.machine)
	}

	if err := slot.Release(); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	got := <-called
	want := "tier9 moves its wait from the farm " + r.machine + " to this machine"
	if got.err != nil || got.code != 0 || !strings.Contains(got.out, want) {
		t.Fatalf("gate test = exit %d, %v, %s; want a pass that prints %q", got.code, got.err, got.out, want)
	}
	if status := waitFarmStatus(t, r.lym, r.prime, r.paths, func(s farmStatusDoc) bool { return s.Queue == 0 }); len(status.Holders) != 1 {
		t.Errorf("farm status = %+v; want the call's request gone from the queue and the test's lease still held", status)
	}
	// The earlier records start an hour back with no wait, so the call's own record sorts last.
	if records := r.records(t); records[len(records)-1].Tier != 9 || records[len(records)-1].Host != "" || records[len(records)-1].Outcome != "passed" {
		t.Errorf("last record = %+v; want the call's passing run of tier9 on this machine", records[len(records)-1])
	}
	if err := lease.Release(); err != nil {
		t.Errorf("Release() of the farm lease error = %v", err)
	}
}
