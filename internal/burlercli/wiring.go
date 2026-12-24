// wiring.go holds burler's mode decision and the engine-stack construction for whichever mode wins.
// The mode decision lives in wire so a test can drive it with a given preflight.Mode.
// Driving the real pre-run would spawn git, which breaks the Test Tier Purity Invariant.

package burlercli

import (
	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/cliwire"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/standalonegeom"
)

// burlerProgram is the program name burler signs its notices to the orch with.
const burlerProgram = "BURLER"

// wireModule holds burler's own data for the wiring prologue the CLIs share.
// No production file in internal/cliwire may name a caller such as burler,
// so the message text that differs between callers lives here.
//
// Plan is nil because burler parses no plan.
var wireModule = cliwire.Module{
	Name:             "burler",
	StateArtifacts:   "instruction files, shuttle run directories and trace logs",
	TargetRole:       "the repository it reviews",
	TargetRecourse:   "Review a target",
	HubTargetSubject: "the anchor path is already the target",
}

// wire computes hub or standalone mode from loc and mode, then builds the whole engine stack onto c:
// the module configs, the reed and claude engines, the shuttleengine.Runner, and the burlerengine.Engine.
//
// mode == preflight.ModeHub selects hub mode, because loc's paths are real.
// preflight.ModeStandalone selects standalone mode.
// It covers a plain downloaded git repository and an unresolvable cwd alike.
// preflight.ResolveMode returns a nil Location for both, and wire cannot tell them apart.
//
// There is no plan-dir flag parameter, because burler parses no plan.
//
// wire never sees the refused case: a ResolveMode error aborts the pre-run before wire is called.
// A refusal is a resolution verdict rather than a wiring choice, so mode carries only two reachable values here.
//
// cwd is the already-resolved working directory.
// wire uses it as standalone's --target-dir default and as the base for relative flag values.
// wire never resolves cwd itself.
// stencilsDirFlag and targetDirFlag are the raw values of the two persistent flags, as parsed;
// an empty string means the operator passed none.
//
// Both are made absolute here, via cliwire.ResolveToldDir.
// This is the one boundary that still knows the directory the operator typed them from.
// A relative value stored verbatim resolves against this process's cwd,
// but the pane burler spawns runs at the target (standalone) or the anchor (hub).
// Every other told path in this codebase is required absolute for the same reason.
//
// wire performs no cwd resolution and spawns no process.
// Every path it touches is supplied by the caller (loc, cwd) or read from the filesystem,
// so a test can drive it directly.
//
// wireStandalone takes no loc, because a standalone session must never read a fictional Location.
func (c *burlerCLI) wire(loc *lymcwd.Location, mode preflight.Mode, cwd, stencilsDirFlag, targetDirFlag string) error {
	stencilsDir := cliwire.ResolveToldDir(cwd, stencilsDirFlag)

	if mode == preflight.ModeHub {
		return c.wireHub(loc, stencilsDir, targetDirFlag)
	}
	return c.wireStandalone(cwd, stencilsDir, targetDirFlag)
}

