// stencilseed.go runs the stencil and deployed-specs seed pass once per process.
// The pass reconciles the board's stencils and specs subtrees against their shipped registries.
// The pass logs its mutation record and never puts it in a command's JSON envelope.

package main

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/stencilsource"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// seedStencils runs the seed pass for the hub this process is in.
// It does nothing under go test, for a command that opts out, or when the invocation resolves no hub.
func seedStencils(cmd *cobra.Command) {
	// This guard must stay ahead of any geometry resolution, which spawns `git rev-parse --show-toplevel`.
	// Cobra runs this root PersistentPreRunE for every Runnable command,
	// and parent groups count as Runnable, since each carries a RunE.
	// Without the guard, the untagged cmd/lym tests that drive a Runnable command would spawn git as a side effect,
	// which would break the Test Tier Purity Invariant for the whole package.
	if testing.Testing() {
		return
	}

	// A command that carries the skip annotation reads no stencils, so the pass is waste for it.
	// Skipping also matters for a long-lived process, such as the detached per-hub daemon.
	// Without it, the process could commit in the hub.
	// This early return sits ahead of stencilSeedTarget,
	// so an opted-out command resolves no geometry and spawns no `git rev-parse`.
	if skipStencilSeed(cmd) {
		return
	}

	hub, worktree, ok := stencilSeedTarget(cmd.Context())
	if !ok {
		return
	}
	running := buildvcs.Running()
	// The read path orders writers the way the refresh does, so a descendant build's board copy is never read unchecked.
	stencilstore.RegisterOrdering(stencilsource.StencilSource(worktree, "", running).Older)
	seedStencilsAt(hub, worktree, stencilstore.ModeFor(buildinfo.IsDev(), buildinfo.IsProduction(), running.Clean()), running, boardengine.SpawnSync)
}

// skipStencilSeed reports whether cmd opts out of the stencil seed pass.
// It does so by carrying clihelp.SkipStencilSeedAnnotation set to clihelp.AnnotationEnabled.
func skipStencilSeed(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}
	return cmd.Annotations[clihelp.SkipStencilSeedAnnotation] == clihelp.AnnotationEnabled
}

// stencilSeedTarget decides whether this process should seed stencils.
// When it should, it reports the hub and worktree to seed against.
// It is a separate function so that a test can observe the gate,
// which is unreachable through the pre-run under testing.Testing().
//
// The gate requires the hub-level directory, not this worktree's own pairing,
// since the write targets the hub-level stencils directory.
// Never narrow it to the pairing, which is a regression, not a tightening:
// seeding would stop in situations that seed correctly,
// namely an ordinary worktree at the Bolt checkout, an unpaired sibling,
// and a worktree whose paired sibling has been removed.
func stencilSeedTarget(ctx context.Context) (hub, worktree string, ok bool) {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		// No geometry to resolve for this invocation.
		// Some commands legitimately have no hub, such as `lym fabric clone`.
		// The pass is therefore skipped rather than failing.
		return "", "", false
	}

	// preflight.HubPresent performs the lymcwd.Resolve this pass needs;
	// calling lymcwd.Resolve again would double the `git rev-parse` spawn this pre-run makes before every command.
	l, present := preflight.HubPresent(cwd)
	if !present {
		return "", "", false
	}

	return l.HubPath, l.WorktreePath(), true
}

