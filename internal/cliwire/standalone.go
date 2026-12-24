// standalone.go holds StandaloneRequest and Standalone, the types of the standalone prologue.

package cliwire

import (
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/standalonegeom"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// StandaloneRequest carries one standalone-mode wiring call's raw flag values, as parsed.
// ResolveStandalone makes them absolute itself.
//
// Resolving a value again after hub mode has resolved it is intended and harmless on an absolute value:
// do not remove the hub branch's own resolution to avoid the repeat.
type StandaloneRequest struct {
	Cwd             string
	StencilsDirFlag string
	TargetDirFlag   string
}

// Standalone is the resolved target and derived state identity of a standalone-mode run.
// It also carries every told directory the caller needs to finish building its engine stack.
type Standalone struct {
	Target      string
	StateDir    string
	Hash8       string
	StencilsDir string
	// SpecsDir is the resolved standalone deployed-specs directory.
	// There is no --specs-dir flag, so it is always the derived default.
	SpecsDir string
}

// StandaloneStateDir returns the state directory a standalone run of target anchors its config at.
// target must be absolute.
// It derives the directory only: it creates nothing and redirects no sink.
func StandaloneStateDir(target string) (string, error) {
	stateDir, _, err := standalonestate.Derive(target)
	return stateDir, err
}

// ResolveStandalone performs the whole ordered standalone prologue.
// It puts the told directories to the installed guard first.
// It resolves the target and derives the state identity, then refuses nested geometry.
// It redirects the durable sink, and seeds the stencils and specs directories.
// Every fallible step returns the zero Standalone alongside its error, and no step is best-effort.
//
// The durable sink is armed lazily, on the first Info-or-above record.
// The redirect therefore binds only if no statement before it logs.
// It cannot come first, because Derive's stateDir is what tells it where to point.
// Every statement above the redirect must stay log-free.
// No logging statement may be added below the redirect where it could be hoisted above it.
//
// The nested-geometry refusal runs after standalonestate.Derive and before the sink redirect.
// It also runs before any substrate boot.
// The stencils seed failure is a hard error here, because nothing else will ever create that directory.
// The seed runs only for the derived default.
// A curated stencil set named by --stencils-dir is never rewritten from under the operator.
// These asymmetries must not be simplified away.
//
// The specs seed runs unconditionally, outside the stencils-override guard.
// --stencils-dir overrides the stencils set only, and no flag overrides specs.
// An edited deployed spec is still protected: the reconcile policy warns on it and never overwrites it.
// Like the stencils seed, its failure is a hard error, because nothing else creates this directory.
// Otherwise a reconcile failure would surface much later as a less informative prompt-render failure.
func (m Module) ResolveStandalone(req StandaloneRequest) (Standalone, error) {
	target, err := m.resolveStandaloneTarget(req.Cwd, req.TargetDirFlag)
	if err != nil {
		return Standalone{}, err
	}

	stateDir, hash8, err := standalonestate.Derive(target)
	if err != nil {
		return Standalone{}, err
	}

	if err := m.refuseNestedStandaloneGeometry(target, stateDir); err != nil {
		return Standalone{}, err
	}

	// The redirect must come before any statement below that can log.
	logger.SetDurableSinkDirWithWorktreeRoot(standalonegeom.LogsDir(stateDir), target)

	stencilsDir := ResolveToldDir(req.Cwd, req.StencilsDirFlag)
	// A curated stencil set that is missing must refuse here, before the run lock is taken and substrate boots.
	// Refusing later would fail at the first prompt render.
	if err := m.RefuseUnreadableStencilsDir(stencilsDir); err != nil {
		return Standalone{}, err
	}
	if stencilsDir == "" {
		// Seed only the standalone default: a curated stencil set the operator named is never rewritten.
		stencilsDir = standalonegeom.StencilsDir(stateDir)
		if _, err := stencilstore.Reconcile(stencilsDir, stencils.Registry(), stencilstore.ModeFor(buildinfo.IsDev(), buildinfo.IsProduction(), buildvcs.Running().Clean()), stencilstore.Source{}); err != nil {
			// Nothing else creates this directory, so a reconcile failure is a hard error here.
			// Otherwise every prompt render would fail later with a less informative message.
			return Standalone{}, fmt.Errorf("%s: seed the standalone stencils directory %s: %w", m.Name, stencilsDir, err)
		}
	}

	// This block logs nothing, so it does not widen the log-free obligation of the redirect above it.
	specsDir := standalonegeom.SpecsDir(stateDir)
	if _, err := stencilstore.Reconcile(specsDir, specs.Registry(), stencilstore.ModeFor(buildinfo.IsDev(), buildinfo.IsProduction(), buildvcs.Running().Clean()), stencilstore.Source{}); err != nil {
		return Standalone{}, fmt.Errorf("%s: seed the standalone specs directory %s: %w", m.Name, specsDir, err)
	}

	return Standalone{
		Target:      target,
		StateDir:    stateDir,
		Hash8:       hash8,
		StencilsDir: stencilsDir,
		SpecsDir:    specsDir,
	}, nil
}

// resolveStandaloneTarget returns standalone mode's target directory, in one spelling.
// The target is cwd when targetDirFlag is empty, and otherwise targetDirFlag made absolute against cwd.
// It is then symlink-normalized and lifted to the root of the repository it sits in.
// The result is always absolute.
//
// The target is an identity here, not merely a path:
// it names the state directory, the reed socket and the tmux session.
// Two spellings of one repository must therefore not give two targets,
// and where an operator stands inside a repository must not change which repository they drive.
// A directory with no repository above it is not lifted, since standalone mode also covers a plain directory.
//
// A told --target-dir must exist and be a directory.
// Do not drop that check: a missing path or a file would silently resolve to the enclosing repository,
// and the run would drive that one instead of the one the operator named.
// cwd itself is not checked: it is where the process already is.
func (m Module) resolveStandaloneTarget(cwd, targetDirFlag string) (string, error) {
	told := cwd
	if targetDirFlag != "" {
		told = ResolveToldDir(cwd, targetDirFlag)
		info, err := os.Stat(told)
		if err != nil {
			return "", fmt.Errorf("%s: --target-dir %s (resolved to %s) cannot be read: %w -- a target that is not there is not an empty target, it silently resolves to whichever repository encloses it", m.Name, targetDirFlag, told, err)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%s: --target-dir %s (resolved to %s) is not a directory -- the standalone target is a repository to drive, and a file resolves to whichever repository encloses it", m.Name, targetDirFlag, told)
		}
	}
	return RepositoryRootOf(standalonestate.Normalize(told)), nil
}
