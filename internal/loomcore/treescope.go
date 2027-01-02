// treescope.go decides how darn's verify sites run over a task diff that a tree map may scope.

package loomcore

import "strings"

// TreeScope is how a verify site runs over a task diff under a tree map.
type TreeScope int

const (
	// TreeScopeOff runs the gate key's own scope, since the diff is not wholly under the trees.
	TreeScopeOff TreeScope = iota
	// TreeScopeNothing runs nothing, since the diff changes no file.
	TreeScopeNothing
	// TreeScopeGuards runs the guard tests alone, since the diff is wholly under trees that give it no target.
	// Those tests may read the changed files, such as one that checks the links between documents.
	TreeScopeGuards
	// TreeScopeTargets runs the gate key's call over the touched trees' targets.
	TreeScopeTargets
	// TreeScopeTargetsAndGuards runs that call and the guard tests, since a touched tree beside the others has no target.
	TreeScopeTargetsAndGuards
)

// TreeScopeFacts is what a verify site read about a task diff under a tree map.
type TreeScopeFacts struct {
	// ChangedPaths is the number of paths the diff changes.
	ChangedPaths int
	// Scoped means every path of the diff lies under some tree.
	Scoped bool
	// Targets are the touched trees' targets.
	Targets []string
	// Untargeted means some touched tree has no target.
	Untargeted bool
}

// ClassifyTreeScope returns how a verify site runs over the diff that facts describe.
func ClassifyTreeScope(facts TreeScopeFacts) TreeScope {
	switch {
	case !facts.Scoped:
		return TreeScopeOff
	case facts.ChangedPaths == 0:
		return TreeScopeNothing
	case len(facts.Targets) == 0:
		return TreeScopeGuards
	case facts.Untargeted:
		return TreeScopeTargetsAndGuards
	}
	return TreeScopeTargets
}

// TreeScopedCommand returns the command a tree-scoped site runs: keyCall, the call of its gate key, followed by targets.
func TreeScopedCommand(keyCall string, targets []string) string {
	return keyCall + " " + strings.Join(targets, " ")
}
