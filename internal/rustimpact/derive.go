// derive.go derives the crates a diff or a plan's seeds reach over a Cargo workspace's member graph.

package rustimpact

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// Scope is the crates a tier narrowed to a change runs.
// The zero Scope is the empty scope: nothing testable changed, so the tier runs nothing.
type Scope struct {
	// Whole means the tier runs whole, for the reason Fallback names.
	Whole    bool
	Fallback string
	// Packages are the workspace members the change reaches, sorted.
	// Each is the `name@version` spec cargo's `--package` selects it by.
	Packages []string
}

// manifestFile is the file that makes a directory a Cargo package or workspace.
const manifestFile = "Cargo.toml"

// packageOption is cargo's option that selects one package by its spec, written joined to the spec.
const packageOption = "--package="

// Targets returns the words that select the packages on a cargo or cargo-nextest command line, one per package.
func (s Scope) Targets() []string {
	targets := make([]string, len(s.Packages))
	for i, spec := range s.Packages {
		targets[i] = packageOption + spec
	}
	return targets
}

// DeriveDiff derives the Scope of the diff between base and the working tree in worktree, untracked files included.
// dir is the tier's directory, relative to worktree, and row the tier's language row.
// rules tells which changed files do not count; a foreign file that a member owns still counts for that member.
// cargo runs in tent, or outside for a nil one.
// A fallback is the Whole Scope with its reason and is no error.
func DeriveDiff(ctx context.Context, tent *tentrun.Tent, worktree, dir, base string, row langtable.Row, rules impactset.PathRules) (Scope, error) {
	diff, fallback, err := impactset.DiffFrom(ctx, worktree, base)
	if err != nil {
		return Scope{}, err
	}
	if fallback != "" {
		return wholeScope(fallback), nil
	}
	return deriveFromWorkspace(ctx, tent, worktree, dir, diff.Changed, row, rules)
}

// DeriveCards derives the Scope of a plan's seeds, each a file a card names, taken as a diff's changed files.
// dir is the tier's directory, relative to worktree, and row the tier's language row.
// rules tells which files do not count; a foreign file that a member owns still counts for that member.
// A seed that names no file runs whole.
// cargo runs in tent, or outside for a nil one.
// A fallback is the Whole Scope with its reason and is no error.
func DeriveCards(ctx context.Context, tent *tentrun.Tent, worktree, dir string, seeds []planparser.Seed, row langtable.Row, rules impactset.PathRules) (Scope, error) {
	if err := ctx.Err(); err != nil {
		return Scope{}, err
	}
	var files []string
	for _, seed := range seeds {
		if seed.File == "" {
			return wholeScope(fmt.Sprintf("%s names no file", seed.Ref)), nil
		}
		files = append(files, seed.File)
	}
	return deriveFromWorkspace(ctx, tent, worktree, dir, files, row, rules)
}

// deriveFromWorkspace derives the Scope of the changed worktree-relative paths over the workspace cargo reads in dir.
// A change of only inert paths, tool paths and foreign files outside every Cargo package is the empty scope.
// It needs no cargo.
func deriveFromWorkspace(ctx context.Context, tent *tentrun.Tent, worktree, dir string, changed []string, row langtable.Row, rules impactset.PathRules) (Scope, error) {
	changed = slices.DeleteFunc(slices.Clone(changed), func(rel string) bool {
		return rules.IsForeign(rel) && !impactset.UnderManifest(worktree, rel, manifestFile)
	})
	// The workspace root is unread until cargo runs, so the tier's dir stands for it here.
	if len(keptPaths(changed, dir, row, rules)) == 0 {
		return Scope{}, nil
	}
	workspace, err := ReadWorkspace(ctx, tent, worktree, dir)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Scope{}, ctxErr
		}
		return wholeScope(fmt.Sprintf("cargo metadata failed: %v", err)), nil
	}
	return DeriveChanges(workspace, changed, row, rules), nil
}

// DeriveChanges derives the Scope of the changed worktree-relative paths over workspace.
// It drops the inert paths and those under a tool path of the row at the worktree root or the workspace root.
// It drops the foreign paths that lie in no member too;
// a change left empty is the empty scope.
// The Scope holds each member that owns a changed file.
// A changed manifest of a member may turn on features of the crates it depends on,
// so it adds every member that one depends on, transitively,
// and every member that reaches a crate outside the workspace that one of these reaches.
// A changed file of such a crate that a member owns adds the members that reach the crate, its manifest as theirs.
// Every member that depends on one of all these joins them, transitively.
// The Scope is Whole, naming the reason, when any other changed file lies in no member.
// It is Whole too when a changed file is one of the row's build configuration files at the workspace root.
func DeriveChanges(workspace Workspace, changed []string, row langtable.Row, rules impactset.PathRules) Scope {
	var changedMembers, editedManifests []string
	for _, changedPath := range keptPaths(changed, workspace.Root, row, rules) {
		if path.Dir(changedPath) == workspace.Root && slices.Contains(row.Files.BuildConfig.BaseNames, path.Base(changedPath)) {
			return wholeScope(fmt.Sprintf("%s configures the whole workspace", changedPath))
		}
		owners := workspace.owners(changedPath)
		if len(owners) == 0 && rules.IsForeign(changedPath) {
			continue
		}
		if len(owners) == 0 {
			return wholeScope(fmt.Sprintf("%s lies in no workspace member", changedPath))
		}
		changedMembers = append(changedMembers, owners...)
		for _, member := range workspace.Members {
			if member.Manifest == changedPath {
				editedManifests = append(editedManifests, member.Name)
			}
			for _, crate := range member.OutsideCrates {
				if !strings.HasPrefix(changedPath, crate+"/") {
					continue
				}
				changedMembers = append(changedMembers, member.Name)
				if changedPath == crate+"/"+manifestFile {
					editedManifests = append(editedManifests, member.Name)
				}
			}
		}
	}
	dependencies, dependents := map[string][]string{}, map[string][]string{}
	for _, member := range workspace.Members {
		dependencies[member.Name] = member.Dependencies
		for _, dependency := range member.Dependencies {
			dependents[dependency] = append(dependents[dependency], member.Name)
		}
	}
	featured := workspace.sharingOutsideCrates(closureOf(editedManifests, dependencies))
	recompiled := slices.AppendSeq(changedMembers, maps.Keys(featured))
	return workspace.scopeOf(closureOf(recompiled, dependents))
}

