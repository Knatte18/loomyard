// ramroot_integration_linux_test.go covers the RAM root of an installed farm server:
// a restart over it in a namespace of its own, the log in it, the status record, and the trim of its caches.
// It also covers which files of a hub lie in the RAM root and which in the disk root.

package farmserve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// restartScript starts the server twice over one RAM root and kills each before the next.
// It prints the root's mounts and entries after each start.
// One shell starts them both, so they share the namespace that holds the mount.
// Its arguments past the fifth are the flags of the servers' start probes.
const restartScript = `
set -eu
exec 1>&2
server=$1 testroot=$2 pidfile=$3 leftover=$4 cache=$5
shift 5
probes=("$@")
ramroot=$testroot/ram
log=$testroot/server.log
trap 'kill -9 $(jobs -p) 2>/dev/null || true' EXIT

start() {
	"$server" ` + farmwire.FarmCommand + ` ` + farmwire.ServeMode + ` -test-root "$testroot" "${probes[@]}" 2>"$log" &
	pid=$!
	tries=0
	# A killed server's pid file stays behind, so only the new pid says the new server is up.
	until [ "$(cat "$pidfile" 2>/dev/null)" = "$pid" ]; do
		tries=$((tries + 1))
		if ! kill -0 "$pid" 2>/dev/null || [ "$tries" -gt 3000 ]; then
			echo "server did not start:"
			cat "$log"
			exit 1
		fi
		sleep 0.01
	done
}
report() {
	awk -v n="$1" -v dir="$ramroot" '$5 == dir { print "mount " n " " $0 }' /proc/self/mountinfo
	for entry in $(ls -A "$ramroot"); do echo "entry $1 $entry"; done
}
stop() {
	kill -9 "$pid"
	wait "$pid" || true
}

start
report 1
mkdir -p "$ramroot/$leftover" "$ramroot/$cache"
head -c 2097152 /dev/zero >"$ramroot/$cache/blob"
stop
start
report 2
stop
`

func TestServerReusesItsRAMRoot(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	server := farmstart.Install(t)
	// The mount table names resolved paths, which the script compares against.
	testRoot, err := filepath.EvalSymlinks(farmkit.ShortDir(t))
	if err != nil {
		t.Fatal(err)
	}
	const leftover = "ab12"
	var output bytes.Buffer

	shell := farmstart.StartFarm(t, append([]string{
		"bash", "-c", restartScript, "bash", server, testRoot,
		filepath.Join(filepath.Dir(server), netdirs.FarmServerPidName), leftover,
		filepath.Join(netdirs.FarmPeersDirName, farmkit.Peer, netdirs.FarmGoCacheDirName),
	}, farmkit.ProbeFlags(t)...), &output)

	if err := shell.Wait(); err != nil {
		t.Fatalf("restart script: %v\n%s", err, output.String())
	}
	mounts, entries := map[string][]string{}, map[string][]string{}
	for line := range strings.Lines(output.String()) {
		kind, rest, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		start, value, _ := strings.Cut(rest, " ")
		switch kind {
		case "mount":
			mounts[start] = append(mounts[start], value)
		case "entry":
			entries[start] = append(entries[start], value)
		}
	}
	// A tmpfs already mounted is kept as it is.
	if got := mounts["2"]; len(got) != 1 || !strings.Contains(got[0], " - tmpfs ") || !slices.Equal(got, mounts["1"]) {
		t.Errorf("mounts after start 2 = %q; want the one tmpfs of start 1, %q\n%s", got, mounts["1"], output.String())
	}
	// The leftover directory beside the peers' is gone, and the peers' are kept.
	want := []string{netdirs.FarmLogName, netdirs.FarmPeersDirName}
	slices.Sort(want)
	if got := entries["2"]; !slices.Equal(got, want) {
		t.Errorf("entries after start 2 = %q; want %q", got, want)
	}
}

