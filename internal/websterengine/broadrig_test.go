// broadrig_test.go is the shared rig of the engine's broad tests.
// It copies each test's hub from one hub template holding one pair.
// It builds the pair's geometry as production wires it.
// It writes the run's plan, state, gate config and outcome through their real writers.

package websterengine_test

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planglyph"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/websterengine"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// webRigTemplate is a hub at the "." anchor holding the pair hubforge.TemplatePairSlug.
var webRigTemplate = &hubforge.Registration{
	Key:  "websterengine-rig",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}},
}

// webRig is one test's copy of the template hub.
type webRig struct {
	hub *hubforge.Hub
	// root is the pair's code worktree.
	root string
	loc  *lymcwd.Location
	// geom reads the real repository and the real code index.
	geom websterengine.Geometry
}

// newWebRig returns a fresh copy of webRigTemplate.
func newWebRig(t *testing.T) *webRig {
	t.Helper()
	hub := hubforge.CopyRegistered(t, webRigTemplate)
	root := hub.PairCodeWorktree(hubforge.TemplatePairSlug)
	loc, err := lymcwd.ResolveWorktree(root)
	if err != nil {
		t.Fatalf("ResolveWorktree(%s): %v", root, err)
	}
	geom := hubgeom.WebsterGeometry(loc)
	geom.Index = planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), geom.GateSlots, geom.GateWaitDir, nil)
	return &webRig{hub: hub, root: root, loc: loc, geom: geom}
}

// parentBranch returns the parent branch the pair's origin record names, as the verbs read it.
func (r *webRig) parentBranch() (string, error) {
	origin, found, err := fabricengine.ReadOrigin(r.loc)
	if err != nil {
		return "", err
	}
	if !found {
		return "", errors.New("the pair has no fabric origin record")
	}
	return origin.ParentBranch, nil
}

// mergeParent commits a file on the parent branch in the hub's prime and merges it into the pair's branch.
// It returns the merge commit.
func (r *webRig) mergeParent(t *testing.T, path string) string {
	t.Helper()
	parent, err := r.parentBranch()
	if err != nil {
		t.Fatalf("parentBranch: %v", err)
	}
	gitkit.CommitFile(t, r.hub.PrimeWorktree(), path, path, "parent: "+path)
	r.git(t, "merge", "--no-ff", "-m", "merge "+parent, parent)
	return r.head(t)
}

// mergeSide commits a file on the new branch side and merges it, not from the parent, into the pair's branch.
func (r *webRig) mergeSide(t *testing.T, side string) {
	t.Helper()
	branch := gitkit.CurrentBranch(t, r.root)
	r.git(t, "checkout", "-b", side)
	r.commit(t, side+".txt", side, side+" commit")
	r.git(t, "checkout", branch)
	r.git(t, "merge", "--no-ff", "-m", "merge "+side, side)
}

// commit writes content at the slash-separated path of the code worktree, commits it and returns the commit.
func (r *webRig) commit(t *testing.T, path, content, subject string) string {
	t.Helper()
	return gitkit.CommitFile(t, r.root, path, content, subject)
}

// git runs one git command in the code worktree and returns its trimmed output.
func (r *webRig) git(t *testing.T, args ...string) string {
	t.Helper()
	return gitkit.Git(t, r.root, args...)
}

// head returns the code worktree's HEAD commit.
func (r *webRig) head(t *testing.T) string {
	t.Helper()
	return gitkit.RevParse(t, r.root, "HEAD")
}

// seedRun writes plan into the plan directory and saves a run state holding that plan's baseline.
func (r *webRig) seedRun(t *testing.T, plan plankit.Plan) *websterengine.State {
	t.Helper()
	plankit.Write(t, r.geom.PlanDir, plan)
	st := &websterengine.State{}
	if err := websterengine.RestampPlanBaseline(st, r.geom.PlanDir, r.geom.WebsterDir); err != nil {
		t.Fatalf("RestampPlanBaseline: %v", err)
	}
	r.save(t, st)
	return st
}

// save writes st as the run's state.json.
func (r *webRig) save(t *testing.T, st *websterengine.State) {
	t.Helper()
	if err := websterengine.SaveState(r.geom.WebsterDir, r.geom.ScratchDir, st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
}

// load returns the run's state.json.
func (r *webRig) load(t *testing.T) *websterengine.State {
	t.Helper()
	st, err := websterengine.LoadState(r.geom.WebsterDir, r.geom.ScratchDir)
	if err != nil || st == nil {
		t.Fatalf("LoadState() = %v, %v; want the run's state", st, err)
	}
	return st
}

// parsedPlan returns the plan seedRun wrote and its execution batches, one per card in card order.
func (r *webRig) parsedPlan(t *testing.T) (*planparser.Plan, []batcher.Batch) {
	t.Helper()
	plan, err := planparser.ParsePlan(r.geom.PlanDir)
	if err != nil {
		t.Fatalf("ParsePlan(%s): %v", r.geom.PlanDir, err)
	}
	batches := make([]batcher.Batch, len(plan.Cards))
	for i, card := range plan.Cards {
		batches[i] = batcher.Batch{Cards: []planparser.Card{card}}
	}
	return plan, batches
}

// declareGateTier declares command as tier0 of the hub's gate config, whose template gate keys all list tier0.
func (r *webRig) declareGateTier(t *testing.T, command string) {
	t.Helper()
	tier := fmt.Sprintf("{command: %q, timeout_min: 1, counter: go-json}", command)
	pairs := []yamlengine.KV{{Key: "tiers.tier0", Value: tier}}
	if _, err := configengine.Set(fabricengine.ConfigDirs(r.loc), gateslot.ConfigSpec(), configengine.LayerDefault, pairs); err != nil {
		t.Fatalf("set the gate tier: %v", err)
	}
}

// setGateCommand is declareGateTier for a test whose gate runs.
// It puts the built `lym` first on the process-global `PATH`, since the gate's command is a `lym gate test` call,
// so the calling test is not parallel.
// It also turns pushes off for the process:
// a `lym` run in the hub otherwise leaves a detached pusher writing into the test's directory while cleanup removes it.
func (r *webRig) setGateCommand(t *testing.T, command string) {
	t.Helper()
	t.Setenv("FABRIC_SKIP_PUSH", "1")
	r.declareGateTier(t, command)
	lymbin.PutFirstOnPath(t)
}

// writeOutcome writes an outcome.yaml naming outcome into the run directory.
func (r *webRig) writeOutcome(t *testing.T, outcome string) {
	t.Helper()
	reason := "null"
	if outcome == "stuck" {
		reason = "the rig's run is stuck"
	}
	if err := os.MkdirAll(r.geom.WebsterDir, 0o755); err != nil {
		t.Fatalf("create the run directory: %v", err)
	}
	content := fmt.Sprintf("outcome: %s\nstuck_reason: %s\nbatches_done: 1\n", outcome, reason)
	if err := os.WriteFile(websterengine.OutcomePath(r.geom.WebsterDir), []byte(content), 0o644); err != nil {
		t.Fatalf("write outcome.yaml: %v", err)
	}
}