// wireHub builds the engine stack for hub mode onto c.
// stencilsDirOverride must be absolute or empty: a raw flag value must not be honoured.
func (c *burlerCLI) wireHub(loc *lymcwd.Location, stencilsDirOverride, targetDirFlag string) error {
	if err := wireModule.RefuseTargetDirInHubMode(targetDirFlag); err != nil {
		return err
	}

	// Both configs anchor at loc.AnchorPath(), the worktree the operator is standing in.
	// They never anchor at WorktreeRoot or at a fabric sibling.
	// hubgeom.BurlerGeometry reports that same anchor path as its WorktreeRoot.
	shuttleCfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(loc), "shuttle")
	if err != nil {
		return err
	}

	// An absent lenses.yaml is not an error: the template applies.
	lensesCfg, err := lenses.Load(fabricengine.ConfigDirs(loc))
	if err != nil {
		return err
	}

	reedCfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(loc), "reed")
	if err != nil {
		return err
	}

	language, err := languageconfig.Load(fabricengine.ConfigDirs(loc))
	if err != nil {
		return err
	}
	languageSkills := language.Skills

	stencilsDir := fabriclayout.StencilsDir(loc.HubPath)
	if stencilsDirOverride != "" {
		// Hub and standalone mode must refuse the same --stencils-dir inputs.
		// Unchecked, a mistyped --stencils-dir fails only at the first instruction render.
		// By then the run lock and substrate boot have already run.
		if err := wireModule.RefuseUnreadableStencilsDir(stencilsDirOverride); err != nil {
			return err
		}
		stencilsDir = stencilsDirOverride
	}

	reedGeom, err := hubgeom.ReedGeometry(loc)
	if err != nil {
		return err
	}
	access, err := shuttleengines.Access(shuttleengines.AccessSpec{
		ReedConfig:    reedCfg,
		ReedGeometry:  reedGeom,
		ShuttleConfig: shuttleCfg,
		Dirs:          fabricengine.ConfigDirs(loc),
		Worktree:      hubgeom.EngineWorktree(loc),
	})
	if err != nil {
		return err
	}
	runner := access.Runner
	pauseGeom, err := hubgeom.PauseGeometry(loc)
	if err != nil {
		return err
	}
	runner.SetPause(pauseGeom)
	runner.SetNotifier(func(line string) error {
		_, err := orchcli.NotifyAsker(loc, loc.WorktreeName, burlerProgram, line)
		return err
	})
	runner.SetReplyProbe(creelcli.AwaitsReplyProbe(loc, burlerProgram))

	// A `lym burler` run is not a tapestry run and has no friction directory in either mode.
	burlerGeom, err := hubgeom.BurlerGeometry(loc)
	if err != nil {
		return err
	}
	burlerGeom.DefaultEngine = shuttleCfg.Engine
	c.engine = burlerengine.New(seatengine.RunnerShuttle(runner), burlerGeom, lensesCfg, stencilsDir, "", languageSkills)
	c.runner = runner
	c.languageSkills = languageSkills
	c.mode = "hub"
	c.stateDir = ""
	c.stencilsDir = stencilsDir
	return nil
}

// wireStandalone builds the engine stack for standalone mode onto c.
// stencilsDirOverride must be absolute or empty: a raw flag value must not be honoured.
func (c *burlerCLI) wireStandalone(cwd, stencilsDirOverride, targetDirFlag string) error {
	res, err := wireModule.ResolveStandalone(cliwire.StandaloneRequest{
		Cwd:             cwd,
		StencilsDirFlag: stencilsDirOverride,
		TargetDirFlag:   targetDirFlag,
	})
	if err != nil {
		return err
	}

	shuttleCfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: res.StateDir}, "shuttle")
	if err != nil {
		return err
	}
	// An absent lenses.yaml is not an error: the template applies.
	lensesCfg, err := lenses.Load(configengine.Dirs{Anchor: res.StateDir})
	if err != nil {
		return err
	}
	reedCfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: res.StateDir}, "reed")
	if err != nil {
		return err
	}

	reedGeom := standalonegeom.ReedGeometry(res.Target, res.StateDir, res.Hash8)
	reedEngine := reedengine.New(reedCfg, reedGeom, shuttleengines.EnvScrub())
	// The standalone anchor is the derived state directory, deliberately outside the worktree root.
	// NewRunner's containment assertion would refuse that layout.
	engines, err := shuttleengines.New(shuttleCfg, configengine.Dirs{Anchor: res.StateDir})
	if err != nil {
		return err
	}
	runner := shuttleengine.NewDetachedRunner(reedEngine, engines, reedGeom.AnchorPath, reedGeom.WorktreeRoot, reedGeom.PaneCwd, shuttleCfg)
	runner.SetPause(standalonegeom.PauseGeometry(res.StateDir))

	// Standalone's reed session lives on its own derived geometry, which no CLI verb reaches: `lym reed up` is hub-only.
	// The supervising run process, which lasts for the session's working lifetime, therefore boots it in-process,
	// and no detached daemon is needed as in hub mode.
	// Only assign the boot here, never execute it: wiring must not boot a tmux server.
	c.reedUp = func() error {
		_, err := reedEngine.Up()
		return err
	}

	// A `lym burler` run is not a tapestry run and has no friction directory in either mode.
	burlerGeom := standalonegeom.BurlerGeometry(res.Target, res.StateDir, res.Hash8)
	burlerGeom.DefaultEngine = shuttleCfg.Engine
	c.engine = burlerengine.New(seatengine.RunnerShuttle(runner), burlerGeom, lensesCfg, res.StencilsDir, "", c.languageSkills)
	c.mode = "standalone"
	c.stateDir = res.StateDir
	c.stencilsDir = res.StencilsDir
	return nil
}
