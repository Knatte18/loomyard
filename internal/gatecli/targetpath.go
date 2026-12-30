// targetpath.go settles which directory an explicit target's path is read from:
// the directory its run starts in, or the worktree root when the path names nothing there.
// It then hands a runner that reads no path the words for what owns it.

package gatecli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
)

// withRerootedTargets returns plan with the explicit targets of each listed run as the run's directory reads them.
// A target typed from the worktree root thereby reaches a tier whose dir is a subdirectory.
// A line on request.stderr names each tier whose targets changed.
func withRerootedTargets(plan []tierRun, request testRequest) []tierRun {
	for _, run := range plan {
		if run.scopeForm != scopeTargets || !gateslot.HoldsTargets(run.tier.Command) {
			continue
		}
		for i, inv := range run.invocations {
			share := request
			share.targets = inv.targets
			targets := share.targetsIn(resolveRunDir(request.root, inv.dir))
			if slices.Equal(targets, inv.targets) {
				continue
			}
			printLine(request.stderr, rerootedLine(tierName(run.number), inv.dir, inv.targets, targets))
			run.invocations[i].targets = targets
		}
	}
	return plan
}

// withOwnerTargets returns plan with the explicit targets of each listed run as the words its test command selects by.
// Only a run whose scope kind has such words changes, and a line on request.stderr names them.
// It returns an error that refuses the call when nothing owns one of the targets.
func withOwnerTargets(ctx context.Context, cfg gateslot.Config, plan []tierRun, request testRequest) ([]tierRun, error) {
	for _, run := range plan {
		ownerTargets := tierScopeKind(cfg, run.tier).ownerTargets
		if ownerTargets == nil || run.scopeForm != scopeTargets || !gateslot.HoldsTargets(run.tier.Command) {
			continue
		}
		for i, inv := range run.invocations {
			runDir := resolveRunDir(request.root, inv.dir)
			targets, err := ownerTargets(ctx, request.tents.of(run.number), request.root, runDir, inv.targets)
			if err != nil {
				if slices.ContainsFunc(plan, func(other tierRun) bool { return other.number != run.number }) {
					err = fmt.Errorf("gate test: %s, which runs in %s, refuses the call: %w; when another tier's workspace holds the targets, "+
						"name with --tier only the tiers whose workspace holds them", tierName(run.number), runDir, err)
				}
				return nil, err
			}
			if slices.Equal(targets, inv.targets) {
				continue
			}
			printLine(request.stderr, fmt.Sprintf("gate test: %s reads the targets %s as %s", tierName(run.number),
				renderTargetList(inv.targets, " ", "targets"), renderTargetList(targets, " ", "targets")))
			run.invocations[i].targets = targets
		}
	}
	return plan, nil
}

// rerootedLine returns the stderr line for targets a run in dir reads differently from how they were typed.
// It names only the targets that changed, as typed and as read.
// typed and read have equal length.
func rerootedLine(runLabel, dir string, typed, read []string) string {
	var typedChanged, readChanged []string
	for i := range typed {
		if typed[i] != read[i] {
			typedChanged = append(typedChanged, typed[i])
			readChanged = append(readChanged, read[i])
		}
	}
	return fmt.Sprintf("gate test: %s runs in %s, where %s names nothing, so the paths from the worktree root are read as %s",
		runLabel, dir, renderTargetList(typedChanged, " ", "targets"), renderTargetList(readChanged, " ", "targets"))
}

// targetsIn returns the call's explicit targets as a run in the directory runDir reads them.
// A call with -C keeps its targets as typed, since they are relative to that directory.
func (r testRequest) targetsIn(runDir string) []string {
	if r.dir != "" {
		return r.targets
	}
	targets := make([]string, len(r.targets))
	for i, target := range r.targets {
		targets[i] = rerootTarget(r.root, runDir, target)
	}
	return targets
}

// rerootTarget returns target relative to runDir when it names an existing path under runDir only from root.
// Any other target comes back as typed: one that exists in runDir, an absolute path, and a word that names no path.
// A trailing `/...` and a leading `./` are kept.
func rerootTarget(root, runDir, target string) string {
	if filepath.IsAbs(target) {
		return target
	}
	named, wildcard := strings.CutSuffix(filepath.ToSlash(target), "/...")
	fromRoot := filepath.Join(root, filepath.FromSlash(named))
	if pathExists(filepath.Join(runDir, filepath.FromSlash(named))) || !pathExists(fromRoot) {
		return target
	}
	rel, err := filepath.Rel(runDir, fromRoot)
	if err != nil || !filepath.IsLocal(rel) {
		return target
	}
	rel = filepath.ToSlash(rel)
	if strings.HasPrefix(named, "./") && rel != "." {
		rel = "./" + rel
	}
	if wildcard {
		rel += "/..."
	}
	return rel
}

// pathExists reports whether a file or directory exists at path.
func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
