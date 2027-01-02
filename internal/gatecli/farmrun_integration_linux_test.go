// farmrun_integration_linux_test.go runs `lym gate test` against a real listener and farm server:
// the listener's life cycle, the flows that place, lease and end runs, and those that check a run against the worktree.
// It also holds the rig the package's Linux farm tests build on.

package gatecli

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/mod/sumdb/dirhash"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

const (
	// farmCallBound bounds one `lym` call of these tests, a farm run's cold build included.
	farmCallBound = 5 * time.Minute
	// farmSocketLimit is the longest unix socket path the listener can listen on.
	farmSocketLimit = 107
)

// farmTestWait is the wait the flows give a listener's drain and a pair's wait for that drain.
// It stands in place of their production waits.
const farmTestWait = "1s"

// farmWaitEnv is the environment entry that gives a listener a call starts, and a pair's wait for a drain, farmTestWait.
var farmWaitEnv = farmlisten.TestWaitEnv + "=" + farmTestWait

// farmSharedDir is a directory the non-root farm servers of this test binary share, made on first use.
// It lies in the binary's run directory, which is removed after the run.
type farmSharedDir struct {
	// pattern is the directory's name pattern, as lymtemp.MkdirTemp takes it.
	pattern string
	// fill, when set, puts the directory's first content in place before any server gets its path.
	fill func(dir string) error
	once sync.Once
	dir  string
	err  error
}

// path returns the directory, with no symlink in its path, which the first call makes and fills.
func (d *farmSharedDir) path(t testing.TB) string {
	t.Helper()
	d.once.Do(func() {
		if d.dir, d.err = lymtemp.MkdirTemp(d.pattern); d.err == nil {
			d.dir, d.err = filepath.EvalSymlinks(d.dir)
		}
		if d.err == nil && d.fill != nil {
			d.err = d.fill(d.dir)
		}
	})
	if d.err != nil {
		t.Fatalf("make the farm servers' shared directory %s: %v", d.pattern, d.err)
	}
	return d.dir
}

// farmToolchains is the toolchain parent the farm servers of this test binary share.
// It holds this machine's Go from the start, so no listener sends that toolchain to a server that uses it.
var farmToolchains = &farmSharedDir{pattern: "tc-", fill: linkInstalledGo}

// linkInstalledGo links this machine's Go distribution into the toolchain parent dir, as a farm keeps it.
func linkInstalledGo(dir string) error {
	languages := gateslot.FarmFacts(langtable.Shipped())
	toolchain, root, err := farmcaller.CallerToolchain(context.Background(), languages, farmwire.LanguageGo, "")
	if err != nil {
		return err
	}
	if toolchain, err = farmcaller.WithDigest(languages, toolchain, root); err != nil {
		return err
	}
	return fslink.CreateDirLink(filepath.Join(dir, netdirs.FarmToolchainDirName(string(toolchain.Language)), toolchain.DirName()), root)
}

// farmCaches holds every language's caches for the farm servers of this test binary,
// so a server's run finds the builds and the modules or packages an earlier server's runs left.
var farmCaches = &farmSharedDir{pattern: "cc-"}

// sharedFarmFlags returns the serve flags that give a test server the directories this test binary's servers share.
// These are the toolchain parent, unless ownToolchains is set, and the caches, unless ownCaches is set.
func sharedFarmFlags(t testing.TB, ownToolchains, ownCaches bool) []string {
	t.Helper()
	var flags []string
	if !ownToolchains {
		flags = append(flags, farmwire.TestToolchainsFlag, farmToolchains.path(t))
	}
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
	// diskPeers is the directory of the server's disk root that holds the files of its peers' hubs on disk.
	diskPeers string
	paths     farmlisten.Paths
	machine   string
	// server is the farm server last connected to the rig's listener, and stopCarrying ends its farm connections.
	server       *exec.Cmd
	stopCarrying func()
	// ownToolchains gives the rig's farm servers a toolchain parent below their test root, which starts empty.
	// It must be set to have the listener send this machine's Go.
	ownToolchains bool
	// ownCaches keeps the caches of the rig's farm servers unshared in their RAM roots.
	// It must be set to read what a farm with empty caches lacks.
	ownCaches bool
	// serverUmask, when set, is the umask in octal the rig's farm servers start under.
	// The test process keeps its own.
	serverUmask string
	// listenerEnv holds environment entries the listener the rig starts runs with.
	listenerEnv []string
	// stateHome is the rig's own state home, which holds the record of the rig's farm peer.
	stateHome string
	// marks is the one directory outside the farm's own that a run on the rig's farm may write.
	marks string
}