func TestServerLogsToItsRAMRoot(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	var standardError bytes.Buffer
	farm := farmkit.ConnectFarm(t, farmstart.Install(t), 1,
		func(tb testing.TB, argv []string, stderr io.Writer) *exec.Cmd {
			// The runner's line below is at info, which a runner logs only when its environment asks for it.
			withInfo := append([]string{"env", "LYM_LOG_LEVEL=info"}, argv...)
			return farmstart.StartFarm(tb, withInfo, io.MultiWriter(stderr, &standardError))
		}, serverAt)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	lease, err := farmlisten.RequestFarmLease(ctx, farm.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
	if err != nil {
		t.Fatalf("RequestFarmLease() error = %v", err)
	}
	t.Cleanup(func() { _ = lease.Release() })
	request := farmwire.RunRequest{
		Tier:           "tier1",
		Commands:       []farmwire.TierCommand{{Line: "true", Dir: lease.Answer().Tree}},
		PipeWaitDelay:  100 * time.Millisecond,
		TimeoutSeconds: 60,
		GraceSeconds:   60,
	}
	if _, ok, err := lease.Run(ctx, request, func(io.Writer) error { return nil }, io.Discard); err != nil || !ok {
		t.Fatalf("Run() = %v, %v; want a result", ok, err)
	}

	statusDir := farmkit.StatusDir(farm.TestRoot)
	t.Run("TheStatusRecordShowsTheRunHereAndIsMaskedFromIt", func(t *testing.T) {
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
			status, err := ReadPeerStatus(statusDir)
			if err == nil && status.Serving && slices.Equal(status.Connected, []string{farmkit.Peer}) &&
				len(status.Runs) == 1 && status.Runs[0].Peer == farmkit.Peer && status.Runs[0].Tier == "tier1" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("ReadPeerStatus() = %+v, %v; want the connected peer %s and its tier1 run", status, err, farmkit.Peer)
			}
		}
		request.Commands = []farmwire.TierCommand{{Line: `echo "status=[$(ls -A '` + statusDir + `')]"`, Dir: lease.Answer().Tree}}
		var output bytes.Buffer
		if _, ok, err := lease.Run(ctx, request, func(io.Writer) error { return nil }, &output); err != nil || !ok {
			t.Fatalf("Run() = %v, %v; want a result", ok, err)
		}
		if !strings.Contains(output.String(), "status=[]") {
			t.Errorf("a run's listing of the status directory = %q; want it empty", output.String())
		}
	})

	logged := serverLog(t, farm)
	// The server leads its session, so its group takes the runner and every other process it started.
	_ = syscall.Kill(-farm.Server.Process.Pid, syscall.SIGKILL)
	_ = farm.Server.Wait()
	if status, err := ReadPeerStatus(statusDir); len(status.Runs) != 0 || len(status.Connected) != 0 || status.Serving || err != nil {
		t.Errorf("ReadPeerStatus() after a kill = %+v, %v; want nothing of the killed server", status, err)
	}
	// The first line is the server's own, the second the runner's, which the server gave the log as its standard error.
	for _, line := range []string{"farmserve: connected", "spawning tier command"} {
		if !strings.Contains(logged, line) {
			t.Errorf("the log in the RAM root = %q; want a line holding %q", logged, line)
		}
		if strings.Contains(standardError.String(), line) {
			t.Errorf("the server's standard error = %q; want no line holding %q", standardError.String(), line)
		}
	}
}

// serverLog returns what the running server of farm has logged to its RAM root.
func serverLog(t *testing.T, farm startedFarm) string {
	t.Helper()
	// The tmpfs of the RAM root is mounted in the server's mount namespace alone, which its root link reaches.
	pid := strconv.Itoa(farm.Server.Process.Pid)
	logged, err := os.ReadFile(filepath.Join("/proc", pid, "root", farm.TestRoot, "ram", netdirs.FarmLogName))
	if err != nil {
		t.Fatal(err)
	}
	return string(logged)
}

// connectWithFlags connects an installed farm server of slots run slots, started with flags beside the kit's own.
func connectWithFlags(t *testing.T, slots int, flags ...string) farmkit.Farm[*exec.Cmd] {
	t.Helper()
	return farmkit.ConnectFarm(t, farmstart.Install(t), slots,
		func(tb testing.TB, argv []string, stderr io.Writer) *exec.Cmd {
			return farmstart.StartFarm(tb, append(argv, flags...), stderr)
		}, serverAt)
}

