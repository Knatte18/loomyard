// broadrig_test.go is the shared rig of the verbs' broad tests.
// It copies each test's hub from one hub template holding one pair, at the root anchor or at a subpath anchor.
// It wires the CLI over the pair as production does and runs verbs at the pair's anchor.

package webstercli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/websterengine"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// cliRigTemplate is a hub at the "." anchor holding the pair hubforge.TemplatePairSlug.
var cliRigTemplate = &hubforge.Registration{
	Key:   "webstercli-rig",
	Base:  hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}},
	Build: seedRigStencils,
}

// cliRigSubpathTemplate is cliRigTemplate at the "backend" anchor.
var cliRigSubpathTemplate = &hubforge.Registration{
	Key:   "webstercli-rig-backend",
	Base:  hubforge.Shape{Anchor: "backend", Pairs: []string{hubforge.TemplatePairSlug}},
	Build: seedRigStencils,
}

// seedRigStencils seeds the shipped stencils into the template's hub, since the verbs read them from disk.
func seedRigStencils(tb testing.TB, h *hubforge.Hub) {
	stencilkit.SeedInto(tb, fabriclayout.StencilsDir(h.Path))
}

// cliRig is one test's copy of a template hub with a CLI wired over its pair.
type cliRig struct {
	hub *hubforge.Hub
	// root is the pair's code worktree.
	root string
	loc  *lymcwd.Location
	cli  *websterCLI
}

// newCLIRig returns a fresh copy of cliRigTemplate.
func newCLIRig(t *testing.T) *cliRig {
	t.Helper()
	return wireCLIRig(t, cliRigTemplate)
}

// newCLIRigAtSubpath returns a fresh copy of cliRigSubpathTemplate.
func newCLIRigAtSubpath(t *testing.T) *cliRig {
	t.Helper()
	return wireCLIRig(t, cliRigSubpathTemplate)
}

// wireCLIRig copies template and wires a CLI over its pair in hub mode, as the verbs' pre-run does.
func wireCLIRig(t *testing.T, template *hubforge.Registration) *cliRig {
	t.Helper()
	hub := hubforge.CopyRegistered(t, template)
	root := hub.PairCodeWorktree(hubforge.TemplatePairSlug)
	loc, err := lymcwd.ResolveWorktree(root)
	if err != nil {
		t.Fatalf("ResolveWorktree(%s): %v", root, err)
	}
	cli := &websterCLI{}
	if err := cli.wire(loc, preflight.ModeHub, loc.AnchorPath(), "", "", ""); err != nil {
		t.Fatalf("wire(%s): %v", root, err)
	}
	return &cliRig{hub: hub, root: root, loc: loc, cli: cli}
}

// run executes one `lym webster` verb at the pair's anchor and returns its decoded envelope.
func (r *cliRig) run(t *testing.T, args ...string) map[string]any {
	t.Helper()
	root := &cobra.Command{Use: "webster"}
	r.cli.addVerbs(root)
	var out bytes.Buffer
	clihelp.ExecuteIn(root, r.loc.AnchorPath(), &out, args)
	var envelope map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &envelope); err != nil {
		t.Fatalf("webster %v output %q is not one JSON envelope: %v", args, out.String(), err)
	}
	return envelope
}

// commit writes content at the slash-separated path of the code worktree, commits it and returns the commit.
func (r *cliRig) commit(t *testing.T, path, content, subject string) string {
	t.Helper()
	return gitkit.CommitFile(t, r.root, path, content, subject)
}

// seedRun writes plan into the plan directory and saves a run state holding that plan's baseline.
func (r *cliRig) seedRun(t *testing.T, plan plankit.Plan) *websterengine.State {
	t.Helper()
	plankit.Write(t, r.cli.geom.PlanDir, plan)
	st := &websterengine.State{}
	if err := websterengine.RestampPlanBaseline(st, r.cli.geom.PlanDir, r.cli.geom.WebsterDir); err != nil {
		t.Fatalf("RestampPlanBaseline: %v", err)
	}
	if err := websterengine.SaveState(r.cli.geom.WebsterDir, r.cli.geom.ScratchDir, st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	return st
}

// setConfig sets the dotted key of the hub's gate or fabric config to value.
func (r *cliRig) setConfig(t *testing.T, module, key, value string) {
	t.Helper()
	specs := map[string]configengine.Spec{"gate": gateslot.ConfigSpec(), "fabric": fabricengine.ConfigSpec()}
	spec, ok := specs[module]
	if !ok {
		t.Fatalf("setConfig: the rig writes no %q config", module)
	}
	pairs := []yamlengine.KV{{Key: key, Value: value}}
	if _, err := configengine.Set(fabricengine.ConfigDirs(r.loc), spec, configengine.LayerDefault, pairs); err != nil {
		t.Fatalf("set %s.%s: %v", module, key, err)
	}
}

// failCorrespondenceRecord puts a directory where the pair's records worktree keeps its correspondence index,
// so the next records commit lands and recording it fails.
func (r *cliRig) failCorrespondenceRecord(t *testing.T) {
	t.Helper()
	records := fabricengine.RecordsWorktree(r.loc)
	corrIndex := filepath.Join(gitkit.Git(t, records, "rev-parse", "--absolute-git-dir"), "fabric-corrindex.json")
	if err := os.RemoveAll(corrIndex); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(corrIndex, 0o755); err != nil {
		t.Fatal(err)
	}
}
