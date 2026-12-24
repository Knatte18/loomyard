// prune.go holds the rules of pruning stale pairs.
// They pick the candidates and judge which records worktrees may be removed.
// They also report the hub directories fabric does not own.

package fabriccore

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// FieldPrune is what a prune reads of the hub.
const FieldPrune Field = "prune"

// PruneFacts is what is read for pruning stale pairs.
type PruneFacts struct {
	Apply bool
	Force bool
	// HubPath is the hub directory.
	HubPath string
	// Worktrees are the code repository's worktrees, in listing order.
	Worktrees []PruneWorktree
	// HubDirs are the names of the directories directly in the hub, in listing order.
	HubDirs []string
	// Candidates holds what is read and done of each candidate, by slug.
	Candidates map[string]PruneCandidate
	// PairSlugs maps each hub directory name that may name a pair to the records worktree path of that pair.
	PairSlugs map[string]string
}

// PruneWorktree is one listed code worktree.
type PruneWorktree struct {
	Path string
	// Missing reports that the worktree's directory is not there.
	Missing bool
}

// PruneCandidate is what is read and done of one stale or orphaned pair.
type PruneCandidate struct {
	RecordsPath string
	// Exists reports that something is at the records worktree path.
	Exists bool
	// RecordsRoot is the records repository, and RootError why it could not be resolved.
	RecordsRoot string
	RootError   string
	// Registered reports that the records repository registers the path as a linked worktree.
	Registered bool
	// Dirty reports uncommitted changes to tracked files;
	// it is read only without force.
	Dirty bool
	// DirtyErr is why the read of Dirty failed, empty when it succeeded.
	DirtyErr string
}

// pruneStale is one candidate as the listings show it.
type pruneStale struct {
	slug     string
	codePath string
	reason   string
}

// pruneStalePairs returns the candidates, each slug once.
// The code worktrees whose directory is missing come first.
// The records worktree directories with no code sibling follow.
func pruneStalePairs(facts PruneFacts) []pruneStale {
	var stale []pruneStale
	seen := map[string]bool{}
	for _, worktree := range facts.Worktrees {
		slug := filepath.Base(worktree.Path)
		seen[slug] = true
		if worktree.Missing {
			stale = append(stale, pruneStale{slug: slug, codePath: worktree.Path, reason: "warp worktree directory missing"})
		}
	}
	for _, name := range facts.HubDirs {
		slug, ok := fabriclayout.WeftWarpSlug(name)
		if !ok || seen[slug] {
			continue
		}
		stale = append(stale, pruneStale{slug: slug, codePath: filepath.Join(facts.HubPath, slug), reason: "weft worktree has no warp sibling"})
	}
	return stale
}

// PruneCandidateSlugs returns the slugs whose records worktree a prune reads, in the order its entries list them.
func PruneCandidateSlugs(facts PruneFacts) []string {
	var slugs []string
	for _, stale := range pruneStalePairs(facts) {
		slugs = append(slugs, stale.slug)
	}
	return slugs
}

// PruneEntries returns the entry of each stale pair, then one for each hub directory that blocks a pair slug.
// A records worktree path that is there and is not a registered linked worktree is unowned, force included.
// One with uncommitted tracked changes, or whose changes could not be read, is protected unless force is set.
// A pair's entry is removed when its records worktree's removal succeeded, and carries the error of a step that failed.
// A directory named as a pair slug that no worktree registration covers is unowned.
// The result is never nil.
func PruneEntries(snapshot Snapshot) []fabriclayout.PruneEntry {
	facts := snapshot.Prune
	slugs, groups := pruneGroups(facts)
	ran, _ := groupOutcomes(snapshot.Outcomes, groups)
	outcomes := map[string][]Outcome{}
	for i, run := range ran {
		outcomes[slugs[i]] = run
	}

	entries := []fabriclayout.PruneEntry{}
	for _, stale := range pruneStalePairs(facts) {
		candidate := facts.Candidates[stale.slug]
		entry := fabriclayout.PruneEntry{
			CodeWorktree:    filepath.ToSlash(stale.codePath),
			RecordsWorktree: filepath.ToSlash(candidate.RecordsPath),
			Reason:          stale.reason,
		}
		judgePruneCandidate(&entry, candidate, facts.Force, outcomes[stale.slug])
		entries = append(entries, entry)
	}

	live := map[string]bool{}
	for _, worktree := range facts.Worktrees {
		if !worktree.Missing {
			live[filepath.Base(worktree.Path)] = true
		}
	}
	for _, name := range facts.HubDirs {
		recordsPath, namesPair := facts.PairSlugs[name]
		// No pair slug starts with a dot,
		// and a hidden hub directory is tooling's, not a pair's.
		if !namesPair || live[name] || strings.HasPrefix(name, ".") {
			continue
		}
		path := filepath.Join(facts.HubPath, name)
		entries = append(entries, fabriclayout.PruneEntry{
			CodeWorktree:    filepath.ToSlash(path),
			RecordsWorktree: filepath.ToSlash(recordsPath),
			Reason:          "directory at a pair's task worktree path is not a worktree",
			Unowned:         true,
			Error: fmt.Sprintf(
				"%q is not a worktree of this hub's repository, so fabric will not remove it, and it blocks a new pair of %q: save anything worth keeping from it, then delete it",
				path, name),
		})
	}
	return entries
}

