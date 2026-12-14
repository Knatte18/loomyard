// pairbranch.go holds the names a pair's code branch may carry and the flow that reads which one a pair stands on.

package fabriccore

import (
	"fmt"
	"slices"
	"strings"
)

// PairBranchNames returns the code branch names a pair of slug may stand on under the branch prefix.
// The names are the prefixed name, then the bare slug, which a pair made before the prefix was set carries.
// An empty prefix gives the one name.
func PairBranchNames(prefix, slug string) []string {
	if prefix == "" {
		return []string{slug}
	}
	return []string{prefix + slug, slug}
}

// SlugOfBranch returns the slug a code branch names under the branch prefix.
// A branch carrying the prefix has it trimmed.
// Any other branch has everything through its last "/" trimmed, since a slug holds no "/",
// so a branch another machine made under its own prefix names the same slug there as here.
// A branch with neither, such as one a pair made before the prefix was set carries, is returned unchanged.
func SlugOfBranch(prefix, branch string) string {
	if strings.HasPrefix(branch, prefix) {
		return strings.TrimPrefix(branch, prefix)
	}
	return branch[strings.LastIndex(branch, "/")+1:]
}

// TaskBranchSlugs returns the slugs starting with slugPrefix that branches name under the branch prefix.
// The result is sorted, has no duplicates and is never nil.
func TaskBranchSlugs(prefix, slugPrefix string, branches []string) []string {
	slugs := []string{}
	for _, branch := range branches {
		if slug := SlugOfBranch(prefix, branch); strings.HasPrefix(slug, slugPrefix) {
			slugs = append(slugs, slug)
		}
	}
	slices.Sort(slugs)
	return slices.Compact(slugs)
}

// PairBranchMode says which places a read of a pair's task branch looks in.
type PairBranchMode string

const (
	// PairBranchLocal reads local worktrees and branches only.
	PairBranchLocal PairBranchMode = "local"
	// PairBranchOrOrigin reads locally, then origin when nothing local names the pair.
	PairBranchOrOrigin PairBranchMode = "or_origin"
	// PairBranchTaskOnOrigin reads which task branch origin holds for the pair.
	PairBranchTaskOnOrigin PairBranchMode = "task_on_origin"
	// PairBranchOriginOnly reads which pair origin holds, by its task branch or its records branch.
	PairBranchOriginOnly PairBranchMode = "origin_only"
	// PairBranchOwn reads which of the slug's own pair names exist as local code branches, and no worktree's HEAD.
	PairBranchOwn PairBranchMode = "own"
)

// The parts of a snapshot that a read of a pair's task branch asks for.
const (
	// FieldPairTaskWorktree is the task worktree's branch and whether its records branch exists.
	FieldPairTaskWorktree Field = "pair_task_worktree"
	// FieldPairRecordsWorktree is the records worktree's code branch and whether that branch exists locally.
	FieldPairRecordsWorktree Field = "pair_records_worktree"
	// FieldPairLocalBranches is the first of the pair's names with a local task or records branch.
	FieldPairLocalBranches Field = "pair_local_branches"
	// FieldPairOriginTask is the first of the pair's names whose task branch origin holds.
	FieldPairOriginTask Field = "pair_origin_task"
	// FieldPairOriginRecords is the first of the pair's names whose records branch the records origin holds.
	FieldPairOriginRecords Field = "pair_origin_records"
	// FieldPairOtherPrefix is the origin branches another prefix names for the slug.
	FieldPairOtherPrefix Field = "pair_other_prefix"
	// FieldPairOwnNames is the pair's names whose local code branch exists.
	FieldPairOwnNames Field = "pair_own_names"
)

// PairBranchFacts is what is read for finding the task branch of one pair.
// A branch or name left empty after its field was read means that place names none.
type PairBranchFacts struct {
	Mode   PairBranchMode
	Prefix string
	Slug   string
	// Read holds the fields read so far.
	Read map[Field]bool
	// TaskWorktreeBranch is the branch checked out in the task worktree.
	TaskWorktreeBranch string
	// TaskWorktreeHasRecords is whether that branch has a records branch, read only for a branch that is no pair name.
	TaskWorktreeHasRecords bool
	// RecordsWorktreeCodeBranch is the code branch paired with the records worktree's branch.
	RecordsWorktreeCodeBranch       string
	RecordsWorktreeCodeBranchExists bool
	LocalName                       string
	OriginTaskName                  string
	OriginRecordsName               string
	// CodeHasOrigin and RecordsHasOrigin are whether each repository has an origin remote.
	// Only the read of the other prefixes fills them, so false may mean it never asked.
	CodeHasOrigin    bool
	RecordsHasOrigin bool
	// OtherPrefix maps each origin branch ending in "/" and the slug to whether the records origin holds its records branch.
	OtherPrefix map[string]bool
	// OwnNames holds the pair's names (PairBranchNames) whose local code branch exists, in that order.
	OwnNames []string
}

