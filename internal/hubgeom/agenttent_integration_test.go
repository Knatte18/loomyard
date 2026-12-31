// agenttent_integration_test.go settles a real hub pair for agents in tents, and refuses one an agent has changed.

package hubgeom_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tentconfig"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// setTentAgents writes value as the hub's switch of the kinds that start in a tent.
func setTentAgents(t *testing.T, l *lymcwd.Location, value string) {
	t.Helper()
	pairs := []yamlengine.KV{{Key: tentconfig.AgentsKey, Value: value}}
	if err := configengine.Set(fabricengine.ConfigDirs(l), tentconfig.ConfigSpec(), configengine.LayerDefault, pairs); err != nil {
		t.Fatal(err)
	}
}

func TestAgentTents_StartNoAgentWhereAnEarlierOneChangedThePair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyRegistered(t, geometryHub)
	l, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(templatePrimeTaskA))
	if err != nil {
		t.Fatal(err)
	}
	tents := hubgeom.NewAgentTents(l)

	var ofNoRun []agentconfig.Role
	for _, kind := range append(slices.Clone(agentconfig.Roles()), tentconfig.KindBurlerFixer) {
		if !tents.Known(kind) {
			t.Errorf("Known(%q) = false; want every kind to be able to start in a tent", kind)
		}
		if !tents.OfRun(kind) {
			ofNoRun = append(ofNoRun, kind)
		}
	}
	slices.Sort(ofNoRun)
	if want := []agentconfig.Role{"agent", "board-tidy", "friction", "intake", "orch", "triage"}; !reflect.DeepEqual(ofNoRun, want) {
		t.Errorf("the kinds that work in no run = %q; want %q", ofNoRun, want)
	}

	setTentAgents(t, l, "[burler]")
	access, err := hubgeom.NewReedAccess(l, shuttleengine.Worktree{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []agentconfig.Role{agentconfig.RoleBurler}; !reflect.DeepEqual(access.ShuttleConfig.TentAgents, want) {
		t.Errorf("TentAgents = %q; want %q", access.ShuttleConfig.TentAgents, want)
	}

	if err := tents.SettlePair(); err != nil {
		t.Fatalf("SettlePair() of an untouched pair = %v; want nil", err)
	}

	anchor, elsewhere := l.AnchorPath(), t.TempDir()

	// The kinds that edit the change description get its folder.
	// Whether a camp runs is not judged here, so the answer of Check is not read.
	if err := os.RemoveAll(loomengine.LandingDir(l)); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []agentconfig.Role{agentconfig.RolePRReviewer, tentconfig.KindBurlerFixer, agentconfig.RoleOrch} {
		_ = tents.Check(shuttleengine.TentAgent{Engine: "claude", Kind: kind})
		if _, err := os.Stat(loomengine.LandingDir(l)); err != nil {
			t.Errorf("the landing folder after Check() of %s: %v", kind, err)
		}
		if err := os.RemoveAll(loomengine.LandingDir(l)); err != nil {
			t.Fatal(err)
		}
	}

	// A start through the real tents and engines, of which none needs a camp to be refused.
	// launched keeps a start that passes them from opening a pane.
	launched := errors.New("launched")
	var launchedInTent bool
	start := func(agents []agentconfig.Role, engine, runDir string, kind agentconfig.Role) error {
		t.Helper()
		claude, err := access.Engines.Lookup("claude")
		if err != nil {
			t.Fatal(err)
		}
		codex, err := access.Engines.Lookup("codex")
		if err != nil {
			t.Fatal(err)
		}
		engines := shuttleengine.NewEngineSet("claude", map[string]shuttleengine.Engine{
			"claude": stoppedEngine{Engine: claude, TentSessions: claude.(shuttleengine.TentSessions), inTent: &launchedInTent, stop: launched},
			"codex":  codex,
		})
		config := access.ShuttleConfig
		config.TentAgents, config.RunDir = agents, runDir
		runner := shuttleengine.NewRunner(&shuttlefake.Reed{}, engines, anchor, l.WorktreePath(), config)
		runner.SetTents(tents)
		spec := shuttleengine.Spec{Prompt: "x", HandWrittenPrompt: true, TentKind: kind, OutputFiles: []string{filepath.Join(anchor, "_lym", "reviews", "out.md")}}
		spec.Engine = engine
		_, err = runner.Start(spec)
		return err
	}
	reviewers := []agentconfig.Role{agentconfig.RoleBurler}
	for _, tt := range []struct {
		name   string
		agents []agentconfig.Role
		engine string
		runDir string
		kind   agentconfig.Role
		want   string
	}{
		{"ANamedKindThatIsNone", []agentconfig.Role{"stranger"}, "claude", "", "stranger", `takes "stranger" off`},
		{"ANamedKindOfNoRunWithNoCamp", []agentconfig.Role{agentconfig.RoleOrch}, "claude", "", agentconfig.RoleOrch, "does not start"},
		{"ANamedKindOfNoRunOnAnEngineWithNoPack", []agentconfig.Role{agentconfig.RoleTriage}, "codex", "", agentconfig.RoleTriage, "no pack in tenter"},
		{"AnEngineWithNoPack", reviewers, "codex", "", agentconfig.RoleDarn, "no pack in tenter"},
		{"ARunFolderOutsideTheWorktree", reviewers, "claude", elsewhere, agentconfig.RoleDarn, "run_dir"},
		{"ARunFolderOutsideDotLym", reviewers, "claude", "docs/runs", agentconfig.RoleDarn, "run_dir"},
		{"ANamedKindWithNoCamp", reviewers, "claude", "", agentconfig.RoleBurler, "does not start"},
	} {
		err := start(tt.agents, tt.engine, tt.runDir, tt.kind)
		if !errors.Is(err, shuttleengine.ErrTentRefused) || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: Start() = %v; want a refusal of the tent switch that holds %q", tt.name, err, tt.want)
		}
	}
	if err := start(reviewers, "claude", "", agentconfig.RoleDarn); !errors.Is(err, launched) || launchedInTent {
		t.Errorf("Start() of a kind the switch does not name = %v, in a tent: %v; want a launch outside one", err, launchedInTent)
	}
	if err := start(reviewers, "claude", elsewhere, agentconfig.RoleOrch); !errors.Is(err, launched) || launchedInTent {
		t.Errorf("Start() of the orch while the switch names a reviewer = %v, in a tent: %v; want a launch outside one, wherever the runs lie", err, launchedInTent)
	}
	planted := filepath.Join(h.PairRecordsSibling(templatePrimeTaskA), "_lym", "planted")
	if err := os.Symlink(".", planted); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		kind   agentconfig.Role
		folder string
		want   string
	}{
		{"AKindThatIsNone", "stranger", filepath.Join(anchor, "_lym", "reviews"), "starts in no tent"},
		{"AnOrchsFileInTheCode", agentconfig.RoleOrch, filepath.Join(anchor, "docs"), "writes no code"},
		{"AReviewersFileInTheCode", agentconfig.RoleBurler, filepath.Join(anchor, "docs"), "writes no code"},
		{"AFolderThatHoldsLymsOwnFiles", agentconfig.RoleDarn, filepath.Join(anchor, "_lym"), "is no folder an agent"},
		{"LoomsScratchFolder", agentconfig.RoleDarn, loomengine.LoomScratchDir(l), "is no folder an agent"},
		{"LoomsDurableFolder", agentconfig.RoleDarn, loomengine.LoomDurableDir(l), "is no folder an agent"},
		{"AnotherPairsFolder", agentconfig.RoleDarn, filepath.Join(h.PairCodeWorktree(templatePrimeTaskB), "_lym", "landing"), "is no folder an agent"},
		{"AFolderThroughAPlantedLink", agentconfig.RoleBurler, filepath.Join(anchor, "_lym", "planted"), "through a link"},
	} {
		err := tents.Check(shuttleengine.TentAgent{Engine: "claude", Kind: tt.kind, Writable: []string{tt.folder}})
		if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "way forward: ") {
			t.Errorf("%s: Check() = %v; want a refusal that holds %q", tt.name, err, tt.want)
		}
	}

	link := filepath.Join(anchor, ".lym")
	for _, target := range []string{filepath.Join(elsewhere, "gone"), elsewhere} {
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if err := tents.SettlePair(); err == nil || !strings.Contains(err.Error(), "the folder of its own pair") {
			t.Errorf("SettlePair() with .lym led to %s = %v; want a refusal", target, err)
		}
	}
	if err := hubgeom.PairCheck(l)(); err == nil {
		t.Error("PairCheck() of a changed pair while the switch names a kind = nil; want a refusal")
	}
	hold := verifytree.NewPauseHold(pauserecord.Geometry{}, nil)
	hold.Admit = hubgeom.PairCheck(l)
	ran := filepath.Join(t.TempDir(), "ran")
	paths := verifytree.NewPaths(l.WorktreePath(), t.TempDir())
	_, err = verifytree.Verify(context.Background(), paths, verifytree.Site{Label: "weave gate", Hold: hold}, "echo ran > '"+ran+"'")
	if err == nil || !strings.Contains(err.Error(), "the folder of its own pair") {
		t.Errorf("Verify() over a changed pair = %v; want the refusal of the pair check", err)
	}
	if _, err := os.Stat(ran); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the command's file after a refused Verify(): %v; want none", err)
	}
	setTentAgents(t, l, "[]")
	if err := hubgeom.PairCheck(l)(); err != nil {
		t.Errorf("PairCheck() of a changed pair while the switch names none = %v; want nil", err)
	}
}

// stoppedEngine is a real engine whose Prepare records whether the launch is in a tent and ends the start there.
type stoppedEngine struct {
	shuttleengine.Engine
	shuttleengine.TentSessions
	inTent *bool
	stop   error
}

func (e stoppedEngine) Prepare(_ string, spec shuttleengine.Spec, _ shuttleengine.Config) (shuttleengine.Launch, error) {
	*e.inTent = spec.InTent
	return shuttleengine.Launch{}, e.stop
}
