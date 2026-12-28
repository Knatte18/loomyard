// roleguard.go guards the mutating `lym fabric` verbs against a sandboxed task-session role:
// it decides which invocations such a role may run, and words the refusal of the others.

package fabriccli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/samplerengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/weftname"
	"github.com/spf13/cobra"
)

// sandboxRootRel is a worktree's sandbox root, relative to its anchor: the directory a hardener run makes its hubs in.
var sandboxRootRel = filepath.Join(lymdirs.DotLymDirName, lymdirs.HardenSandboxDirName)

// verbTargetDir returns the directory this invocation of cmd acts in.
// That is the cwd carried on its context, and for clone the destination its --into flag names.
func verbTargetDir(cmd *cobra.Command) (string, error) {
	cwd, err := lymcwd.CwdFrom(cmd.Context())
	if err != nil {
		return "", err
	}
	if cmd.Name() != "clone" {
		return cwd, nil
	}
	into, _ := cmd.Flags().GetString("into")
	return cloneDestination(cwd, into), nil
}

// resolveThroughExistingAncestor returns path with the symlinks of its deepest existing ancestor resolved.
// The part below that ancestor, which does not exist yet, is unchanged.
// The boolean result reports whether path could be resolved.
func resolveThroughExistingAncestor(path string) (string, bool) {
	current := filepath.Clean(path)
	var missing []string
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			return filepath.Join(append([]string{resolved}, missing...)...), true
		}
		if _, statErr := os.Lstat(current); statErr == nil {
			return "", false
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", false
		}
		missing = append([]string{filepath.Base(current)}, missing...)
		current = parent
	}
}

// worktreeOwningRecordsDir returns the worktree whose records sibling is the directory dir.
// A directory that is not a records sibling, or whose worktree is missing, comes back unchanged.
func worktreeOwningRecordsDir(dir string) string {
	owner, hasSuffix := strings.CutSuffix(filepath.Base(dir), weftname.Suffix)
	if !hasSuffix || owner == "" {
		return dir
	}
	ownerPath := filepath.Join(filepath.Dir(dir), owner)
	if info, err := os.Stat(ownerPath); err != nil || !info.IsDir() {
		return dir
	}
	return ownerPath
}

// inOwnSandboxRoot reports whether dir lies at or under the sandbox root of the worktree that the strand name identifies.
// The sandbox root is `.lym/harden-sandbox` at the worktree's anchor.
// That worktree is named by the name's slug and sits in the hub whose recorded shortname is the name's shortname.
// dir is judged where it lands, with the symlinks of its deepest existing ancestor resolved.
// A clone's destination that does not exist yet counts where it would be made.
func inOwnSandboxRoot(dir string, name agentname.Name) bool {
	current, ok := resolveThroughExistingAncestor(dir)
	if !ok {
		return false
	}
	for {
		if filepath.Base(current) == lymdirs.HardenSandboxDirName && filepath.Base(filepath.Dir(current)) == lymdirs.DotLymDirName {
			return isOwnSandboxRoot(current, name)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return false
		}
		current = parent
	}
}

// isOwnSandboxRoot reports whether root is the sandbox root of the worktree that the strand name identifies.
// root is a `.lym/harden-sandbox` directory with its symlinks resolved.
// The worktree root nearest above root, or the worktree whose records sibling holds root, is the worktree judged.
// The sandbox root at that worktree's anchor must resolve to root.
func isOwnSandboxRoot(root string, name agentname.Name) bool {
	for dir := filepath.Dir(filepath.Dir(root)); ; dir = filepath.Dir(dir) {
		worktree := worktreeOwningRecordsDir(dir)
		if location, err := lymcwd.ResolveWorktree(worktree); err == nil && location.WorktreePath() == worktree {
			if _, owned := ownWorktreeLocation(worktree, name); !owned {
				return false
			}
			own, ok := resolveThroughExistingAncestor(filepath.Join(location.AnchorPath(), sandboxRootRel))
			return ok && own == root
		}
		if filepath.Dir(dir) == dir {
			return false
		}
	}
}

// ownWorktreeLocation returns the location of worktree when it is the root of the strand name's own worktree.
// That worktree is named by the name's slug and sits in the hub whose recorded shortname is the name's shortname.
func ownWorktreeLocation(worktree string, name agentname.Name) (*lymcwd.Location, bool) {
	location, err := lymcwd.ResolveWorktree(worktree)
	if err != nil || location.WorktreeName != name.Slug || location.WorktreePath() != worktree {
		return nil, false
	}
	shortname, found := fabricengine.ReadShortname(fabriclayout.BoltDir(location.HubPath))
	return location, found && shortname == name.Shortname
}

