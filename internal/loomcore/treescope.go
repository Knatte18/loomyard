// treescope.go decides how darn's verify sites run over a task diff that a tree map may scope.

package loomcore

import "strings"

// TreeScope is how a verify site runs over a task diff under a tree map.
type TreeScope int

const (
	// TreeScopeOff runs the gate key's own scope, since the diff is not wholly under the trees.
	TreeScopeOff TreeScope = iota
	// TreeScopeNothing runs nothing, since the diff is wholly under trees that give it no target.
	TreeScopeNothing
	// TreeScopeTargets runs the gate key's call over the touched trees' targets.
	TreeScopeTargets
)

// ClassifyTreeScope returns how a verify site runs over a diff.
// scoped reports whether every path of the diff lies under some tree, and targets are the touched trees' targets.
func ClassifyTreeScope(scoped bool, targets []string) TreeScope {
	switch {
	case !scoped:
		return TreeScopeOff
	case len(targets) == 0:
		return TreeScopeNothing
	}
	return TreeScopeTargets
}

// TreeScopedCommand returns the command a tree-scoped site runs: keyCall, the call of its gate key, followed by targets.
func TreeScopedCommand(keyCall string, targets []string) string {
	return keyCall + " " + strings.Join(targets, " ")
}