// judgePruneCandidate fills the verdict on a candidate and, from outcomes, what its removal did.
// Ownership asks whether fabric may delete the path at all, so no flag lifts it.
// The candidates are picked by directory name alone,
// and an operator's directory or clone can carry such a name.
// Protection asks whether there is work to lose, so force lifts it,
// and its text replaces the ownership one.
// A failed read of the changes may hide such work, so it protects an owned candidate too.
func judgePruneCandidate(entry *fabriclayout.PruneEntry, candidate PruneCandidate, force bool, outcomes []Outcome) {
	switch {
	case !candidate.Exists:
	case candidate.RootError != "":
		entry.Unowned = true
		entry.Error = fmt.Sprintf("cannot resolve this hub's weft repo to confirm %q is one of its worktrees (%s); refusing to remove it",
			candidate.RecordsPath, candidate.RootError)
	case !candidate.Registered:
		entry.Unowned = true
		entry.Error = fmt.Sprintf(
			"%q is not a linked worktree of this hub's weft repo at %s; its name merely ends in the weft suffix, so fabric will not remove it — delete it yourself if it really is debris",
			candidate.RecordsPath, candidate.RecordsRoot)
	}
	switch {
	case force:
	case candidate.Dirty:
		entry.Protected = true
		entry.Error = "weft worktree has uncommitted changes; commit them or re-run with --force to discard them"
	case candidate.DirtyErr != "" && !entry.Unowned:
		entry.Protected = true
		entry.Error = fmt.Sprintf("cannot read whether the weft worktree has uncommitted changes (%s); fix what stops git reading it, or re-run with --force to discard any",
			candidate.DirtyErr)
	}
	for _, outcome := range outcomes {
		switch {
		case outcome.Class != OutcomeDone:
			entry.Error = outcome.Detail
		case outcome.Action.Kind == ActionWorktreeRemove:
			entry.Removed = true
		}
	}
}

// pruneGroups returns the slug and the steps of each stale pair a prune clears, in entry order:
// neither protected nor unowned, and only under apply.
// A pair whose records worktree is there has it removed, with removal of the directory itself as the fallback.
// Then both repositories' stale registrations are pruned, the code one's recorded as the pair's task worktree removal.
func pruneGroups(facts PruneFacts) (slugs []string, groups [][]Action) {
	if !facts.Apply {
		return nil, nil
	}
	for _, stale := range pruneStalePairs(facts) {
		candidate := facts.Candidates[stale.slug]
		var entry fabriclayout.PruneEntry
		judgePruneCandidate(&entry, candidate, facts.Force, nil)
		if entry.Protected || entry.Unowned {
			continue
		}
		var group []Action
		if candidate.Exists {
			group = append(group, Action{
				Kind: ActionWorktreeRemove, Store: StoreRecords, Path: candidate.RecordsPath,
				Owner: OwnedRegistered, Dirt: DirtyTracked, Force: true, Fallback: true,
			})
		}
		group = append(group,
			Action{Kind: ActionWorktreePrune, Store: StoreRecords},
			Action{Kind: ActionWorktreePrune, Store: StoreCode, Path: filepath.Join(facts.HubPath, stale.slug)},
		)
		slugs, groups = append(slugs, stale.slug), append(groups, group)
	}
	return slugs, groups
}

// Prune answers the next step of a prune.
// Under apply it clears each stale pair that is neither protected nor unowned, one pair at a time.
// A pair whose step fails keeps the rest of its steps,
// and the prune goes on to the next pair.
// A pair with no records worktree is cleared too, since its stale registrations are still to be pruned.
func Prune(snapshot Snapshot) Answer {
	if !slices.Contains(snapshot.Phases, PhasePreLock) {
		return Answer{Phase: PhasePreLock, Read: []Field{FieldPrune}}
	}
	_, groups := pruneGroups(snapshot.Prune)
	if _, next := groupOutcomes(snapshot.Outcomes, groups); next < len(groups) {
		return Answer{Actions: groups[next]}
	}
	return Answer{}
}
