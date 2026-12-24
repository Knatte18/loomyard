// mutation.go declares the recorder that accumulates the mutations of one verb call.

package fabricengine

import (
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
)

// Mutations accumulates the Mutation entries a single verb call performs, in the order they were recorded.
// The mutating methods are nil-safe.
// Each appended entry is also written to the durable trace sink,
// so a killed process's trace keeps every mutation up to the last completed one.
type Mutations struct {
	// hubRoot is the path Append converts a target against; empty means no conversion.
	hubRoot string
	entries []fabriclayout.Mutation
	// replayLosses holds the local Bolt changes the verb's replays lost or refused, in the order the replays ran.
	replayLosses []ReplayLoss
	// lossesTaken counts the replay losses TakeReplayLosses has handed out.
	lossesTaken int
}

// ReplayLoss is one local Bolt change a records replay did not apply.
// Refused is false for a local value lost to origin's, and true for a change a replayer's own checks refused.
type ReplayLoss struct {
	Refused bool
	Finding fabriclayout.ReplayFinding
}

// recordReplayLosses appends the lost and then the refused changes of outcome.
// A nil receiver records nothing.
func (m *Mutations) recordReplayLosses(outcome ReplayOutcome) {
	if m == nil {
		return
	}
	for _, lost := range outcome.Lost {
		m.replayLosses = append(m.replayLosses, ReplayLoss{Finding: lost})
	}
	for _, refused := range outcome.Refused {
		m.replayLosses = append(m.replayLosses, ReplayLoss{Refused: true, Finding: refused})
	}
}

// TakeReplayLosses returns the replay losses recorded since the last take, in order, and marks them taken.
// Each loss is handed out once, however many callers share the recorder.
// A nil receiver returns none.
func (m *Mutations) TakeReplayLosses() []ReplayLoss {
	if m == nil || m.lossesTaken == len(m.replayLosses) {
		return nil
	}
	taken := append([]ReplayLoss(nil), m.replayLosses[m.lossesTaken:]...)
	m.lossesTaken = len(m.replayLosses)
	return taken
}

// NewMutations returns an empty recorder for one verb call.
// hubRoot may be empty, and targets are then recorded as absolute slashed paths.
func NewMutations(hubRoot string) *Mutations {
	return &Mutations{hubRoot: hubRoot}
}

// Append records one entry, converting an absolute target to a hub-relative, filepath.ToSlash'd Target.
// It falls back to the absolute slashed path in three cases:
// filepath.Rel errors, the path escapes the hub root, or the recorder has no hub root.
// A nil receiver records nothing.
func (m *Mutations) Append(kind fabriclayout.Kind, target, detail string) {
	if m == nil {
		return
	}
	recorded := hubRelativeTarget(m.hubRoot, target)
	m.entries = append(m.entries, fabriclayout.Mutation{Kind: kind, Target: recorded, Detail: detail})
	logger.Info("fabric: mutation", "kind", string(kind), "target", recorded, "detail", detail)
}

// hubRelativeTarget returns target relative to hubRoot, with forward slashes.
// It returns target itself, with forward slashes, when hubRoot is empty, target lies outside it,
// or no relative path leads from one to the other.
func hubRelativeTarget(hubRoot, target string) string {
	if hubRoot == "" {
		return filepath.ToSlash(target)
	}
	rel, err := filepath.Rel(hubRoot, target)
	if err != nil {
		return filepath.ToSlash(target)
	}
	rel = filepath.ToSlash(rel)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return filepath.ToSlash(target)
	}
	return rel
}

// refDetail builds the Detail of a branch_created or branch_pushed entry: "side=<side> repo=<repo>",
// plus " remote=<remote>" when remote is non-empty.
func refDetail(side, repo, remote string) string {
	if !filepath.IsAbs(repo) {
		if abs, err := filepath.Abs(repo); err == nil {
			repo = abs
		}
	}
	detail := "side=" + side + " repo=" + filepath.ToSlash(repo)
	if remote != "" {
		detail += " remote=" + remote
	}
	return detail
}

// Extend appends every entry of other to m verbatim, with no path conversion and no logging.
// The recorder that produced them already did both.
// A nil receiver records nothing.
func (m *Mutations) Extend(other fabriclayout.Mutations) {
	if m == nil {
		return
	}
	m.entries = append(m.entries, other.Entries()...)
}

// AppendRef records one entry with Target set to ref verbatim.
// It is the recording path for git-ref kinds.
// A nil receiver records nothing.
func (m *Mutations) AppendRef(kind fabriclayout.Kind, ref, detail string) {
	if m == nil {
		return
	}
	m.entries = append(m.entries, fabriclayout.Mutation{Kind: kind, Target: ref, Detail: detail})
	logger.Info("fabric: mutation", "kind", string(kind), "target", ref, "detail", detail)
}

// Entries returns a copy of the accumulated record, in append order.
// It never returns nil.
func (m Mutations) Entries() []fabriclayout.Mutation {
	out := make([]fabriclayout.Mutation, len(m.entries))
	copy(out, m.entries)
	return out
}

// Snapshot returns the record as a value with its own freshly allocated entries.
// A nil receiver returns the empty record.
func (m *Mutations) Snapshot() fabriclayout.Mutations {
	if m == nil {
		return fabriclayout.Mutations{}
	}
	return fabriclayout.MutationsOf(m.entries)
}

// Len reports the number of entries recorded so far.
func (m Mutations) Len() int {
	return len(m.entries)
}

// createdTokens keeps the proof of each creation one verb call made, keyed by the creation:
// the path of a created worktree or directory, or the name of a created branch.
// A creation with no proof kept has the zero proof, which permits no destruction.
// It is not safe for concurrent use.
type createdTokens struct {
	paths    map[string]createdToken
	branches map[string]createdBranchToken
}

// newCreatedTokens returns a createdTokens with no proof kept.
func newCreatedTokens() *createdTokens {
	return &createdTokens{paths: make(map[string]createdToken), branches: make(map[string]createdBranchToken)}
}

// keepPath keeps tok as the proof of the creation of the worktree or directory at path.
func (s *createdTokens) keepPath(path string, tok createdToken) {
	s.paths[path] = tok
}

// keepBranch keeps tok as the proof of the creation of the branch named branch.
func (s *createdTokens) keepBranch(branch string, tok createdBranchToken) {
	s.branches[branch] = tok
}

// path returns the proof of the creation of the worktree or directory at path, or the zero proof when none is kept.
func (s *createdTokens) path(path string) createdToken {
	return s.paths[path]
}

// branch returns the proof of the creation of the branch named branch, or the zero proof when none is kept.
func (s *createdTokens) branch(branch string) createdBranchToken {
	return s.branches[branch]
}