// newMarks makes a directory in which a run on the rig's farm can leave files for the test.
func (r *farmRig) newMarks(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(r.marks, "m-")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// diskFarmFlags returns the serve flags that have a rig's server treat this binary's temporary files as a farm's disk.
// Its runs then write none of them but the rig's marks and the shared caches, whatever file system holds them.
func (r *farmRig) diskFarmFlags(t *testing.T) []string {
	t.Helper()
	dir, err := lymtemp.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	return []string{"-test-read-only", dir, "-test-writable", r.marks}
}

// rigPeerName is the machine name of the peer a farm rig's record holds.
const rigPeerName = farmkit.FarmPeer

// stateHomeEntry returns the environment entry that points a call at the rig's own state home.
func (r *farmRig) stateHomeEntry() string {
	return standalonestate.StateHomeEnv + "=" + r.stateHome
}

// newShortHub copies a hub with the pairs named by slug into a short temp directory that is removed with the test.
func newShortHub(t *testing.T, pairs ...string) *hubforge.Hub {
	t.Helper()
	h := hubforge.CopyHub(hubforge.WithShortTempDir(t), hubforge.Shape{Anchor: ".", Pairs: pairs})
	testmain.KillPushersOnCleanup(t, h.Path)
	return h
}

// newFarmRig builds the binaries and a hub whose prime holds a fixture Go module
// and whose gate config declares tier0 over ./pkg.
// The hub holds the pairs named by slug.
// The rig weighs farmTreeUnits, unless t holds units already.
func newFarmRig(t *testing.T, pairs ...string) *farmRig {
	t.Helper()
	holdHeavyTree(t, farmTreeUnits)
	farm := lymbin.InstallFarm(t, lymbin.Build(t))
	h := newShortHub(t, pairs...)
	testRoot := newFarmTestRoot(t)
	machine, err := machinename.Name()
	if err != nil {
		t.Fatal(err)
	}
	marks, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rig := &farmRig{
		hub: h, prime: h.PrimeWorktree(), lym: farm, farm: farm, testRoot: testRoot,
		ramRoot: filepath.Join(testRoot, "ram"), paths: farmPaths(h.Location), machine: machine, stateHome: t.TempDir(),
		diskPeers: filepath.Join(filepath.Dir(farm), netdirs.FarmDiskRootDirName, netdirs.FarmPeersDirName),
		marks:     marks,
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

// waitFarmStatus returns the farm object of `lym gate status` run in dir once holds reports true of it.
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

// dotnetFarmRig is a farm rig whose prime holds the C# fixture, with the calls that restore and gate it.
type dotnetFarmRig struct {
	*farmRig
	// hubCache is this machine's global packages folder for every dotnet the rig runs, so the operator's stays untouched.
	hubCache string
	// restore restores the fixture from the feed and the test packages, which writes its lock files.
	// The packages go into hubCache, apart from those of a project that names a packages folder of its own.
	restore func(t *testing.T)
	// gate runs tier0 with args, wants it to exit with want, and returns its output and the run records of the call.
	// The records are those sharing the call id of the hub's latest, in the order they were written.
	// There are none while the hub holds no record, as after a call refused before any run.
	gate func(t *testing.T, want int, args ...string) (string, []gateslot.RunRecord)
}

// declareDotnetTier sets the rig's tier0 to run command over the C# fixture's test project.
func (r *farmRig) declareDotnetTier(t *testing.T, command string) {
	t.Helper()
	setGateKey(t, r.hub, configengine.LayerDefault, "tiers.tier0",
		`{command: "`+command+`", all_targets: `+farmDotnetTestProject+`, dir: `+farmDotnetDir+`, counter: vstest, timeout_min: 5}`)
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
	for name, content := range farmDotnetFixture(framework) {
		rig.write(t, farmDotnetDir+"/"+name, content)
	}
	// A nuget.config reaches the farm only as a committed file, and only a committed source could be converted there.
	gitkit.Git(t, rig.prime, "add", farmDotnetDir+"/nuget.config", farmDotnetDir+"/.gitattributes", farmDotnetDir+"/Library.Tests/GreeterTests.cs")
	gitkit.Git(t, rig.prime, "commit", "-m", "fixture package source")
	setGateKey(t, rig.hub, configengine.LayerDefault, gateslot.LanguagesKey, "{dotnet: {}}")
	rig.declareDotnetTier(t, "dotnet test {targets}")
	resolvingFeed := writeResolvingFeed(t)
	hubCache := t.TempDir()
	// An inherited RestorePackagesPath would win over hubCache. Empty, it also leaves a project's own in force.
	// This machine reads an empty folder in place of the fixture's source, so its audit has nothing to fail on.
	// The variable stays here, so a farm run restores against the source itself.
	dotnetCallEnv := append(dotnetEnv(), "NUGET_PACKAGES="+hubCache, "RestorePackagesPath=", "RestoreSources="+t.TempDir(), "DOTNET_CLI_HOME="+t.TempDir())
	// The fixture's tests expect the decimal comma of this culture, which .NET takes from these variables.
	dotnetCallEnv = append(dotnetCallEnv, "LANG=nb_NO.UTF-8", "LC_ALL=nb_NO.UTF-8")
	for _, off := range proc.BuildServerOffEnv {
		dotnetCallEnv = append(dotnetCallEnv, off.Name+"="+off.Value)
	}
	return &dotnetFarmRig{
		farmRig:  rig,
		hubCache: hubCache,
		restore: func(t *testing.T) {
			t.Helper()
			run := func(dir string, words ...string) {
				t.Helper()
				cmd := execkit.Command(dotnet, words...)
				cmd.Dir, cmd.Env = dir, append(os.Environ(), dotnetCallEnv...)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("dotnet %q for the fixture: %v\n%s", words, err, out)
				}
			}
			// The SDK resolver and a tool restore read their source from a nuget.config alone,
			// so a project beside the hub fetches what the fixture needs of them into hubCache.
			outside := t.TempDir()
			for name, content := range map[string]string{
				"nuget.config":              `<configuration><packageSources><clear /><add key="feed" value="` + resolvingFeed + `" /></packageSources></configuration>`,
				".config/dotnet-tools.json": farmDotnetToolManifest,
				"Outside.csproj": `<Project Sdk="Microsoft.NET.Sdk"><Sdk Name="Fixture.Sdk" Version="1.0.0" />` +
					`<PropertyGroup><TargetFramework>` + framework + `</TargetFramework></PropertyGroup></Project>`,
			} {
				filekit.WriteIn(t, outside, name, content)
			}
			run(outside, "restore")
			run(outside, "tool", "restore")
			// The last restore is the plain one, so no restore result names what the Release configuration adds.
			fixture := filepath.Join(rig.prime, farmDotnetDir)
			sources := []string{"--source", feed, "--source", resolvingFeed, "--source", machinePackages}
			run(fixture, append([]string{"restore", farmDotnetTestProject, "-p:Configuration=Release"}, sources...)...)
			run(fixture, append([]string{"restore", farmDotnetTestProject}, sources...)...)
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

// awaitProvisioned waits until the farm the listener holds has met the hub's provisioning,
// and fails the test if the farm refuses it,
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

// approve rewrites the sender's record to hold peers and no other.
func (l *peerLink) approve(t *testing.T, peers ...peerengine.Peer) {
	t.Helper()
	writeSenderRecord(t, l.rig.stateHome, peers...)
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
	marks := l.rig.newMarks(t)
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

// startFarm readies the hub's listener and starts the farm server.
// The server's policy has a one-slot pool and accepts the kit's peer.
// It then waits for the server's report.
func (l *peerLink) startFarm(t *testing.T) {
	t.Helper()
	l.policyPath = farmkit.PolicyFile(t, peerPolicy(farmkit.Origin, 1))
	l.serverFlags = []string{"-test-policy", l.policyPath, "-test-policy-recheck", "1s"}
	l.rig.enableFarm(t)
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

// endListener ends the hub's farm listener.
func (r *farmRig) endListener(t *testing.T) {
	t.Helper()
	if _, err := runproc.EndRole(fabriclayout.RunProcDir(r.hub.Location.HubPath), runproc.HubOwner, runproc.RoleFarmListener, os.Getpid()); err != nil {
		t.Errorf("EndRole() error = %v", err)
	}
}

// enableFarm turns the hub's farm on.
func (r *farmRig) enableFarm(t *testing.T) {
	t.Helper()
	setGateKey(t, r.hub, configengine.LayerDefault, gateslot.FarmEnabledKey, "true")
}

// readyListener turns the hub's farm on, links the rig's peer and makes the hub's token, and leaves a live listener.
func (r *farmRig) readyListener(t *testing.T) {
	t.Helper()
	r.enableFarm(t)
	writeSenderRecord(t, r.stateHome, farmPeer(rigPeerName, peerLinkFarmSSH))
	if _, err := ensureFarmToken(farmTokenPath(r.hub.Location), rand.Reader); err != nil {
		t.Fatal(err)
	}
	r.replaceListener(t)
}

// replaceListener runs `lym gate farm replace-listener` in the prime, in the environment of the rig's listener.
// It returns the call's output.
func (r *farmRig) replaceListener(t *testing.T) string {
	t.Helper()
	env := append(callEnv(r.listenerEnv...), r.stateHomeEntry())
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

// startServer starts a farm server with flags beside the test root testRoot, and connects it to the rig's listener.
// The returned stop ends the server's farm connections and opens no other.
// The server keeps its toolchains and caches where the test binary's servers share them, unless the rig keeps its own.
// Its runs find the test binary's temporary files on a read-only disk, but for the rig's marks.
func (r *farmRig) startServer(t *testing.T, binary, testRoot string, flags ...string) (server *exec.Cmd, stop func()) {
	t.Helper()
	token, err := readFarmToken(farmTokenPath(r.hub.Location))
	if err != nil {
		t.Fatal(err)
	}
	stderr, read := captureStderr(t)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("farm server stderr:\n%s", read())
		}
	})
	argv := slices.Concat(
		[]string{binary, farmwire.FarmCommand, farmwire.ServeMode, "-test-root", testRoot},
		sharedFarmFlags(t, r.ownToolchains, r.ownCaches), r.diskFarmFlags(t), farmkit.ProbeFlags(t), flags,
	)
	if r.serverUmask != "" {
		// The shell sets the umask and execs the server in its place, so the server keeps the pid StartFarm returns.
		argv = slices.Concat([]string{"/bin/sh", "-c", "umask " + r.serverUmask + ` && exec "$0" "$@"`}, argv)
	}
	server = lymbin.StartFarm(t, argv, stderr)
	return server, farmkit.Carry(t, r.paths.Farms, lymbin.FarmServerAt(farmkit.StatusDir(testRoot)), farmkit.Pairing(token))
}

// startFarm readies the listener, starts the farm server with flags and waits until the listener holds it.
func (r *farmRig) startFarm(t *testing.T, flags ...string) *exec.Cmd {
	t.Helper()
	r.readyListener(t)
	r.connect(t, flags...)
	return r.server
}

// connect starts the farm server with flags on the rig's listener, and waits until the listener holds it.
// It ends the farm connections of the server connected before, so one server at a time takes them.
func (r *farmRig) connect(t *testing.T, flags ...string) {
	t.Helper()
	if r.stopCarrying != nil {
		r.stopCarrying()
	}
	r.server, r.stopCarrying = r.startServer(t, r.farm, r.testRoot, flags...)
	r.awaitState(t, "the farm is connected", func(s farmlisten.State) bool { return len(s.Farms) == 1 })
}

// peerCapFlags returns the serve flag that gives the server a policy capping the kit's peer at slots, the farm's pool.
// A flag given after the kit's own policy flag wins.
func peerCapFlags(t *testing.T, slots int) []string {
	t.Helper()
	return []string{"-test-policy", farmkit.PolicyFile(t, farmkit.PeerPolicy(slots))}
}

// reconnect starts a farm server again on the rig's listener, once the listener holds no farm.
// It waits until the listener holds the new one.
func (r *farmRig) reconnect(t *testing.T, flags ...string) {
	t.Helper()
	r.awaitState(t, "the lost farm is dropped", func(s farmlisten.State) bool { return len(s.Farms) == 0 })
	r.connect(t, flags...)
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
// It waits at most bound, and what describes the state waited for.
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

// callEnv returns the environment entries that keep a `lym` call
// from reading as an agent's or as one inside an enclosing slot, followed by extra.
// They also clear every lym variable the test process inherited, so the session that runs the tests steers no call.
// They give a listener the call starts the flows' short drain wait.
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
// It is safe to call from a goroutine other than the test's.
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
	// The records of two calls within one second can be read out of the order their waits began.
	slices.SortStableFunc(records, func(a, b gateslot.RunRecord) int { return a.WaitStart.Compare(b.WaitStart) })
	return records
}

// awaitIdleFarm waits until the farm holds no run and queues none.
// It must precede a call that has to run on the farm:
// a holder of an earlier run that has not yet left the farm's queue can send that call to this machine.
func (r *farmRig) awaitIdleFarm(t *testing.T) {
	t.Helper()
	waitFarmStatus(t, r.lym, r.prime, r.paths, func(s farmStatusDoc) bool { return len(s.Holders) == 0 && s.Queue == 0 })
}

// awaitFile returns the content of the file at path once it is not empty.
// The wait allows for a farm run that writes the file only after its cold build.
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
// The lease is released once the run ends.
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
		sendWhole := func(w io.Writer) error {
			_, err := worktreeTree{root: r.prime}.Write(w, treeDelta{})
			return err
		}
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

// Write implements io.Writer.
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

//lym:only finalize
func TestFarmListenerLifeCycle(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	// No run of this flow builds or tests Go code.
	holdHeavyTree(t, lightTreeUnits)
	rig := newFarmRig(t)
	rig.declareTier(t, "tier6", `command: "true {targets}", all_targets: ./pkg`)

	rig.checkNoListenerStartsWithNoChosenPeerOrWithTheFarmOff(t)
	rig.readyListener(t)
	rig.replaceAnIdleListenerOfAnotherBinary(t)
	rig.endListener(t)
	rig.startOnceUnderConcurrentCalls(t)
	rig.refuseASecondFarmAndDrain(t)
	rig.runOnTheFarmThroughAListenerRestart(t)
	rig.replaceTheListenerAfterItsActiveRun(t)
}

// runOnTheFarmThroughAListenerRestart replaces the lym binary while a run holds the farm, so the listener drains.
// A farm-first call started during the drain must wait, start the next listener once the drain ends and run on the farm.
// From this call on, the rig's farm servers run from an install of their own, which the replaced binary leaves as it is.
// It kills the farm server it started.
func (r *farmRig) runOnTheFarmThroughAListenerRestart(t *testing.T) {
	t.Helper()
	r.farm = lymbin.InstallFarm(t, r.lym)
	server := r.startFarm(t)
	marks := r.newMarks(t)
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
	pollkit.WaitFor(t, eventualBound, eventualInterval, "the call waits for the listener", func() bool { return strings.Contains(read(), "tier6 waits for a linked peer that can take it") })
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

// checkNoListenerStartsWithNoChosenPeerOrWithTheFarmOff checks when a call starts no listener.
// With no chosen peer it starts none and makes no token, and with the farm off it starts none.
func (r *farmRig) checkNoListenerStartsWithNoChosenPeerOrWithTheFarmOff(t *testing.T) {
	t.Helper()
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
	requireNoListener("with no chosen peer")
	if FarmPaired(r.hub.Location) {
		t.Error("FarmPaired() after a call with no chosen peer = true; want no token made")
	}
	setGateKey(t, r.hub, configengine.LayerDefault, gateslot.FarmEnabledKey, "false")
	if _, err := ensureFarmToken(farmTokenPath(r.hub.Location), rand.Reader); err != nil {
		t.Fatal(err)
	}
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

// refuseASecondFarmAndDrain connects one farm to the rig's listener and has a second refused.
// It drains the listener while a run is active.
// It checks the status after each change, and ends the two servers it started.
func (r *farmRig) refuseASecondFarmAndDrain(t *testing.T) {
	t.Helper()
	first, stopFirst := r.startServer(t, r.farm, r.testRoot)
	r.awaitState(t, "the farm is connected", func(s farmlisten.State) bool { return len(s.Farms) == 1 })
	// The second server has a lock in its own install directory and a socket below its own test root.
	second, stopSecond := r.startServer(t, lymbin.InstallFarm(t, r.farm), newFarmTestRoot(t))
	r.awaitState(t, "a second farm is refused", func(s farmlisten.State) bool { return s.Refused != nil && len(s.Farms) == 1 })
	refused := waitFarmStatus(t, r.lym, r.prime, r.paths, func(farmStatusDoc) bool { return true }).Refused
	if refused == nil || refused.Machine != r.machine || refused.At == "" || refused.WayForward != "stop the farm server on that machine, or end the connected one" {
		t.Errorf("farm status refused = %+v; want %s refused with the way forward", refused, r.machine)
	}

	marks := r.newMarks(t)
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
	pollkit.WaitFor(t, eventualBound, eventualInterval, "the drained listener exits", func() bool {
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

	// A directory that is not empty stands where the farm socket goes, so no listener can listen there.
	held := filepath.Join(string(r.paths.Farms), "held")
	if err := os.RemoveAll(string(r.paths.Farms)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(held, 0o700); err != nil {
		t.Fatal(err)
	}
	setGateKey(t, r.hub, configengine.LayerDefault, gateslot.FarmEnabledKey, "true")
	out := r.mustGate(t, 0, "--tier", "6")
	for _, want := range []string{"cannot start the farm listener", "cannot listen on the socket " + string(r.paths.Farms), "not the farm"} {
		if !strings.Contains(out, want) {
			t.Errorf("gate test with the farm socket held = %s; want it to hold %q", out, want)
		}
	}
	for _, path := range []string{held, string(r.paths.Farms)} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	// A server left running would take the next start in its install directory for its own.
	stopFirst()
	stopSecond()
	killServer(t, first)
	killServer(t, second)
}

// declareTiersOfOneBuild declares a build that writes into an ignored directory.
// It also declares tier8 and tier9, which share that build and pass only from its output.
// The build's output holds `build-42-ran`, which its command line does not.
func (r *farmRig) declareTiersOfOneBuild(t *testing.T) {
	t.Helper()
	r.write(t, "built/.gitignore", "*\n!.gitignore\n")
	setGateKey(t, r.hub, configengine.LayerDefault, gateslot.LanguagesKey, `{none: {build: {command: "echo build-$((40+2))-ran; : > built/output", timeout_min: 1}}}`)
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
	requireReusedBuild(t, out, 9)
}

// requireReusedBuild checks the log of tier that out, what a gate call printed, names.
// It must say that the farm run of tier started from the build an earlier run of the call left.
func requireReusedBuild(t *testing.T, out string, tier int) {
	t.Helper()
	log, err := os.ReadFile(summaryLogPath(t, out, tier))
	if err != nil {
		t.Fatal(err)
	}
	if want := tierName(tier) + " on the farm reused the build an earlier run of this call left there"; !strings.Contains(string(log), want) {
		t.Errorf("%s log = %q; want %q; the gate call printed:\n%s", tierName(tier), log, want, out)
	}
}

// replaceTheListenerAfterItsActiveRun checks a gate call that makes the hub a new token while a run is active.
// The call leaves the listener to drain until that run has ended, and a later call starts a new listener on the token.
// Before that, the farm it connects takes a call whose tiers share one build.
func (r *farmRig) replaceTheListenerAfterItsActiveRun(t *testing.T) {
	t.Helper()
	// The tiers are declared before the farm connects:
	// the listener can read a config file half rewritten as one with the farm off, and drain.
	r.declareTiersOfOneBuild(t)
	r.startFarm(t)
	r.buildOnceForTwoTiers(t)
	marks := r.newMarks(t)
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
	if err := os.Remove(farmTokenPath(r.hub.Location)); err != nil {
		t.Fatal(err)
	}

	// A call of host local makes the token and neither starts nor waits for a listener.
	r.mustGate(t, 0, "--"+hostFlag, beamsetting.GateHostLocal, "--tier", "6")
	r.awaitState(t, "the listener drains for the new token", func(s farmlisten.State) bool { return s.Draining && s.ActiveRuns == 1 })
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if got := <-ended; got.err != nil || !got.finished || got.result.ExitCode != 0 {
		t.Errorf("active run = %+v; want a passing result", got)
	}
	pollkit.WaitFor(t, eventualBound, eventualInterval, "the drained listener exits", func() bool {
		held, err := farmlisten.Held(r.paths)
		if err != nil {
			t.Fatal(err)
		}
		return !held
	})

	r.mustGate(t, 0, "--tier", "6")
	token, err := readFarmToken(farmTokenPath(r.hub.Location))
	if err != nil {
		t.Fatal(err)
	}
	if record, _, err := farmlisten.ReadState(r.paths); err != nil || record.PID == old.PID || record.TokenSHA256 != farmlisten.TokenDigest(token) {
		t.Errorf("listener state = %+v, %v; want another pid than %d on the new token", record, err, old.PID)
	}
}

// durationPattern matches the elapsed times in a test run's output.
var durationPattern = regexp.MustCompile(`\d+(\.\d+)?m?s\b`)

//lym:only finalize
func TestFarmLeaseFlowsOnOneLiveFarm(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	rig := newFarmRig(t)
	blocked := rig.writeBlockingFixture(t)
	// Every tier the flows run is declared, and the gate's one local slot set, before the listener starts:
	// the listener can read a config file half rewritten as one with the farm off, and drain.
	rig.declareTier(t, "tier8", `command: "go test -json {targets}", all_targets: ./cut`)
	rig.declareTier(t, "tier9", `command: "go test -json {targets}", all_targets: ./pkg`)
	meeting := rig.writeMeetingFixture(t)
	// One local slot lets the status flow hold every slot of this machine.
	setGateKey(t, rig.hub, configengine.LayerDefault, gateslot.SlotsKey, "1")
	rig.readyListener(t)
	cases := fallbackCases()

	// The fallback rows that need a listener with no farm run first, before the server connects.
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
	rig.runTiersOfTwoMachinesAtOnce(t, meeting)
	rig.cancelTiersOfTwoMachines(t, meeting)
	// The flows that cut the server and kill the listener run last, the server started again between them.
	t.Run("RerunsLocallyAfterTheServerIsCut", func(t *testing.T) { rig.rerunLocallyAfterTheServerIsCut(t, blocked) })
	rig.reconnect(t, peerCapFlags(t, 2)...)
	t.Run("EndsARunOfALostListener", rig.endARunOfALostListener)
}

//lym:only finalize
func TestFarmWorktreeFlowsOnOneLiveFarm(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	rig := newFarmRig(t, hubforge.TemplatePairSlug)
	// The runs of these flows pass on the farm only with the Go the listener sends it.
	rig.ownToolchains = true
	// Every tier the flows run is declared before the listener starts:
	// the listener can read a config file half rewritten as one with the farm off, and drain.
	rig.declareTier(t, "tier4", `command: "go test -json {targets}", all_targets: ./tagged`)
	rig.declareTier(t, "tier5", `command: "go test -json {targets}", all_targets: ./..., dir: sub`)
	rig.declareTier(t, "tier6", `command: "\"$LYM_PREBUILT_LYM\"", prebuilt_lym: true`)
	rig.declareTier(t, "tier7", `command: "go test -json {targets}", all_targets: ./wt`)
	rig.declareTier(t, "tier9", `command: "go test -count=1 -json {targets} {args}", all_targets: ./watched`)
	setGateKey(t, rig.hub, configengine.LayerDefault, "gates."+gateslot.FinalizeGateKey, "{tiers: [9], scope: all}")
	rig.declareFarmDataTier(t)
	rig.startFarm(t)

	t.Run("MatchesLocalAndSeesTheWorktree", func(t *testing.T) { matchLocalAndSeeTheWorktree(t, rig) })
	t.Run("GetsTheDataDirectoryItLists", func(t *testing.T) { getTheDataDirectoryItLists(t, rig) })
	// This flow commits in the prime, so it runs last.
	t.Run("ALandingStartsNothingHereForAWatchedTestItSkips", func(t *testing.T) { landASkippedWatchedTest(t, rig) })
}

// landASkippedWatchedTest runs tier9 in the hub's pair over a watched test that skips on the farm and passes here,
// so the farm is expected to skip it.
// It then checks that a landing whose change leaves the test alone starts nothing for it on this machine.
func landASkippedWatchedTest(t *testing.T, rig *farmRig) {
	t.Helper()
	// A hub honors `//lym:watch` only when it lists Go.
	setGateKey(t, rig.hub, configengine.LayerDefault, gateslot.LanguagesKey, "{go: {}}")
	rig.write(t, "go.mod", farmFixtureModule)
	rig.write(t, "watched/w_test.go", fmt.Sprintf(`package watched

import (
	"os"
	"strings"
	"testing"
)

func TestBeside(t *testing.T) {}

//lym:watch *.sql
func TestWatched(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(dir, %q) {
		t.Skip("uv is not on PATH")
	}
}
`, rig.testRoot))
	gitkit.Git(t, rig.prime, "add", "go.mod", "watched/w_test.go")
	gitkit.Git(t, rig.prime, "commit", "-m", "watched fixture", "--", "go.mod", "watched/w_test.go")
	gitkit.Git(t, rig.prime, "push", "--quiet", "origin", "HEAD")
	// The pair is a copy of the rig whose calls run in the pair's worktree, which has the prime's branch as its parent.
	pair := *rig
	pair.prime = rig.hub.PairCodeWorktree(hubforge.TemplatePairSlug)
	gitkit.Git(t, pair.prime, "merge", "--no-edit", strings.TrimSpace(gitkit.Git(t, rig.prime, "rev-parse", "HEAD")))
	lastRecord := func() gateslot.RunRecord {
		records := pair.records(t)
		return records[len(records)-1]
	}

	pair.awaitIdleFarm(t)
	first := pair.mustGate(t, 0, "--tier", "9", "--all")
	if record := lastRecord(); record.Host != rig.machine || record.SkippedRerun == nil {
		t.Fatalf("tier9 record = %+v; want a run on %s whose skipped test ran here; the gate call printed:\n%s", record, rig.machine, first)
	}

	pair.write(t, "note.txt", "a change no pattern matches\n")
	pair.awaitIdleFarm(t)
	landing := pair.mustGate(t, 0, "--gate", gateslot.FinalizeGateKey)

	if record := lastRecord(); record.GateKey != gateslot.FinalizeGateKey || record.Host != rig.machine || record.SkippedRerun != nil {
		t.Errorf("landing record = %+v; want a run on %s with no local run of a skipped test", record, rig.machine)
	}
	if want := "tier9 skips TestWatched"; !strings.Contains(landing, want) || strings.Contains(landing, "beside the farm run") {
		t.Errorf("landing printed:\n%s\nwant %q and no run beside the farm's", landing, want)
	}
}

// writeBlockingFixture writes the package cut, whose one test blocks for an hour when it runs on the farm.
// It returns the file that test writes once it blocks.
func (r *farmRig) writeBlockingFixture(t *testing.T) string {
	t.Helper()
	marker := filepath.Join(r.newMarks(t), "running")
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

// meetingFixture is the package meet, whose one test ends only once it has run on the farm and on this machine at once.
// The files in its directory tell the test what to do and say which of the two runs have started.
type meetingFixture struct{ dir string }

// writeMeetingFixture writes the package meet and a landing's gate that runs it as tier2, which may go to the farm,
// and as tier4, which stays on this machine.
func (r *farmRig) writeMeetingFixture(t *testing.T) meetingFixture {
	t.Helper()
	meeting := meetingFixture{r.newMarks(t)}
	r.write(t, "meet/meet_test.go", fmt.Sprintf(`package meet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMeetsTheOtherMachine(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	side, other := "here", "farm"
	if strings.HasPrefix(dir, %q) {
		side, other = other, side
	}
	marks := %q
	if err := os.WriteFile(filepath.Join(marks, side), []byte("running"), 0o644); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(marks, other)); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run on the side %%s never started beside this one", other)
		}
	}
	mode, err := os.ReadFile(filepath.Join(marks, "mode"))
	if err != nil {
		t.Fatal(err)
	}
	switch string(mode) {
	case side:
		t.Fatal("told to fail on this side")
	case "hold":
		time.Sleep(time.Hour)
	}
}
`, r.testRoot, meeting.dir))
	r.declareTier(t, "tier2", `command: "go test -count=1 -json {targets}", all_targets: ./meet`)
	r.declareTier(t, "tier4", `command: "go test -count=1 -json {targets}", all_targets: ./meet, farm: false`)
	setGateKey(t, r.hub, configengine.LayerDefault, "gates."+gateslot.FinalizeGateKey, "{tiers: [2, 4], scope: all}")
	return meeting
}

// prepare readies the fixture for a call in which the side mode names fails, both hold or, for any other mode, both pass.
func (m meetingFixture) prepare(t *testing.T, mode string) {
	t.Helper()
	for _, side := range []string{"farm", "here"} {
		if err := os.Remove(filepath.Join(m.dir, side)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(m.dir, "mode"), []byte(mode), 0o644); err != nil {
		t.Fatal(err)
	}
}

// meetingArgs are the words of the landing's gate call over the meeting fixture, whose passes are never carried.
var meetingArgs = []string{"--gate", gateslot.FinalizeGateKey, "--no-carry"}

// meetingRecords returns the records of the farm tier and of this machine's tier, the only two after the first before.
func (r *farmRig) meetingRecords(t *testing.T, before int, output string) (farm, here gateslot.RunRecord) {
	t.Helper()
	records := r.records(t)[before:]
	slices.SortFunc(records, func(a, b gateslot.RunRecord) int { return a.Tier - b.Tier })
	if len(records) != 2 || records[0].Tier != 2 || records[0].Host != r.machine || records[1].Tier != 4 || records[1].Host != "" {
		t.Fatalf("records = %+v; want one of tier2 on %s and one of tier4 on this machine; the gate call printed:\n%s", records, r.machine, output)
	}
	return records[0], records[1]
}

// runTiersOfTwoMachinesAtOnce checks that a landing's farm tier and its tier of this machine run at once,
// whether both pass or either fails, and that what they print stands in the order of the plan.
func (r *farmRig) runTiersOfTwoMachinesAtOnce(t *testing.T, meeting meetingFixture) {
	t.Helper()
	tests := []struct {
		mode                     string
		code                     int
		farmOutcome, hereOutcome string
		failed                   string
	}{
		{"pass", 0, "passed", "passed", ""},
		{"farm", 1, "failed", "passed", gateslot.FailedRunsPrefix + "tier2 (exit 1); the exit code is tier2's"},
		{"here", 1, "passed", "failed", gateslot.FailedRunsPrefix + "tier4 (exit 1); the exit code is tier4's"},
	}
	for _, tt := range tests {
		meeting.prepare(t, tt.mode)
		r.awaitIdleFarm(t)
		before := len(r.records(t))

		out := r.mustGate(t, tt.code, meetingArgs...)

		farm, here := r.meetingRecords(t, before, out)
		if !farm.Start.Before(here.End) || !here.Start.Before(farm.End) {
			t.Errorf("mode %s: tier2 ran %v to %v and tier4 %v to %v; want the two at once", tt.mode, farm.Start, farm.End, here.Start, here.End)
		}
		if farm.Outcome != tt.farmOutcome || here.Outcome != tt.hereOutcome || farm.CallID != here.CallID {
			t.Errorf("mode %s: tier2 %s, tier4 %s of the calls %s and %s; want %s and %s of one call",
				tt.mode, farm.Outcome, here.Outcome, farm.CallID, here.CallID, tt.farmOutcome, tt.hereOutcome)
		}
		if !strings.Contains(out, tt.failed) {
			t.Errorf("mode %s: the gate call printed:\n%s\nwant %q", tt.mode, out, tt.failed)
		}
		farmEnd, hereFirst := strings.Index(out, "gate test: tier2 all host farm:"), strings.Index(out, "gate test: tier4")
		if farmEnd < 0 || hereFirst < farmEnd {
			t.Errorf("mode %s: the gate call printed:\n%s\nwant every line of tier4 after tier2's summary line", tt.mode, out)
		}
	}
}

// cancelTiersOfTwoMachines ends a landing's gate call while its farm tier and its tier of this machine both run.
// It checks that the call waits for both, and leaves neither a slot of this machine nor one of the farm held.
func (r *farmRig) cancelTiersOfTwoMachines(t *testing.T, meeting meetingFixture) {
	t.Helper()
	meeting.prepare(t, "hold")
	r.awaitIdleFarm(t)
	before := len(r.records(t))
	ctx, cancel := context.WithTimeout(t.Context(), farmCallBound)
	defer cancel()
	call := execkit.CommandContext(ctx, r.lym, append([]string{"gate", "test"}, meetingArgs...)...)
	call.Dir = r.prime
	call.Env = append(os.Environ(), callEnv(r.stateHomeEntry())...)
	var out bytes.Buffer
	call.Stdout, call.Stderr = &out, &out
	if err := call.Start(); err != nil {
		t.Fatal(err)
	}
	awaitFile(t, filepath.Join(meeting.dir, "farm"))
	awaitFile(t, filepath.Join(meeting.dir, "here"))

	if err := call.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	// The exit code below tells how the call ended.
	_ = call.Wait()

	if code := call.ProcessState.ExitCode(); code != 128+int(syscall.SIGTERM) {
		t.Errorf("cancelled gate call = exit %d; want 128 plus SIGTERM; it printed:\n%s", code, out.String())
	}
	farm, here := r.meetingRecords(t, before, out.String())
	if !farm.Abandoned || !here.Abandoned {
		t.Errorf("records = %+v and %+v; want both abandoned", farm, here)
	}
	if holders, err := hubgeom.GateSlots(r.hub.Location).Holders(); err != nil || len(holders) != 0 {
		t.Errorf("Holders() after the cancelled call = %+v, %v; want none", holders, err)
	}
	r.awaitIdleFarm(t)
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
	dirs := filepath.Join(rig.newMarks(t), "dirs")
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
// It checks that a committed file keeps the line endings it has in the prime, whatever its attributes ask for.
// It checks that a file with a secret's name travels only when it is committed, and that the call names those left.
// It checks that the run sees the prime's ignore rules.
// It also checks that the run's new file comes back to the caller's worktree, as a run there leaves it.
// The run's ignored files do not come back, and the run removes its run directory.
func (r *farmRig) seeTheWorktree(t *testing.T) {
	t.Helper()
	r.write(t, "data.txt", "committed\n")
	r.write(t, "gone.txt", "committed\n")
	r.write(t, "credentials.txt", "committed\n")
	r.write(t, "wt/converted.txt", "first\nsecond\n")
	r.write(t, "wt/.gitattributes", "converted.txt text eol=crlf\n")
	gitkit.Git(t, r.prime, "add", "data.txt", "gone.txt", "credentials.txt", "wt/converted.txt", "wt/.gitattributes")
	gitkit.Git(t, r.prime, "commit", "-m", "fixture data")
	secrets := []string{".env", ".netrc", ".npmrc", ".pypirc", ".yarnrc.yml", "appsettings.Development.json", "nuget.config", "secrets.json"}
	for _, name := range secrets {
		r.write(t, name, "PASSWORD=made-up\n")
	}
	t.Cleanup(func() {
		for _, name := range secrets {
			if err := os.Remove(filepath.Join(r.prime, name)); err != nil {
				t.Error(err)
			}
		}
	})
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
	marker := filepath.Join(r.newMarks(t), "dir")
	r.write(t, "wt/wt_test.go", fmt.Sprintf(`package wt

import (
	"os"
	"strings"
	"testing"
)

func TestSeesTheWorktree(t *testing.T) {
	for name, want := range map[string]string{
		"../data.txt": "edited\n", "../extra.txt": "untracked\n", "../credentials.txt": "committed\n", "converted.txt": "first\nsecond\n",
	} {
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
		for _, name := range %#v {
			if _, err := os.Stat("../" + name); err == nil {
				t.Errorf("%%s exists; want the uncommitted secret file left on the caller's machine", name)
			}
		}
		os.WriteFile(%q, []byte(dir), 0o644)
		os.WriteFile("left.txt", nil, 0o644)
		os.WriteFile("left.by-info", nil, 0o644)
		os.WriteFile("left.by-global", nil, 0o644)
	}
}
`, r.testRoot, secrets, marker))
	r.awaitIdleFarm(t)

	out := r.mustGate(t, 1, "--tier", "7")

	want := `gate test: tier7 left new untracked files in the worktree: "wt/left.txt";`
	if !strings.Contains(out, want) {
		t.Errorf("gate test = %s; want %q, naming that file alone", out, want)
	}
	if want := `without "` + strings.Join(secrets, `", "`) + `":`; !strings.Contains(out, want) {
		t.Errorf("gate test = %s; want %q, naming the files not sent", out, want)
	}
	// A worktree whose pack cannot travel is sent whole, by a stream of its own.
	var whole bytes.Buffer
	if _, err := (worktreeTree{root: r.prime}).Write(&whole, treeDelta{}); err != nil {
		t.Fatalf("Write() of the whole worktree = %v", err)
	}
	names := tarNames(t, whole.Bytes())
	leaked := slices.ContainsFunc(secrets, func(name string) bool { return slices.Contains(names, name) })
	if leaked || !slices.Contains(names, "credentials.txt") || !slices.Contains(names, "extra.txt") {
		t.Errorf("the whole worktree's stream holds %q; want credentials.txt and extra.txt, and none of %q", names, secrets)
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
	// A tree listed as held shows the run took the base-tree path, which a whole-tree fallback never lists.
	held, err := filepath.Glob(filepath.Join(r.diskPeers, "*", netdirs.FarmTreeStoreDirName, "*", netdirs.FarmTreeListName))
	if err != nil || len(held) != 1 {
		t.Errorf("the farm's tree store lists = %q, %v; want one hub's list of held trees", held, err)
	}
	// The test ran in the tree's wt directory, two levels below the run's directory.
	// The server keeps that directory under the same name in its peer's.
	run := filepath.Base(filepath.Dir(filepath.Dir(string(awaitFile(t, marker)))))
	pollkit.WaitFor(t, eventualBound, eventualInterval, "the run directory is gone", func() bool {
		left, err := filepath.Glob(filepath.Join(r.diskPeers, "*", run))
		return err == nil && len(left) == 0
	})

}

// cancelAStalledClientAndCarryAPass checks that a client that takes no output has its run cancelled.
// A run beside it keeps its whole output.
// It also checks that a pass the farm gave is carried on a clean tree, which it commits.
func (r *farmRig) cancelAStalledClientAndCarryAPass(t *testing.T) {
	marks := r.newMarks(t)
	pidFile, started, release := filepath.Join(marks, "pid"), filepath.Join(marks, "started"), filepath.Join(marks, "release")
	stalled := blockedWriter{release: make(chan struct{})}
	var besideOutput bytes.Buffer
	beside := r.startLeaseRun(t, "echo up > '"+started+"'; while [ ! -e '"+release+"' ]; do sleep 0.1; done; echo beside; exit 3", &besideOutput)
	awaitFile(t, started)

	ended := r.startLeaseRun(t, "echo up > '"+pidFile+"'; ln -s /dev/zero '"+pidFile+".zero'; exec head -c 16777216 '"+pidFile+".zero'", stalled)
	awaitFile(t, pidFile)
	pollkit.WaitFor(t, eventualBound, eventualInterval, "the stalled run's command ends", func() bool { return len(farmkit.ProcessesNaming(t, pidFile)) == 0 })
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
	marks := r.newMarks(t)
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
	pollkit.WaitFor(t, eventualBound, eventualInterval, "the run's command ends", func() bool { return len(farmkit.ProcessesNaming(t, pidFile)) == 0 })
	// The RAM root is mounted in the server's own namespace, which its root directory in /proc reaches.
	onServer := filepath.Join("/proc", strconv.Itoa(r.server.Process.Pid), "root", runDir)
	pollkit.WaitFor(t, eventualBound, eventualInterval, "the run directory is gone", func() bool {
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
