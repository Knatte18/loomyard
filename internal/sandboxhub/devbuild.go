// devbuild.go decides which hubs a build that is no production build may bring up and write.

package sandboxhub

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hardenshed"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// warnedHubs holds the path of each hub this process has warned about leaving as it stands.
var warnedHubs sync.Map

// RefuseDevBuild returns why the running binary may not bring up or write the hub at hubPath.
// What it may then not write are the tracked hub-wide files and the instruction files of the hub's worktrees.
// It returns nil for a production build, and for any other build in one of its sandboxes.
// Those of a dev build are the hubs that creel.sandbox_hubs of the hub it was built in lists,
// and the hubs under the harden sandbox root of the worktree it was built in.
// The hub it was built in is never one, and a list that does not read lists no hub.
// Those of a build with no channel are the hubs under the directory that LYM_TEST_HUBS names.
func RefuseDevBuild(hubPath string) error {
	if buildinfo.IsProduction() {
		return nil
	}
	if !buildinfo.IsDev() {
		return refuseUnstampedBuild(hubPath)
	}
	permitted, err := devBuildMayWrite(buildinfo.Checkout, hubPath)
	if permitted {
		return nil
	}
	refusal := fmt.Errorf("this lym is a dev build and the hub %s is not its sandbox; "+
		"way forward: run the installed lym here, or, to try the dev build, run it in a hub that %s of the hub it was built in lists",
		hubPath, creelconfig.KeyName(creelconfig.SandboxHubsKey))
	if err != nil {
		return fmt.Errorf("%w; no sandbox was found because: %w", refusal, err)
	}
	return refusal
}

// refuseUnstampedBuild returns why a build with no channel may not write the hub at hubPath.
// It returns nil for a hub of a test run.
func refuseUnstampedBuild(hubPath string) error {
	if testHubs := os.Getenv(lymtemp.TestHubsEnv); filepath.IsAbs(testHubs) && liesUnder(testHubs, hubPath) {
		return nil
	}
	return fmt.Errorf("this lym carries no build channel, so it counts as a dev build, and the hub %s is not its sandbox; "+
		"way forward: run the installed lym here, or, to try this code, build it with ./deploy-dev and run that build in a hub that %s of the hub it was built in lists",
		hubPath, creelconfig.KeyName(creelconfig.SandboxHubsKey))
}

// DevBuildLeaves reports whether the running binary leaves the tracked hub-wide files of the hub at hubPath alone,
// and the instruction files of its worktrees.
// It does for exactly the hubs RefuseDevBuild refuses.
// The first true answer for a hub logs one warning that nothing is reconciled there.
func DevBuildLeaves(hubPath string) bool {
	refusal := RefuseDevBuild(hubPath)
	if refusal == nil {
		return false
	}
	if _, warned := warnedHubs.LoadOrStore(filepath.Clean(hubPath), true); !warned {
		logger.Warn("sandboxhub: nothing was reconciled, so the hub's config, stencils, specs and instruction files stay as they stand", "hub", hubPath, "cause", refusal)
	}
	return true
}

// devBuildMayWrite reports whether the hub at hubPath is a sandbox of a dev build made in the worktree at checkout.
func devBuildMayWrite(checkout, hubPath string) (bool, error) {
	if checkout == "" {
		return false, errors.New("the build does not say which worktree it was made in; way forward: build it again with ./deploy-dev")
	}
	built, err := lymcwd.NamedWorktree(filepath.Dir(checkout), filepath.Base(checkout))
	if err != nil {
		return false, fmt.Errorf("place the worktree %s the build was made in: %w", checkout, err)
	}
	if resolvedPath(built.HubPath) == resolvedPath(hubPath) {
		return false, nil
	}
	if liesUnder(hardenshed.SandboxRoot(built.AnchorPath()), hubPath) {
		return true, nil
	}
	target, _ := fabricengine.ReadShortname(fabriclayout.BoltDir(hubPath))
	if target == "" {
		return false, nil
	}
	sandboxes, err := sandboxesOfHub(built.HubPath)
	if err != nil || !slices.Contains(sandboxes, target) {
		return false, err
	}
	return recordedAt(target, hubPath)
}

// liesUnder reports whether path lies below root once the links in both are resolved.
func liesUnder(root, path string) bool {
	rel, err := filepath.Rel(resolvedPath(root), resolvedPath(path))
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

// resolvedPath returns path with its links resolved, or path cleaned when it does not resolve.
func resolvedPath(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return resolved
}