// PairBranchRule is the flow that finds which code branch a pair stands on.
// It asks one field at a time, the local places before origin, and stops at the first that names the pair.
// It lists no action.
func PairBranchRule(snapshot Snapshot) Answer {
	facts := snapshot.PairBranch
	// The own mode answers before the verdict below, which would take a worktree's branch.
	if facts.Mode == PairBranchOwn {
		if facts.Read[FieldPairOwnNames] {
			return Answer{}
		}
		return Answer{Phase: PhasePreLock, Read: []Field{FieldPairOwnNames}}
	}
	if _, found, ambiguous := PairBranchVerdict(snapshot); found || len(ambiguous) > 0 {
		return Answer{}
	}

	local := []Field{FieldPairTaskWorktree, FieldPairRecordsWorktree, FieldPairLocalBranches}
	var fields []Field
	switch facts.Mode {
	case PairBranchLocal:
		fields = local
	case PairBranchOrOrigin:
		fields = append(local, FieldPairOriginTask, FieldPairOriginRecords, FieldPairOtherPrefix)
	case PairBranchTaskOnOrigin:
		fields = []Field{FieldPairOriginTask, FieldPairOtherPrefix}
	case PairBranchOriginOnly:
		fields = []Field{FieldPairOriginTask, FieldPairOriginRecords, FieldPairOtherPrefix}
	}
	for _, field := range fields {
		if facts.Read[field] {
			continue
		}
		phase := PhaseOrigin
		if slices.Contains(local, field) {
			phase = PhasePreLock
		}
		return Answer{Phase: phase, Read: []Field{field}}
	}
	return Answer{}
}

// OwnBranchVerdict returns the pair's own code branch once the local pair names are read:
// the one name that exists, or a refusal when none or several do.
// Exactly one of branch and refusal is empty.
func OwnBranchVerdict(snapshot Snapshot) (branch string, refusal string) {
	facts := snapshot.PairBranch
	const wayForward = "way forward: run the operation from a host shell"
	switch len(facts.OwnNames) {
	case 0:
		return "", fmt.Sprintf("the pair %q has no local branch; %s", facts.Slug, wayForward)
	case 1:
		return facts.OwnNames[0], ""
	}
	return "", fmt.Sprintf("the pair %q has the local branches %s, and which one is the pair's cannot be told; %s",
		facts.Slug, strings.Join(facts.OwnNames, " and "), wayForward)
}

// PairBranchVerdict returns the pair's task branch as far as the fields read so far name it, and whether one did.
// When none did, branch is the name under the current prefix.
// ambiguous holds the candidates, sorted, when more than one branch under another prefix matches; found is then false.
// A task worktree's branch counts when it is one of the pair's names or has a records branch,
// and a records worktree's code branch when it is a pair name or exists locally,
// so a pair checked out onto an unrelated branch is not taken for that branch.
// A branch under another prefix counts only when the records origin holds its records branch.
func PairBranchVerdict(snapshot Snapshot) (branch string, found bool, ambiguous []string) {
	facts := snapshot.PairBranch
	names := PairBranchNames(facts.Prefix, facts.Slug)

	if task := facts.TaskWorktreeBranch; task != "" && (slices.Contains(names, task) || facts.TaskWorktreeHasRecords) {
		return task, true, nil
	}
	if code := facts.RecordsWorktreeCodeBranch; code != "" && (facts.RecordsWorktreeCodeBranchExists || slices.Contains(names, code)) {
		return code, true, nil
	}
	for _, name := range []string{facts.LocalName, facts.OriginTaskName, facts.OriginRecordsName} {
		if name != "" {
			return name, true, nil
		}
	}

	var matches []string
	for candidate, recordsHeld := range facts.OtherPrefix {
		// The records branch keeps an unrelated branch that merely ends in the slug from being taken.
		if recordsHeld {
			matches = append(matches, candidate)
		}
	}
	slices.Sort(matches)
	switch len(matches) {
	case 0:
		return names[0], false, nil
	case 1:
		return matches[0], true, nil
	}
	return names[0], false, matches
}
