// ramroot_integration_linux_test.go restarts a built farm server over one RAM root in a namespace of its own.

package farmserve_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// restartScript starts the server three times over one RAM root and kills each before the next.
// It prints the root's mounts and entries after each start, and the third server's stderr.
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
	"$server" serve -test-root "$testroot" "${probes[@]}" "$@" <"$pairing" 2>"$log" &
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
sed 's/^/log /' "$log"
stop
`

func TestServerReusesItsRAMRoot(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	server := lymbin.InstallFarm(t, lymbin.BuildFarm(t))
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
		filepath.Join(filepath.Dir(server), lymdirs.FarmServerPidName), leftover, lymdirs.FarmGoCacheDirName,
	}, farmkit.ProbeFlags(t)...), nil, &output)

	if err := shell.Wait(); err != nil {
		t.Fatalf("restart script: %v\n%s", err, output.String())
	}
	mounts, entries, log := map[string][]string{}, map[string][]string{}, ""
	for line := range strings.Lines(output.String()) {
		kind, rest, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		start, value, _ := strings.Cut(rest, " ")
		switch kind {
		case "mount":
			mounts[start] = append(mounts[start], value)
		case "entry":
			entries[start] = append(entries[start], value)
		case "log":
			log += rest + "\n"
		}
	}
	for _, start := range []string{"2", "3"} {
		if got := mounts[start]; len(got) != 1 || !strings.Contains(got[0], " - tmpfs ") {
			t.Errorf("mounts after start %s = %q; want one tmpfs\n%s", start, got, output.String())
		}
		want := []string{lymdirs.FarmGoCacheDirName, lymdirs.FarmLogName}
		if got := entries[start]; !slices.Equal(got, want) {
			t.Errorf("entries after start %s = %q; want %q", start, got, want)
		}
	}
	if !strings.Contains(log, "refused its new size") {
		t.Errorf("third server stderr = %q; want the refused resize", log)
	}
}

func TestServerLogsToItsRAMRoot(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	bin := lymbin.BuildFarm(t)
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

	// The tmpfs of the RAM root is mounted in the server's mount namespace alone, which its root link reaches.
	pid := strconv.Itoa(farm.Server.Process.Pid)
	logFile, err := os.ReadFile(filepath.Join("/proc", pid, "root", farm.TestRoot, "ram", lymdirs.FarmLogName))
	if err != nil {
		t.Fatal(err)
	}
	// The server leads its session, so its group takes the runner and every other process it started.
	_ = syscall.Kill(-farm.Server.Process.Pid, syscall.SIGKILL)
	_ = farm.Server.Wait()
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