func TestServerTrimsItsCachesBeforeAGrantOverTheirBound(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	marks := newMarksDir(t)
	farm := connectWithFlags(t, 2, "-test-bound", "1", "-test-writable", marks)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	first, err := farmlisten.RequestFarmLease(ctx, farm.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
	if err != nil {
		t.Fatalf("RequestFarmLease() error = %v", err)
	}
	t.Cleanup(func() { _ = first.Release() })
	started, release := filepath.Join(marks, "started"), filepath.Join(marks, "release")
	// The run puts 2 MB in the build cache, over the bound of 1 MB, and holds its slot until the test releases it.
	line := `mkdir -p "$GOCACHE" && head -c 2097152 /dev/zero > "$GOCACHE/blob" && echo up > '` + started +
		`' && while [ ! -e '` + release + `' ]; do sleep 0.1; done`
	request := farmwire.RunRequest{
		Tier: "tier1", Commands: []farmwire.TierCommand{{Line: line, Dir: first.Answer().Tree}},
		PipeWaitDelay: 100 * time.Millisecond, TimeoutSeconds: 60, GraceSeconds: 60,
	}
	ran := make(chan error, 1)
	go func() {
		result, ok, err := first.Run(ctx, request, func(io.Writer) error { return nil }, io.Discard)
		if err == nil && (!ok || result.ExitCode != 0) {
			err = errors.New("the run gave no passing result")
		}
		ran <- err
	}()
	waitUntil(t, "a file at "+started, func() bool { return exists(started) })

	granted := make(chan error, 1)
	go func() {
		second, err := farmlisten.RequestFarmLease(ctx, farm.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
		if err == nil {
			err = second.Release()
		}
		granted <- err
	}()
	held := farmkit.WaitState(t, farm.Paths, func(s farmlisten.State) bool { return s.Queue != nil && s.Queue.Hold != "" })
	select {
	case err := <-granted:
		t.Fatalf("the second lease was answered with %v while the first run held its slot; want it held for a trim", err)
	default:
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := <-ran; err != nil {
		t.Fatalf("first run: %v", err)
	}
	// A run with a result leaves its lease holding the slot until the caller releases it.
	if err := first.Release(); err != nil {
		t.Fatalf("release the first lease: %v", err)
	}
	if err := <-granted; err != nil {
		t.Fatalf("second lease: %v; want a grant once the first lease was released", err)
	}
	if !strings.HasPrefix(held.Queue.Hold, "trim: the caches hold 2 MB, over their bound of 1 MB") {
		t.Errorf("queue report hold = %q; want the trim and its cause", held.Queue.Hold)
	}
	// The RAM root is mounted in the server's own namespace, which its root directory in /proc reaches.
	blob := filepath.Join("/proc", strconv.Itoa(farm.Server.Process.Pid), "root", farm.TestRoot, "ram",
		netdirs.FarmPeersDirName, farmkit.Peer, netdirs.FarmGoCacheDirName, "blob")
	if _, err := os.Stat(blob); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the build cache's blob after the grant = %v; want it trimmed", err)
	}
}

// filesNamed returns the regular files below root whose name is name, or every one for an empty name.
func filesNamed(t *testing.T, root, name string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		// The server removes files while the test reads them.
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err == nil && entry.Type().IsRegular() && (name == "" || entry.Name() == name) {
			found = append(found, path)
		}
		return err
	})
	if err != nil {
		t.Fatalf("list the files of %s: %v", root, err)
	}
	return found
}

