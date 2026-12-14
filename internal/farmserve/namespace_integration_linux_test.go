// namespace_integration_linux_test.go runs commands on a built farm server in the test-only mode.
// It reads what the runner's namespaces, mount steps and capabilities leave the commands.

package farmserve

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writableDiskDir returns a directory this process may write that lies on a disk's file system.
// The runner's view makes such a directory read-only.
// The package's directory comes first; a test run on a farm has it in the RAM root, so /var/tmp follows.
// It returns "" where this process may write no disk at all, as inside a farm run, whose own view is read-only.
func writableDiskDir(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{wd, "/var/tmp"} {
		var stat unix.Statfs_t
		if unix.Statfs(dir, &stat) != nil || stat.Type == unix.TMPFS_MAGIC || stat.Type == unix.RAMFS_MAGIC {
			continue
		}
		if unix.Access(dir, unix.W_OK) == nil {
			return dir
		}
	}
	return ""
}

// rootOwnedFile returns a host directory and the path of a regular file in it that root owns and this process may read.
// It returns "", "" where none of the directories it looks in holds one.
func rootOwnedFile() (dir, file string) {
	for _, dir := range []string{"/etc/ssh/ssh_config.d", "/etc/default", "/etc/profile.d"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			path := filepath.Join(dir, entry.Name())
			var stat unix.Stat_t
			if unix.Stat(path, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Uid != 0 {
				continue
			}
			if unix.Access(path, unix.R_OK) == nil {
				return dir, path
			}
		}
	}
	return "", ""
}

func TestRunnerNamespacesAndMounts(t *testing.T) {
	tiergate.Require(t, 1)
	farmkit.SkipInsideFarmRun(t, "the farm run's own namespaces and read-only mounts stand between this test's runner and the host whose view it checks")
	t.Parallel()
	masked, readOnly := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(masked, "host.sock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// The server masks its install directory on its own, and a command holds no capability, so it cannot unmount a mask.
	const noCapability = "0000000000000000"
	want := map[string]string{
		"masked": "", "mask": "writable", "read-only": "refused", "tree": "writable",
		"installdir": "", lymdirs.FarmTreeStoreDirName: "masked", lymdirs.FarmBuildStoreDirName: "masked", "capeff": noCapability, "capamb": noCapability,
	}
	diskCheck := ""
	if disk := writableDiskDir(t); disk != "" {
		diskCheck = `if [ -w '` + disk + `' ]; then echo disk=writable; else echo disk=read-only; fi`
		want["disk"] = "read-only"
	} else {
		t.Log("no disk directory is writable here, so only the read-only / is checked")
	}
	farmArgs := []string{"-test-mask", masked, "-test-read-only", readOnly}
	// In the runner's user namespace a root-owned file reads as owned by the overflow uid; its copy is the run user's.
	copyCheck := ""
	if dir, file := rootOwnedFile(); dir != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		farmArgs = append(farmArgs, "-test-owned-copy", dir)
		copyCheck = strings.Join([]string{
			`owner=$(stat -c %u '` + file + `'); [ "$owner" = "$(id -u)" ] && owner=run-user; echo "copy-owner=$owner"`,
			`echo "copy-sum=$(sha256sum <'` + file + `' | cut -d' ' -f1)"`,
			`if touch '` + dir + `/made' 2>/dev/null; then echo copy=writable; else echo copy=refused; fi`,
		}, "\n")
		want["copy-owner"], want["copy-sum"], want["copy"] = "run-user", hex.EncodeToString(sum[:]), "refused"
	} else {
		t.Log("no directory looked in holds a root-owned file this test may read, so no owned copy is checked")
	}
	binary := lymbin.InstallFarm(t, lymbin.Build(t))
	farm := farmkit.ConnectFarm(t, binary, 1, func(tb testing.TB, argv []string, stdin []byte, stderr io.Writer) *exec.Cmd {
		return lymbin.StartFarm(tb, append(argv, farmArgs...), stdin, stderr)
	})
	lease := leaseOn(t, farm)
	// The host cannot seed the tree and build stores: the server's RAM root lies in its own mount namespace.
	// A store is masked when the runner's mount table lists it as a mount point.
	ramRoot := filepath.Join(farm.TestRoot, "ram")
	maskedStore := func(name string) string {
		path := filepath.Join(ramRoot, name)
		return `if grep -q ' ` + path + ` ' /proc/mounts; then echo ` + name + `=masked; else echo ` + name + `=open; fi`
	}
	request := commandRequest(lease.Answer().Tree, strings.Join([]string{
		`echo "init=$(tr '\0' ' ' </proc/1/cmdline)"`,
		`echo "links=$(PATH="$PATH:/usr/sbin:/sbin" ip -o link show | tr '\n' '|')"`,
		`echo "masked=$(ls -A '` + masked + `')"`,
		`echo "installdir=$(ls -A '` + filepath.Dir(binary) + `')"`,
		maskedStore(lymdirs.FarmTreeStoreDirName),
		maskedStore(lymdirs.FarmBuildStoreDirName),
		`echo "capeff=$(awk '/^CapEff:/ { print $2 }' /proc/self/status)"`,
		`echo "capamb=$(awk '/^CapAmb:/ { print $2 }' /proc/self/status)"`,
		`if touch '` + masked + `/made'; then echo mask=writable; fi`,
		`if touch '` + readOnly + `/made' 2>/dev/null; then echo read-only=writable; else echo read-only=refused; fi`,
		diskCheck,
		copyCheck,
		// The last entry at / is the one the runner's namespace sees there.
		`while read -r _ target _ options _; do [ "$target" = / ] && root=$options; done </proc/mounts; echo "root=$root"`,
		`if touch made; then echo tree=writable; fi`,
	}, "\n"))
	request.TimeoutSeconds = 60
	var output bytes.Buffer

	_, ok, err := lease.Run(context.Background(), request, noTree, &output)

	if err != nil || !ok {
		t.Fatalf("Run() = %v, %v; want a result\n%s", ok, err, output.String())
	}
	facts := map[string]string{}
	for line := range strings.Lines(output.String()) {
		if key, value, found := strings.Cut(strings.TrimSuffix(line, "\n"), "="); found {
			facts[key] = value
		}
	}
	if !strings.HasPrefix(facts["init"], binary+" "+farmwire.FarmCommand+" "+RunnerMode+" ") {
		t.Errorf("init = %q; want the runner, %s %s %s, as its PID namespace's init",
			facts["init"], binary, farmwire.FarmCommand, RunnerMode)
	}
	links := strings.Split(strings.TrimSuffix(facts["links"], "|"), "|")
	if len(links) != 1 || !strings.Contains(links[0], " lo: ") || !strings.Contains(links[0], ",UP") {
		t.Errorf("links = %q; want loopback alone, up", links)
	}
	for key, value := range want {
		if got, found := facts[key]; !found || got != value {
			t.Errorf("%s = %q (found %v); want %q\n%s", key, got, found, value, output.String())
		}
	}
	if first, _, _ := strings.Cut(facts["root"], ","); first != "ro" {
		t.Errorf("options of / = %q; want read-only first\n%s", facts["root"], output.String())
	}
	for dir, wantNames := range map[string][]string{masked: {"host.sock"}, readOnly: nil} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		if !slices.Equal(names, wantNames) {
			t.Errorf("entries of %s on the host = %q; want %q", dir, names, wantNames)
		}
	}
}
