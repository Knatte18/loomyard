// policycheck_integration_linux_test.go pins what a hub says of a policy that tenter refuses while its camp runs.
// A program that replays recorded answers stands in for tenter, so the test needs no tenter on the machine.

package tentengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/tentengine"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The recorded answers are those of tenter v1.7.0 on 2027-01-02, over a camp whose policy names a missing pack.
// Only the hub's path is replaced, by recordedHub.
// The list of camps is the file testdata/camps-v1.7.0.json.
// The tier6 flow of this package holds the same case against the installed tenter.
const (
	recordedHub  = "/home/user/shop-LYMHUB"
	recordedShow = "tenter: error: /home/user/shop-LYMHUB/_tenter/policy.yaml:3: the pack no-such-pack is not shipped with tenter, " +
		"and there is no /home/user/shop-LYMHUB/_tenter/packs/no-such-pack.yaml\n"
	recordedApprove = "tenter: no agent asks for a change of the policy\n"
	// replayScript answers each command with its recording, from the folder the script lies in.
	replayScript = `#!/bin/sh
dir=${0%/*}
case "$1" in
camps) cat "$dir/camps" ;;
show) cat "$dir/show" >&2; exit 125 ;;
approve) cat "$dir/approve" >&2 ;;
*) echo "no recording of tenter $*" >&2; exit 1 ;;
esac
`
)

func TestAPolicyThatTenterRefusesIsNamedWhileTheCampRuns(t *testing.T) {
	tiergate.Require(t, 1)
	// Not parallel: t.Setenv changes the PATH of the whole process.

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hub, err := filepath.EvalSymlinks(h.Path)
	if err != nil {
		t.Fatal(err)
	}
	filekit.Write(t, filepath.Join(hub, "_tenter", "policy.yaml"), plainPolicy+"packs: [no-such-pack]\n")
	camps, err := os.ReadFile(filepath.Join("testdata", "camps-v1.7.0.json"))
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	for name, recorded := range map[string]string{"camps": string(camps), "show": recordedShow, "approve": recordedApprove} {
		filekit.Write(t, filepath.Join(bin, name), strings.ReplaceAll(recorded, recordedHub, hub))
	}
	if err := os.WriteFile(filepath.Join(bin, "tenter"), []byte(replayScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	const fault = "policy.yaml:3: the pack no-such-pack"
	if out := status(t, h.PrimeWorktree()); !strings.Contains(out, `"state":"running"`) || !strings.Contains(out, fault) {
		t.Errorf("lym tent status = %s; want a running camp and a problem that holds %q", out, fault)
	}
	if err := tentengine.EnsureCamp(t.Context(), hubgeom.TentGeometry(h.Path)); err == nil || !strings.Contains(err.Error(), fault) {
		t.Errorf("EnsureCamp() = %v; want a refusal that holds %q", err, fault)
	}
}