func TestOnlyTheTemporaryFilesOfARunOnDiskLieInRAMAndNoneOfARAMHubsOnDisk(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	server := farmstart.Install(t)
	marks := newMarksDir(t)
	farm := farmkit.ConnectFarm(t, server, 1,
		func(tb testing.TB, argv []string, stderr io.Writer) *exec.Cmd {
			return farmstart.StartFarm(tb, append(argv, "-test-writable", marks), stderr)
		}, serverAt)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	disk := filepath.Join(filepath.Dir(server), netdirs.FarmDiskRootDirName, netdirs.FarmPeersDirName)
	// The RAM root is mounted in the server's own namespace, which its root directory in /proc reaches.
	ram := filepath.Join("/proc", strconv.Itoa(farm.Server.Process.Pid), "root", farm.TestRoot, "ram", netdirs.FarmPeersDirName)

	// start starts a build under storage that leaves a file named name in the tree, the build cache and the temp directory.
	// It returns once the run waits for a file at release, with the run's lease and its outcome to come.
	start := func(storage farmwire.Storage, name string) (lease *farmlisten.FarmLease, release string, ran <-chan error) {
		t.Helper()
		lease = farmkit.LeaseIn(t, farm.Paths, storage)
		if got := lease.Answer().Storage; got != storage {
			t.Errorf("lease answer names the storage %q; want %q", got, storage)
		}
		started, release := filepath.Join(marks, name+"-started"), filepath.Join(marks, name+"-release")
		build := `mkdir -p "$GOCACHE" && echo code | tee "$GOCACHE/` + name + `" "$TMPDIR/` + name + `" "$` + farmwire.JUnitFileEnv + `" > ` + name + ` && pwd > built-in`
		wait := `echo up > '` + started + `'; while [ ! -e '` + release + `' ]; do sleep 0.1; done`
		tree := lease.Answer().Tree
		request := farmwire.RunRequest{
			Tier: "tier1", Commands: []farmwire.TierCommand{{Line: build, Dir: tree}, {Line: wait, Dir: tree}}, BuildKey: name,
			PipeWaitDelay: 100 * time.Millisecond, TimeoutSeconds: 60, GraceSeconds: 60, ResultsFormat: farmwire.ResultsJUnit,
		}
		ended := make(chan error, 1)
		go func() {
			output := &resultsOutput{}
			result, ok, err := lease.Run(ctx, request, func(io.Writer) error { return nil }, output)
			switch {
			case err != nil:
			case !ok || result.ExitCode != 0:
				err = errors.New("the run gave no passing result")
			case len(output.chunks) != 1 || string(output.chunks[0].Data) != "code\n":
				err = fmt.Errorf("the run sent back the results file %+v; want the one it wrote", output.chunks)
			}
			ended <- err
		}()
		waitUntil(t, "a file at "+started, func() bool { return exists(started) })
		return lease, release, ended
	}
	// runOn runs such a build, named after storage, to its end, and calls during while it is under way.
	runOn := func(storage farmwire.Storage, during func()) {
		t.Helper()
		lease, release, ran := start(storage, string(storage))
		during()
		mustDo(t, os.WriteFile(release, nil, 0o644))
		if err := <-ran; err != nil {
			t.Fatalf("run on %s: %v", storage, err)
		}
		mustDo(t, lease.Release())
	}
	requireNone := func(root string, name string) {
		t.Helper()
		if found := filesNamed(t, root, name); len(found) != 0 {
			t.Errorf("files in the other root = %q; want none", found)
		}
	}
	// The build cache and the kept build stay once the run's directory is gone.
	requireKept := func(root string, storage farmwire.Storage) {
		t.Helper()
		for _, below := range []string{netdirs.FarmGoCacheDirName, netdirs.FarmBuildStoreDirName} {
			if found := filesNamed(t, filepath.Join(root, farmkit.Peer, below), string(storage)); len(found) != 1 {
				t.Errorf("files of the %s run below %s = %q; want one", storage, below, found)
			}
		}
	}

	// A compiler stores the path of the tree it builds, so a later run of the kept build finds its files at that path.
	requireSamePath := func(storage farmwire.Storage) {
		t.Helper()
		lease := farmkit.LeaseIn(t, farm.Paths, storage)
		request := farmkit.CommandRequest(lease.Answer().Tree, "echo the build ran again")
		request.Commands = append(request.Commands, farmwire.TierCommand{Line: `cat "$(cat built-in)/` + string(storage) + `"`, Dir: lease.Answer().Tree})
		request.BuildKey, request.TimeoutSeconds = string(storage), 60
		var output bytes.Buffer
		result, ok, err := lease.Run(ctx, request, farmkit.NoTree, &output)
		if err != nil || !ok || result.ExitCode != 0 || !result.BuildReused || output.String() != "code\n" {
			t.Errorf("a later run of the build kept on %s = %+v, %v, %v with output %q; want it to read its file at the path the build stored",
				storage, result, ok, err, output.String())
		}
		mustDo(t, lease.Release())
	}

	runOn(farmwire.StorageRAM, func() { requireNone(disk, "") })
	requireNone(disk, "")
	requireKept(ram, farmwire.StorageRAM)
	requireSamePath(farmwire.StorageRAM)

	// Of a run on disk, the temporary files alone lie in RAM, and only while it runs.
	requireTempInRAM := func(name string) {
		t.Helper()
		inTemp := func(path string) bool {
			// Below the peers' directory a path goes on with the peer, the run and the run's own directory.
			_, below, _ := strings.Cut(path, "/"+netdirs.FarmPeersDirName+"/")
			parts := strings.Split(below, "/")
			return len(parts) > 3 && parts[2] == netdirs.FarmRunTmpName
		}
		if found := filesNamed(t, ram, name); len(found) != 1 || !inTemp(found[0]) {
			t.Errorf("files of the run on disk in the RAM root = %q; want its temporary file alone", found)
		}
		if found := filesNamed(t, disk, name); slices.ContainsFunc(found, inTemp) {
			t.Errorf("files of the run on disk in the disk root = %q; want no temporary file", found)
		}
	}
	runOn(farmwire.StorageDisk, func() { requireTempInRAM(string(farmwire.StorageDisk)) })
	requireNone(ram, string(farmwire.StorageDisk))
	requireNone(disk, string(farmwire.StorageRAM))
	requireKept(disk, farmwire.StorageDisk)
	requireSamePath(farmwire.StorageDisk)

	const killed = "killed"
	lease, _, _ := start(farmwire.StorageDisk, killed)
	requireTempInRAM(killed)
	mustDo(t, lease.Release())
	waitUntil(t, "the killed run's temporary files to leave the RAM root", func() bool { return len(filesNamed(t, ram, killed)) == 0 })
}

