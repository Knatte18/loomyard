// baselineraise.go implements `lym gate baseline raise`, the stated step that lifts Go test packages' baselines.

package gatecli

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
)

// baselineCmd builds `lym gate baseline`, the group of the cost baseline verbs.
func baselineCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "baseline",
		Short: "the cost and test count baselines of the hub's Go test packages",
		Args:  cobra.ArbitraryArgs,
		RunE:  clihelp.GroupRunE,
	}
	var reason string
	raise := &cobra.Command{
		Use:         "raise <package>... --reason <why>",
		Short:       "state why a change makes Go test packages costlier or adds tests to them, so their baselines are set again",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: fmt.Sprintf(`Can be used to land a change that has to make a Go test package costlier or add tests to it.
It states the rise of each package, named as go test -json names it.
It drops the packages' cost baselines on this machine in every tier and keeps them open for the worktree's task.
Until that task's work lands, with what its %s calls measured on the tree that lands, a call judges their cost by %s alone.
That task's own calls, and a batch's gate on its chain commit, also pass them holding more tests
than at the merge base with the parent branch.
A package two tasks raised stays open until both land. A rise whose task never lands lapses after %d days.
lym gate report shows each rise with its task and reason.`,
			gateslot.FinalizeGateKey, keyName(gateslot.PackageBudgetSecKey), int(gateslot.BaselineRaiseHold.Hours()/24)),
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, packages []string) error {
			clihelp.SetExit(cmd.Context(), runBaselineRaise(cmd.Context(), cmd.OutOrStdout(), packages, reason, time.Now()))
			return nil
		},
	}
	raise.Flags().StringVar(&reason, "reason", "", "why the change makes the packages costlier")
	if err := raise.MarkFlagRequired("reason"); err != nil {
		panic(fmt.Sprintf("gate baseline raise: mark --reason required: %v", err))
	}
	cmd.AddCommand(raise)
	return cmd
}

// pathAsPackageRefusal is the refusal of pkg, a path given where a package's import path belongs.
func pathAsPackageRefusal(pkg string) string {
	return fmt.Sprintf("gate baseline raise: %q is a path, not a package's import path; way forward: name each package by its import path, as the cost finding's line prints it, then re-run the same command", pkg)
}

// runBaselineRaise states a rise of packages' cost with reason at now.
// The rise is the task's of the worktree that holds ctx's directory.
func runBaselineRaise(ctx context.Context, out io.Writer, packages []string, reason string, now time.Time) int {
	if strings.TrimSpace(reason) == "" {
		return output.Err(out, "gate baseline raise: --reason is empty; way forward: pass the cause of the rise, such as the broad test the change adds, then re-run the same command")
	}
	for _, pkg := range packages {
		if strings.HasPrefix(pkg, ".") || strings.HasPrefix(pkg, "/") {
			return output.Err(out, pathAsPackageRefusal(pkg))
		}
	}
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate baseline raise: cannot read the working directory: %v; way forward: re-run the same command", err))
	}
	location, inHub, err := resolveHub(cwd)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate baseline raise: %v; way forward: re-run the same command", err))
	}
	if !inHub {
		if location, inHub = hubOfRepository(cwd); !inHub {
			return output.Err(out, fmt.Sprintf("gate baseline raise: %s is in no hub, and the cost baselines live in a hub's gate directory; way forward: run the same command from a worktree of the hub", cwd))
		}
	}
	baselinesPath := gateslot.BaselinesPath(hubgeom.GateDir(location))
	if folder := folderAsPackage(location.WorktreePath(), baselinesPath, packages); folder != "" {
		return output.Err(out, pathAsPackageRefusal(folder))
	}
	_, hasTask, err := fabricengine.ReadOrigin(location)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate baseline raise: read the worktree's fabric origin record: %v; way forward: take the step it names, then re-run the same command", err))
	}
	slug := ""
	if hasTask {
		slug = location.WorktreeName
	}
	if err := gateslot.RaiseBaselines(baselinesPath, packages, slug, reason, now); err != nil {
		return output.Err(out, fmt.Sprintf("gate baseline raise: %v; way forward: re-run the same command", err))
	}
	return output.Ok(out, map[string]any{"packages": packages, "slug": slug, "reason": reason})
}

// folderAsPackage returns the first of packages that is only a folder's path in the worktree at root.
// It returns "" when there is none.
// A folder's path that the baseline record at baselinesPath holds is a package's import path too.
// So is the import path of a package with Go files in a module of the worktree.
func folderAsPackage(root, baselinesPath string, packages []string) string {
	baselines, err := gateslot.ReadBaselines(baselinesPath)
	if err != nil {
		logger.Warn("gate baseline raise: could not read the cost baselines, so only the modules tell a package from a folder", "cause", err)
	}
	folders := slices.DeleteFunc(slices.Clone(packages), func(pkg string) bool {
		_, recorded := baselines.Packages[pkg]
		return recorded || !isFolder(filepath.Join(root, pkg))
	})
	if len(folders) == 0 {
		return ""
	}
	modules := worktreeModules(root)
	for _, folder := range folders {
		// An import path is clean, so a spelling such as a trailing slash marks a path.
		if folder != path.Clean(folder) || !holdsPackage(modules, folder) {
			return folder
		}
	}
	return ""
}

// worktreeModules returns the Go modules under root. A directory that cannot be read adds none.
func worktreeModules(root string) []goModule {
	var modules []goModule
	// The walk function returns no error, so the walk returns none either.
	_ = fs.WalkDir(os.DirFS(root), ".", func(file string, _ fs.DirEntry, err error) error {
		if err != nil || path.Base(file) != goModFile {
			return nil
		}
		dir := filepath.Join(root, filepath.FromSlash(path.Dir(file)))
		if modulePath := impactset.ModulePath(dir); modulePath != "" {
			modules = append(modules, goModule{dir: dir, path: modulePath})
		}
		return nil
	})
	return modules
}

// holdsPackage reports whether one of modules has a package with Go files at importPath.
func holdsPackage(modules []goModule, importPath string) bool {
	return slices.ContainsFunc(modules, func(module goModule) bool {
		rel := module.relativePackage(importPath)
		if rel == importPath {
			return false
		}
		names, err := workingTree{root: module.dir}.goFiles(rel)
		return err == nil && len(names) > 0
	})
}

// isFolder reports whether name is the path of an existing folder.
func isFolder(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.IsDir()
}