// sharingOutsideCrates returns named and every member that shares a crate outside the workspace with one of named.
func (w Workspace) sharingOutsideCrates(named map[string]bool) map[string]bool {
	crates := map[string]bool{}
	for _, member := range w.Members {
		if named[member.Name] {
			for _, crate := range member.OutsideCrates {
				crates[crate] = true
			}
		}
	}
	sharing := maps.Clone(named)
	for _, member := range w.Members {
		if slices.ContainsFunc(member.OutsideCrates, func(crate string) bool { return crates[crate] }) {
			sharing[member.Name] = true
		}
	}
	return sharing
}

// closureOf returns names and every name that edges lead to from them, directly or through others.
func closureOf(names []string, edges map[string][]string) map[string]bool {
	reached := map[string]bool{}
	pending := slices.Clone(names)
	for len(pending) > 0 {
		name := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if !reached[name] {
			reached[name] = true
			pending = append(pending, edges[name]...)
		}
	}
	return reached
}

// PackagesAt returns the Scope of the members that a file or directory of the worktree stands for.
// They are the members that own rel, its slash path relative to the worktree, and those that own a path below it.
// The Scope is empty when there is none.
func (w Workspace) PackagesAt(rel string) Scope {
	named := map[string]bool{}
	for _, owner := range w.owners(rel) {
		named[owner] = true
	}
	for _, member := range w.Members {
		if rel == "." || slices.ContainsFunc(member.Claims, func(claim string) bool { return strings.HasPrefix(claim, rel+"/") }) {
			named[member.Name] = true
		}
	}
	return w.scopeOf(named)
}

// scopeOf returns the Scope of the members whose names are in named.
func (w Workspace) scopeOf(named map[string]bool) Scope {
	var packages []string
	for _, member := range w.Members {
		if named[member.Name] {
			packages = append(packages, member.Name+"@"+member.Version)
		}
	}
	slices.Sort(packages)
	return Scope{Packages: packages}
}

// owners returns the names of the members that own the worktree-relative path rel, none when no claim holds it.
// Every member claiming rel itself owns it, and so does the member with the longest claim on a directory above it.
// The member at the workspace root claims the directories of its targets, which may lie inside another member.
// The member whose package directory holds rel then owns it too.
func (w Workspace) owners(rel string) []string {
	var owners []string
	var rootMember, packageMember string
	rootDepth, packageDepth := -1, -1
	for _, member := range w.Members {
		holder, depth := &packageMember, &packageDepth
		if path.Dir(member.Manifest) == w.Root {
			holder, depth = &rootMember, &rootDepth
		}
		for _, claim := range member.Claims {
			switch {
			case rel == claim:
				owners = append(owners, member.Name)
			case strings.HasPrefix(rel, claim+"/") && len(claim) > *depth:
				*holder, *depth = member.Name, len(claim)
			}
		}
	}
	if packageDepth >= 0 {
		owners = append(owners, packageMember)
	}
	if rootDepth >= 0 && rootDepth >= packageDepth {
		owners = append(owners, rootMember)
	}
	return owners
}

// keptPaths returns the changed paths that are not inert and lie under no tool path of the row.
// A tool path counts at the worktree root and at buildRoot alone: a directory of that name elsewhere is source.
func keptPaths(changed []string, buildRoot string, row langtable.Row, rules impactset.PathRules) []string {
	var kept []string
	for _, changedPath := range changed {
		isToolOutput := slices.ContainsFunc(row.Files.ToolPaths, func(tool string) bool {
			return strings.HasPrefix(changedPath, tool+"/") || strings.HasPrefix(changedPath, path.Join(buildRoot, tool)+"/")
		})
		if isToolOutput || rules.IsInert(changedPath) {
			continue
		}
		kept = append(kept, changedPath)
	}
	return kept
}

// wholeScope returns the Whole Scope with its reason.
func wholeScope(reason string) Scope {
	return Scope{Whole: true, Fallback: reason}
}