// ownPairLocation returns the location of the strand name's own worktree for dir.
// It reports false unless the worktree nearest at or above dir is that worktree or its records sibling.
// dir is judged where it lands, with the symlinks of its deepest existing ancestor resolved.
func ownPairLocation(dir string, name agentname.Name) (*lymcwd.Location, bool) {
	current, ok := resolveThroughExistingAncestor(dir)
	if !ok {
		return nil, false
	}
	worktree := worktreeOwningRecordsDir(current)
	if enclosing, err := lymcwd.ResolveWorktree(worktree); err == nil {
		worktree = worktreeOwningRecordsDir(enclosing.WorktreePath())
	}
	return ownWorktreeLocation(worktree, name)
}

// benchPairProfiles are the run profiles whose darn writer makes its own bench pairs.
// Such a writer's work runs things on a real hub.
var benchPairProfiles = []string{runprofile.ResearchProfile, runprofile.GroundworkProfile, runprofile.DriverProfile}

// benchPairAdmitted reports whether the run of the task worktree at task may touch the bench pair benchSlug.
// It may when the run's identity record there names the darn recipe and the research, groundwork or driver profile,
// and no batten run directory on the prime names benchSlug, which would make the pair another run's.
// A slug that only a board entry names is not caught.
// A non-nil error says why an otherwise admitted run is barred from the pair, or which read failed.
func benchPairAdmitted(task *lymcwd.Location, benchSlug string) (bool, error) {
	run, found, err := shedrun.ReadRunUsageRecord(shedrun.UsageDir(task))
	if err != nil {
		return false, err
	}
	if !found || run.Recipe != shedrun.RecipeDarn || !slices.Contains(benchPairProfiles, run.Profile) {
		return false, nil
	}
	prime, err := hubgeom.PrimeWithoutGit(task)
	// A repository whose refs are not files can only be listed by git itself.
	if errors.Is(err, dotgit.ErrRefStorage) {
		prime, err = primeThroughGit(task)
	}
	if err != nil {
		return false, err
	}
	_, err = os.Stat(shedrun.RunDir(prime, benchSlug))
	switch {
	case err == nil:
		return false, fmt.Errorf("a batten run directory names %s, so that pair is another run's; take another number", benchSlug)
	case !errors.Is(err, fs.ErrNotExist):
		return false, fmt.Errorf("read the batten run directory of %s: %w", benchSlug, err)
	}
	return true, nil
}

// primeThroughGit returns the location of the hub's prime worktree.
func primeThroughGit(location *lymcwd.Location) (*lymcwd.Location, error) {
	name, err := fabricengine.PrimeName(location)
	if err != nil {
		return nil, err
	}
	return lymcwd.ResolveWorktree(fabricengine.WorktreePath(location, name))
}

// benchPairVerbs are the verbs a darn writer may run on a bench pair of its own task.
var benchPairVerbs = []string{"add", "remove"}

// benchPairVerb reports whether this invocation of cmd adds or removes a bench pair of the strand name's darn writer.
// The one argument is a bench pair slug of the writer's task.
// The verb acts in the writer's own worktree or its records sibling,
// and an add takes neither --parent nor --adopt-local, so the pair forks from the task branch.
// The run of that worktree must be one that may touch the pair.
// A non-nil error says why that run is barred from it.
func benchPairVerb(cmd *cobra.Command, name agentname.Name) (bool, error) {
	if !darnengine.IsWriter(name) || !slices.Contains(benchPairVerbs, cmd.Name()) {
		return false, nil
	}
	args := cmd.Flags().Args()
	if len(args) != 1 || !darnengine.IsBenchPairSlug(name.Slug, args[0]) {
		return false, nil
	}
	if cmd.Name() == "add" {
		parent, _ := cmd.Flags().GetString("parent")
		adoptLocal, _ := cmd.Flags().GetBool("adopt-local")
		if parent != "" || adoptLocal {
			return false, nil
		}
	}
	cwd, err := lymcwd.CwdFrom(cmd.Context())
	if err != nil {
		return false, err
	}
	location, ok := ownPairLocation(cwd, name)
	if !ok {
		return false, nil
	}
	return benchPairAdmitted(location, args[0])
}

// benchPairWayForward returns the clause a darn writer's refused add or remove carries.
// It names the bench pairs the writer may make itself.
func benchPairWayForward(taskSlug string) string {
	return fmt.Sprintf("; a darn writer on a run with profile %s adds and removes its own bench pairs itself: "+
		"a slug of the form %s<N> such as %s1, run from its task worktree, as `lym fabric add %s1` with no --parent or --adopt-local",
		strings.Join(benchPairProfiles, " or "), taskSlug+darnengine.BenchPairSlugInfix, taskSlug+darnengine.BenchPairSlugInfix, taskSlug+darnengine.BenchPairSlugInfix)
}

