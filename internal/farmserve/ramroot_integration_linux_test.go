// ramroot_integration_linux_test.go restarts a built farm server over one RAM root in a namespace of its own.

package farmserve_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// restartScript starts the server three times over one RAM root and kills each before the next.
// It prints the root's mounts and entries after each start, and the third server's stderr.
// One shell starts them all, so they share the namespace that holds the mount.
const restartScript = `
set -eu
exec 1>&2
server=$1 testroot=$2 pairing=$3 pidfile=$4 leftover=$5 cache=$6
ramroot=$testroot/ram
log=$testroot/server.log
trap 'kill -9 $(jobs -p) 2>/dev/null || true' EXIT

start() {
	"$server" serve -test-root "$testroot" "$@" <"$pairing" 2>"$log" &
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

	shell := lymbin.StartFarm(t, []string{
		"bash", "-c", restartScript, "bash", server, testRoot, pairingPath,
		filepath.Join(filepath.Dir(server), lymdirs.FarmServerPidName), leftover, lymdirs.FarmGoCacheDirName,
	}, nil, &output)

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
		if got, want := entries[start], []string{lymdirs.FarmGoCacheDirName}; !slices.Equal(got, want) {
			t.Errorf("entries after start %s = %q; want %q", start, got, want)
		}
	}
	if !strings.Contains(log, "refused its new size") {
		t.Errorf("third server stderr = %q; want the refused resize", log)
	}
}
