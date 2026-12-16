// ramroot_integration_linux_test.go restarts a built farm server over one RAM root in a namespace of its own.

package farmserve_test

import (
	"bytes"
	"context"
	"errors"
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

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmserve"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// restartScript starts the server three times over one RAM root and kills each before the next.
// It prints the root's mounts and entries after each start.
// The third start asks for a size other than the first's.
// One shell starts them all, so they share the namespace that holds the mount.
// Its arguments past the sixth are the flags of the servers' start probes.
const restartScript = `
set -eu
exec 1>&2
server=$1 testroot=$2 pairing=$3 pidfile=$4 leftover=$5 cache=$6
shift 6
probes=("$@")
ramroot=$testroot/ram
log=$testroot/server.log
trap 'kill -9 $(jobs -p) 2>/dev/null || true' EXIT

start() {
	"$server" ` + farmwire.FarmCommand + ` ` + farmwire.ServeMode + ` -test-root "$testroot" "${probes[@]}" "$@" <"$pairing" 2>"$log" &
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
start -test-size 1m
report 3
stop
`

func TestServerReusesItsRAMRoot(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	server := lymbin.InstallFarm(t, lymbin.Build(t))
	// The mount table names resolved paths, which the script compares against.
	testRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pairing, err := io.ReadAll(pairingJSON(t, "hub", tokenOne, farmwire.HandshakeVersion, "127.0.0.1:1"))
	if err != nil {
		t.Fatal(err)
	}
	pairingPath := filepath.Join(testRoot, "pairing.json")
	if err := os.WriteFile(pairingPath, pairing, 0o600); err != nil {
		t.Fatal(err)
	}
	const leftover = "ab12"
	var output bytes.Buffer

	shell := lymbin.StartFarm(t, append([]string{
		"bash", "-c", restartScript, "bash", server, testRoot, pairingPath,
		filepath.Join(filepath.Dir(server), lymdirs.FarmServerPidName), leftover,
		filepath.Join(lymdirs.FarmPeersDirName, farmkit.Peer, lymdirs.FarmGoCacheDirName),
	}, farmkit.ProbeFlags(t)...), nil, &output)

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
	for _, start := range []string{"2", "3"} {
		if got := mounts[start]; len(got) != 1 || !strings.Contains(got[0], " - tmpfs ") {
			t.Errorf("mounts after start %s = %q; want one tmpfs\n%s", start, got, output.String())
		}
		// The leftover directory beside the peers' is gone, and the peers' are kept.
		want := []string{lymdirs.FarmLogName, lymdirs.FarmPeersDirName}
		slices.Sort(want)
		if got := entries[start]; !slices.Equal(got, want) {
			t.Errorf("entries after start %s = %q; want %q", start, got, want)
		}
	}
	// A tmpfs already mounted is kept as it is, so the third server's size changes nothing of its mount.
	if len(mounts["2"]) == 1 && len(mounts["3"]) == 1 && mounts["2"][0] != mounts["3"][0] {
		t.Errorf("mount after start 3 = %q; want the mount of start 2 kept as it was", mounts["3"][0])
	}
	if len(mounts["3"]) == 1 && strings.Contains(mounts["3"][0], "size=1024k") {
		t.Errorf("mount after start 3 = %q; want the size of the third server's flag not applied", mounts["3"][0])
	}
}

func TestServerLogsToItsRAMRoot(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	bin := lymbin.Build(t)
	var standardError bytes.Buffer
	farm := farmkit.ConnectFarm(t, lymbin.InstallFarm(t, bin), 1,
		func(tb testing.TB, argv []string, stdin []byte, stderr io.Writer) *exec.Cmd {
			withInfo := append([]string{"env", "LYM_LOG_LEVEL=info"}, argv...)
			return lymbin.StartFarm(tb, withInfo, stdin, io.MultiWriter(stderr, &standardError))
		})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	lease, err := gateslot.RequestFarmLease(ctx, farm.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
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

	t.Run("TheServersCoreFileSizeIsOne", func(t *testing.T) {
		// A shell that ran `ulimit -c 0` may have handed this test a hard limit of 0, which no unprivileged server raises.
		var own syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &own); err != nil {
			t.Fatal(err)
		}
		if own.Max < 1 {
			t.Skip("needs a hard core file size limit of at least 1, which this test's own limit of 0 denies the server")
		}
		limits, err := os.ReadFile("/proc/" + strconv.Itoa(farm.Server.Process.Pid) + "/limits")
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(limits)) {
			if !strings.HasPrefix(line, "Max core file size") {
				continue
			}
			if fields := strings.Fields(line); len(fields) < 6 || fields[4] != "1" || fields[5] != "1" {
				t.Errorf("limits line = %q; want a soft and a hard core file size of 1", line)
			}
		}
	})

	statusDir := filepath.Join(farm.TestRoot, "status")
	t.Run("TheStatusRecordShowsTheRunHereAndIsMaskedFromIt", func(t *testing.T) {
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
			runs, serving, err := farmserve.ReadPeerRuns(statusDir)
			if err == nil && serving && len(runs) == 1 && runs[0].Peer == farmkit.Peer && runs[0].Tier == "tier1" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("ReadPeerRuns() = %+v, %v, %v; want the tier1 run of %s", runs, serving, err, farmkit.Peer)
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

	// The tmpfs of the RAM root is mounted in the server's mount namespace alone, which its root link reaches.
	pid := strconv.Itoa(farm.Server.Process.Pid)
	logFile, err := os.ReadFile(filepath.Join("/proc", pid, "root", farm.TestRoot, "ram", lymdirs.FarmLogName))
	if err != nil {
		t.Fatal(err)
	}
	// The server leads its session, so its group takes the runner and every other process it started.
	_ = syscall.Kill(-farm.Server.Process.Pid, syscall.SIGKILL)
	_ = farm.Server.Wait()
	if runs, serving, err := farmserve.ReadPeerRuns(statusDir); len(runs) != 0 || serving || err != nil {
		t.Errorf("ReadPeerRuns() after a kill = %+v, %v, %v; want no run of the killed server", runs, serving, err)
	}
	// The first line is the server's own, the second the runner's, which the server gave the log as its standard error.
	for _, line := range []string{"farmserve: connected", "spawning tier command"} {
		if !strings.Contains(string(logFile), line) {
			t.Errorf("the log in the RAM root = %q; want a line holding %q", logFile, line)
		}
		if strings.Contains(standardError.String(), line) {
			t.Errorf("the server's standard error = %q; want no line holding %q", standardError.String(), line)
		}
	}
}

// connectWithFlags connects a built farm server of slots run slots, started with flags beside the kit's own.
func connectWithFlags(t *testing.T, slots int, flags ...string) farmkit.Farm[*exec.Cmd] {
	t.Helper()
	return farmkit.ConnectFarm(t, lymbin.InstallFarm(t, lymbin.Build(t)), slots,
		func(tb testing.TB, argv []string, stdin []byte, stderr io.Writer) *exec.Cmd {
			return lymbin.StartFarm(tb, append(argv, flags...), stdin, stderr)
		})
}

// awaitPath waits until a file is at path.
func awaitPath(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no file at %s within a minute", path)
		}
	}
}