func TestAShortRAMRootRefusesItsOwnRunsAsBusyAndHoldsUpNoRunOnDisk(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	// A RAM root of 64 MB is always under the free-space floor, which no trim can lift.
	farm := connectWithFlags(t, 1, "-test-size", "64m")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	_, err := farmlisten.RequestFarmLease(ctx, farm.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})

	var refusal *farmlisten.FarmRefusal
	if !errors.As(err, &refusal) || !strings.HasPrefix(refusal.Reason, "busy: ") || !strings.Contains(refusal.Reason, "after a trim") {
		t.Errorf("RequestFarmLease() error = %v; want a busy refusal after a trim", err)
	}
	// The refusal leaves a live trim running, which empties the log, so what follows must be logged after it.
	waitUntil(t, "the live trim to end", func() bool {
		return strings.Contains(serverLog(t, farm), `msg="farmserve: trimmed the caches" live=true`)
	})
	onDisk := farmkit.LeaseIn(t, farm.Paths, farmwire.StorageDisk)
	ran := farmkit.OutcomeOf(t, runLease(onDisk, `echo x > "$TMPDIR/made"`, farmkit.NoTree, io.Discard))
	if ran.err != nil || !ran.ok || ran.result.ExitCode != 0 || ran.result.LowFreeSpace {
		t.Errorf("run on disk beside a full RAM root = %+v; want a passing result", ran)
	}
	// The server was started with no log level, as an installed one is.
	const fallback = "a run's temporary files lie on disk, since the RAM root is short of room"
	if logged := serverLog(t, farm); !strings.Contains(logged, fallback) {
		t.Errorf("the server's log = %q; want a line holding %q", logged, fallback)
	}
}