// seedStencilsAt reconciles the board's stencils and deployed-specs subtrees against their shipped registries.
// It commits whatever each one wrote.
// It has no go test guard, so a test can drive it against a real hub,
// and mode and running let it drive a production mode under a chosen identity without a stamped test binary.
//
// With neither subtree due, it runs no git and touches no network.
// Keep both subtrees in one pull-first Bolt write, stencils then specs:
// a second pull and seed-commit drop before the specs could drop the stencils commit of the same pass.
// After a write that committed, it calls startBoardPusher with the Bolt checkout,
// so that the seed commits reach origin without waiting for a later board write.
// The pass is best-effort: a skipped pull or a failure is only logged.
// It sleeps no standing wait on origin's host: the pull is refused, and a later command seeds.
// A dev build in a hub that is not its sandbox seeds nothing.
func seedStencilsAt(hub, worktree string, mode stencilstore.Mode, running buildvcs.Identity, startBoardPusher func(boltDir string) error) {
	if sandboxhub.DevBuildLeaves(hub) {
		return
	}

	sourceDir := filepath.Join(worktree, "contracts", "stencils")
	if _, err := os.Stat(sourceDir); err != nil {
		// The empty string means "no source tree here",
		// which keeps the port-back drift warning silent in a consumer repo instead of firing on every run.
		sourceDir = ""
	}

	var writes []fabricengine.BoltWrite
	if write, due := seedSubtree(fabriclayout.StencilsDir(hub), fabriclayout.StencilsSubtreeRel(), stencils.Registry(), mode, stencilsource.StencilSource(worktree, sourceDir, running), "stencils"); due {
		writes = append(writes, write)
	}

	// Specs take no sourceDir: it exists only to drive the port-back drift warning,
	// which serves an authoring workflow specs do not have,
	// since the loomyard-side file is the single source of truth and a deployed copy is never authored.
	// No single sourceDir shape would fit them either: the travelling docs live in different directories,
	// and one's basename differs from its registered name.
	if write, due := seedSubtree(fabriclayout.SpecsDir(hub), fabriclayout.SpecsSubtreeRel(), specs.Registry(), mode, stencilsource.StencilSource(worktree, "", running), "specs"); due {
		writes = append(writes, write)
	}

	if len(writes) == 0 {
		return
	}

	boltDir := fabriclayout.BoltDir(hub)
	release := gitexec.HoldHostWaitsUnslept()
	res, err := fabricengine.NewBolt(boltDir).PullThenCommitWritten(context.Background(), writes, fabricengine.NewMutations(hub))
	release()
	if err != nil {
		logger.Warn("stencilseed: seeding the board failed", "error", err)
		return
	}
	if res.Skipped != "" {
		logger.Info("stencilseed: seeding skipped, the board could not be brought up to date", "skip", string(res.Skipped))
		return
	}
	logger.Info("stencilseed: seeded", "commits", len(res.SHAs), "shas", res.SHAs)
	if !res.Committed {
		return
	}
	if err := startBoardPusher(boltDir); err != nil {
		logger.Warn("stencilseed: the board's pusher did not start, so the seed commits wait for the board's next push", "bolt", boltDir, "error", err)
	}
}

// seedSubtree reports whether reconciling baseDir against registry would write anything.
// baseDir is the board subtree rooted at subtreeRel.
// When it would, it returns the board write.
// The write commits under the seed subject for label, "stencils" or "specs", and the running binary.
// Run the write in a pull-first Bolt write, so that it reconciles against an up-to-date copy.
// It reports the paths it wrote, prefixed with subtreeRel.
// A failed due-check is only logged and reports nothing due, since a failure here must not fail any lym command.
func seedSubtree(baseDir, subtreeRel string, registry stencilstore.Registry, mode stencilstore.Mode, source stencilstore.Source, label string) (fabricengine.BoltWrite, bool) {
	due, err := stencilstore.WritesDue(baseDir, registry, mode, source)
	if err != nil {
		logger.Warn("stencilseed: checking for due writes failed", "subtree", label, "error", err)
		return fabricengine.BoltWrite{}, false
	}
	if !due {
		return fabricengine.BoltWrite{}, false
	}

	return fabricengine.BoltWrite{
		Message: fabriclayout.SeedCommitMessage(label, fabricengine.BinaryLabel()),
		Write: func() ([]string, error) {
			written, err := stencilstore.Reconcile(baseDir, registry, mode, source)
			if err != nil {
				return nil, fmt.Errorf("reconcile the %s subtree: %w", label, err)
			}
			paths := make([]string, len(written))
			for i, rel := range written {
				paths[i] = path.Join(subtreeRel, rel)
			}
			return paths, nil
		},
	}, true
}
