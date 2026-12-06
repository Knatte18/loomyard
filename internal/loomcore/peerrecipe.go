// peerrecipe.go decides which recipe a peer's run follows and where its status stands among that recipe's rows.

package loomcore

import "slices"

// PeerRecipeFacts is what is known of a peer's board entry and of its worktree's seed.
// It also carries the recipe names the choice falls back on.
type PeerRecipeFacts struct {
	// DefaultRecipe is the recipe a run follows when nothing names another.
	DefaultRecipe string
	// ProjectRecipe is the recipe of a project entry's own run.
	ProjectRecipe string
	// TaskRecipe is the recipe the board entry names, after the board's default fills an entry that names none.
	TaskRecipe string
	// ProjectEntry is true when the board entry is a project.
	ProjectEntry bool
	// SeedFound is true when the peer's worktree is on this machine and holds a self-run seed.
	SeedFound bool
	// SeedRecipe is the recipe that seed records.
	SeedRecipe string
}

// PeerRecipe returns the name of the recipe a peer's run follows, f.DefaultRecipe for an empty name.
// A seed in the peer's worktree wins, even over a project entry.
// Without one, a project entry follows f.ProjectRecipe and any other entry follows the recipe the board names.
func PeerRecipe(f PeerRecipeFacts) string {
	recipe := f.TaskRecipe
	if f.ProjectEntry {
		recipe = f.ProjectRecipe
	}
	if f.SeedFound {
		recipe = f.SeedRecipe
	}
	if recipe == "" {
		return f.DefaultRecipe
	}
	return recipe
}

// ProducerRow returns the 1-based position of producer among rows.
// It returns 0 when producer is no run status's producer, or when it names no row.
func ProducerRow(producer string, isRunStatus bool, rows []string) int {
	if !isRunStatus {
		return 0
	}
	if index := slices.Index(rows, producer); index >= 0 {
		return index + 1
	}
	return 0
}
