// module.go declares Module, the descriptor type that carries each CLI's own variance,
// and the message builders that read it.

package cliwire

import (
	"fmt"
	"os"
)

// Module carries the variance of one standalone-capable CLI.
// Its name and the noun phrases distinguish its refusal messages from those of the other CLIs.
// This package declares no Module value: each one belongs in its CLI's own package.
type Module struct {
	// Name is the CLI's own name, used as the "<name>: " prefix on every error this package returns.
	Name string

	// StateArtifacts is the nested-geometry refusal's noun phrase for what standalone keeps in the state directory,
	// outside the target.
	StateArtifacts string

	// TargetRole is the nested-geometry refusal's noun phrase for what the target is to this CLI.
	TargetRole string

	// TargetRecourse opens the reverse-nesting refusal's clause
	// that tells the operator how to move the target clear of the state directory.
	TargetRecourse string

	// HubTargetSubject is the hub --target-dir refusal's subject clause for what is already the target in hub mode.
	HubTargetSubject string
}

// RefuseTargetDirInHubMode returns nil when flag is empty, and otherwise the hub-mode refusal of --target-dir.
//
// It refuses on the flag alone, so it can run before any config is loaded.
// Hub mode's target is fixed by the worktree itself, so the flag cannot choose one.
func (m Module) RefuseTargetDirInHubMode(flag string) error {
	if flag == "" {
		return nil
	}
	return fmt.Errorf("%s: --target-dir is not honoured in hub mode: %s, and honouring any other value would strand its artifacts outside fabric's positive-only commit pathspec", m.Name, m.HubTargetSubject)
}

// RefuseUnreadableStencilsDir returns nil when stencilsDir is empty, which means no override was told,
// or when the already-resolved override exists as a directory, and otherwise the refusal of it.
// A refusal is free only before a substrate is booted.
func (m Module) RefuseUnreadableStencilsDir(stencilsDir string) error {
	if stencilsDir == "" {
		return nil
	}
	info, err := os.Stat(stencilsDir)
	if err != nil {
		return fmt.Errorf("%s: --stencils-dir %s cannot be read: %w -- a curated stencil set that is not there is not an empty one: every prompt render reads from it, and unchecked the failure surfaces only after the run lock is taken and substrate is booted", m.Name, stencilsDir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s: --stencils-dir %s is not a directory -- the stencils directory is a curated stencil set read at call time", m.Name, stencilsDir)
	}
	return nil
}

// refuseNestedStandaloneGeometry returns nil when the standalone target and the derived state directory are disjoint,
// and otherwise the refusal of them, which names m.Name so an operator reading a live error knows which CLI refused.
// Nesting is refused in both directions,
// since standalone mode keeps its m.StateArtifacts in a state directory outside the repository being driven.
// A refusal is free only before a substrate is booted.
func (m Module) refuseNestedStandaloneGeometry(target, stateDir string) error {
	target, stateDir = NormalizeForContainment(target), NormalizeForContainment(stateDir)
	if pathContains(target, stateDir) {
		return fmt.Errorf("%s: the derived state directory %s lies inside the standalone target %s: standalone mode keeps its %s strictly outside %s, so the two must be disjoint. The state home is nested under the target -- a repository rooted at your home directory is the usual cause. Point XDG_STATE_HOME (LOCALAPPDATA on Windows) at a directory outside %s and re-run", m.Name, stateDir, target, m.StateArtifacts, m.TargetRole, target)
	}
	if pathContains(stateDir, target) {
		return fmt.Errorf("%s: the standalone target %s lies inside the derived state directory %s: standalone mode keeps its %s strictly outside %s, so the two must be disjoint. %s outside the state home, or point XDG_STATE_HOME (LOCALAPPDATA on Windows) elsewhere, and re-run", m.Name, target, stateDir, m.StateArtifacts, m.TargetRole, m.TargetRecourse)
	}
	return nil
}