func TestServerTrimsItsCachesBeforeAGrantOverTheirBound(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	farm := connectWithFlags(t, 2, "-test-bound", "1")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	first, err := gateslot.RequestFarmLease(ctx, farm.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
	if err != nil {
		t.Fatalf("RequestFarmLease() error = %v", err)
	}
	t.Cleanup(func() { _ = first.Release() })
	marks := t.TempDir()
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
	awaitPath(t, started)

	granted := make(chan error, 1)
	go func() {
		second, err := gateslot.RequestFarmLease(ctx, farm.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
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
		lymdirs.FarmPeersDirName, farmkit.Peer, lymdirs.FarmGoCacheDirName, "blob")
	if _, err := os.Stat(blob); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the build cache's blob after the grant = %v; want it trimmed", err)
	}
}

func TestServerAnswersBusyWhenATrimLeavesItShortOfFreeSpace(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	// A RAM root of 64 MB is always under the free-space floor, which no trim can lift.
	farm := connectWithFlags(t, 1, "-test-size", "64m")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	_, err := gateslot.RequestFarmLease(ctx, farm.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})

	var refusal *gateslot.FarmRefusal
	if !errors.As(err, &refusal) || !strings.HasPrefix(refusal.Reason, "busy: ") || !strings.Contains(refusal.Reason, "after a trim") {
		t.Errorf("RequestFarmLease() error = %v; want a busy refusal after a trim", err)
	}
}
