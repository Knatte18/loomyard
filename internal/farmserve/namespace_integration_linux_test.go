// namespace_integration_linux_test.go runs commands on a built farm server in the non-root mode.
// It reads what the runner's namespaces and mount steps leave the commands.

package farmserve

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunnerNamespacesAndMounts(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	masked, readOnly := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(masked, "host.sock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// The package's directory lies on a disk mount, which the runner's view makes read-only.
	disk, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	binary := lymbin.InstallFarm(t, lymbin.BuildFarm(t))
	farm := farmkit.ConnectFarm(t, binary, 1, func(tb testing.TB, argv []string, stdin []byte, stderr io.Writer) *exec.Cmd {
		return lymbin.StartFarm(tb, append(argv, "-test-mask", masked, "-test-read-only", readOnly), stdin, stderr)
	})
	lease := leaseOn(t, farm)
	request := commandRequest(lease.Answer().Tree, strings.Join([]string{
		`echo "init=$(tr '\0' ' ' </proc/1/cmdline)"`,
		`echo "links=$(PATH="$PATH:/usr/sbin:/sbin" ip -o link show | tr '\n' '|')"`,
		`echo "masked=$(ls -A '` + masked + `')"`,
		`if touch '` + masked + `/made'; then echo mask=writable; fi`,
		`if touch '` + readOnly + `/made' 2>/dev/null; then echo read-only=writable; else echo read-only=refused; fi`,
		`if [ -w '` + disk + `' ]; then echo disk=writable; else echo disk=read-only; fi`,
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
	if !strings.HasPrefix(facts["init"], binary+" "+RunnerMode+" ") {
		t.Errorf("init = %q; want the runner, %s %s, as its PID namespace's init", facts["init"], binary, RunnerMode)
	}
	links := strings.Split(strings.TrimSuffix(facts["links"], "|"), "|")
	if len(links) != 1 || !strings.Contains(links[0], " lo: ") || !strings.Contains(links[0], ",UP") {
		t.Errorf("links = %q; want loopback alone, up", links)
	}
	want := map[string]string{
		"masked": "", "mask": "writable", "read-only": "refused", "disk": "read-only", "tree": "writable",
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