// taskSessionRefusal returns the refusal of `lym fabric <verb>` from the task session strandName, naming its ways forward.
func taskSessionRefusal(verb, strandName string) string {
	return fmt.Sprintf("lym fabric %s is refused from the task session %s outside a hub under its worktree anchor's %s; "+
		"build a scratch hub as a hubforge test fixture instead, or run it in a hub made with `lym harden sandbox new` under <anchor>/%s, "+
		"and when the work itself needs this verb, stop and report status: FAILED so the run ends stuck and the orch runs it",
		verb, strandName, sandboxRootRel, sandboxRootRel)
}

// mergeWayForward is the clause the refusal of a merge verb carries for a role that may run it in its own worktree.
const mergeWayForward = "; a merge task's writer and a sampler session run merge-in, merge-stage, merge --continue and " +
	"merge --abort themselves, from their own task worktree"

// mergeRole reports whether name is a role that merges in its own worktree: a merge task's writer or a sampler session.
func mergeRole(name agentname.Name) bool {
	return darnengine.IsMergeTaskWriter(name) || agentname.MatchesRole(name.Role, samplerengine.Role)
}

// inOwnPair reports whether this invocation of cmd acts in the strand name's own worktree or its records sibling.
func inOwnPair(cmd *cobra.Command, name agentname.Name) bool {
	cwd, err := lymcwd.CwdFrom(cmd.Context())
	if err != nil {
		return false
	}
	_, own := ownPairLocation(cwd, name)
	return own
}

// mergeTaskVerb reports whether this invocation of cmd is one a merge task needs:
// merge-in, merge-stage, and merge in its --continue and --abort forms.
func mergeTaskVerb(cmd *cobra.Command) bool {
	switch cmd.Name() {
	case "merge-in", "merge-stage":
		return true
	case "merge":
		concludes, _ := cmd.Flags().GetBool("continue")
		aborts, _ := cmd.Flags().GetBool("abort")
		return concludes || aborts
	}
	return false
}

// readerVerb reports whether this invocation of cmd only reads, so a sandboxed role may run it.
// A verb is a reader when fabricengine names it one and its arguments keep it so:
// shortname with no argument, prune and cleanup without --apply.
// Any other subcommand, one added later included, is not a reader.
func readerVerb(cmd *cobra.Command) bool {
	if !slices.Contains(fabriclayout.FabricReaderVerbs(), cmd.Name()) {
		return false
	}
	switch cmd.Name() {
	case "shortname":
		return cmd.Flags().NArg() == 0
	case "prune", "cleanup":
		apply, _ := cmd.Flags().GetBool("apply")
		return !apply
	}
	return true
}

// sandboxedRoleRefusal returns the refusal text when strandName names a sandboxed role running a verb it must not.
// It returns "" when the invocation may go on.
// A sandboxed role is a name that parses with a slug and a role other than the orch.
// An unset, empty, unparseable or slug-free name passes.
// The hidden teardown child of a removal passes, and so does a push by hand, which the shell guard refuses instead.
// A merge task's writer and a sampler session pass on the merge verbs in their own worktree.
// A darn writer on a research, groundwork or driver run passes on adding and removing its own bench pairs.
// It does so from its task worktree.
// Any verb passes when the directory it acts in lies under the sandbox root of the role's own worktree.
// The guard stops a mistaken call.
// It does not stop a session that rewrites the variable holding its strand name or makes a sandbox root of its own.
func sandboxedRoleRefusal(cmd *cobra.Command, strandName string) string {
	name, err := agentname.Parse(strandName)
	if err != nil || name.Slug == "" {
		return ""
	}
	if agentname.MatchesRole(name.Role, agentname.RoleOrch) {
		return ""
	}
	// The hidden teardown child inherits the strand name of the removal that spawned it.
	// A session an orch starts to push by hand carries a task role's name, which cannot tell it from the others.
	if cmd.Name() == fabriclayout.TeardownChildVerb || cmd.Name() == fabriclayout.HandPushVerb {
		return ""
	}
	benchAdmitted, benchErr := benchPairVerb(cmd, name)
	merges := mergeRole(name) && mergeTaskVerb(cmd)
	if readerVerb(cmd) || benchAdmitted || (merges && inOwnPair(cmd, name)) {
		return ""
	}
	if target, err := verbTargetDir(cmd); err == nil && inOwnSandboxRoot(target, name) {
		return ""
	}
	refusal := taskSessionRefusal(cmd.Name(), strandName)
	switch {
	case benchErr != nil:
		// The way forward would name the command just run, so the reason it is barred stands in its place.
		refusal += "; " + benchErr.Error()
	case darnengine.IsWriter(name) && slices.Contains(benchPairVerbs, cmd.Name()):
		refusal += benchPairWayForward(name.Slug)
	case merges:
		refusal += mergeWayForward
		// A worktree that cannot be resolved is refused even when it is the role's own, so the cause goes with it.
		if target, err := verbTargetDir(cmd); err == nil {
			if _, err := lymcwd.ResolveInside(target); err != nil {
				refusal += "; " + err.Error()
			}
		}
	}
	return refusal
}
