// repo.go is planglyph's one call site for quarry.Open and every quarry.Repo query method (TOC, Glyphs, Resolve, EncloseAt, Expand) — the package's entry points into quarry.Repo — and aliases the finding types planindex declares.
//
// Beside openRepo and resolveTargets, this file exports five query wrappers — TOC, Glyphs, Resolve, EncloseAt and Expand — each taking worktreeRoot plus that verb's own argument, opening the repository and delegating to the matching quarry.Repo method unchanged.
// internal/quarrycli calls these rather than importing the facade directly, per the package-ownership-seam Shared Decision.

package planglyph

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// ErrQuarryUnavailable is planindex's error of the same name: quarry failing to answer at all, distinct from any per-target verdict, matched with errors.Is under either name.
var ErrQuarryUnavailable = planindex.ErrQuarryUnavailable

// Severity is planindex's closed vocabulary a Finding's own Severity is drawn from.
type Severity = planindex.Severity

const (
	// SeverityBlocking marks a finding that fails the gate it is reported against.
	SeverityBlocking = planindex.SeverityBlocking
	// SeverityInformational marks a finding surfaced for visibility that never fails a gate.
	SeverityInformational = planindex.SeverityInformational
)

// Finding is planindex's finding type, which every gate of this package reports.
type Finding = planindex.Finding

// fromValidationError converts v into a Finding stamped SeverityBlocking — the severity every
// planparser check reports today, per the plan's blocking-policy Shared Decision.
func fromValidationError(v planparser.ValidationError) Finding {
	return Finding{Check: v.Check, Card: v.Card, Detail: v.Detail, Severity: SeverityBlocking, Ref: v.Ref}
}

// openRepo opens a quarry.Repo rooted at worktreeRoot, wrapping any error with ErrQuarryUnavailable
// so a caller distinguishes an infrastructure failure with errors.Is rather than by string
// matching.
// The Repo runs its git through the checked git exec core.
func openRepo(worktreeRoot string) (*quarry.Repo, error) {
	repo, _, err := openRepoWithGit(worktreeRoot)
	return repo, err
}

// openRepoWithGit is openRepo for a query that runs git.
// It also returns the runner of that git, whose failure the caller reads after the query.
// It is this package's one call to quarry.Open.
func openRepoWithGit(worktreeRoot string) (*quarry.Repo, *quarryGit, error) {
	git := &quarryGit{}
	repo, err := quarry.Open(worktreeRoot, quarry.WithGitRunner(git.run))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: open %q: %v", ErrQuarryUnavailable, worktreeRoot, err)
	}
	return repo, git, nil
}

// quarryGit runs one repository's git calls for quarry through the checked git exec core.
// That git takes lym's own hooks and config overrides.
// It runs frozen against a tented program that can write what git reads in the repository.
type quarryGit struct {
	// failure is the first error of a call that is not git's own rejection of it.
	// A git that a signal ended rejected nothing.
	// Quarry drops such an error, or reports it as a verdict of its own.
	failure error
}

// run runs git with args in root.
func (g *quarryGit) run(root string, args ...string) ([]byte, error) {
	out, err := gitexec.Run(args, root)
	var rejected *gitexec.GitError
	// A signal reads as a negative exit code, or as 128 plus its number under tenter's freeze verb.
	// git's own failures exit 128 at most, bar a usage error, which no call of quarry's makes.
	if err != nil && g.failure == nil && (!errors.As(err, &rejected) || rejected.ExitCode < 0 || rejected.ExitCode > 128) {
		g.failure = err
	}
	return []byte(out), err
}

// resolveTargets resolves every entry of targets against repo, positionally, wrapping any error
// with ErrQuarryUnavailable for the same reason openRepo does.
// It is this package's one call to (*quarry.Repo).Resolve, which is exactly why the coverage guard lives here and nowhere else: every consumer of a batched Resolve answer either iterates the RESULTS slice or looks results up by key with a silent skip on a miss, so an answer covering fewer targets than asked would silently exempt the uncovered targets from the whole resolve-backed pass and the plan would read cleaner than it is.
// The package already guards its two other batched quarry boundaries against the same positional-contract breach (quarry.Name's length guard in CanonicalizeHandles, the per-key guard in doneCheckVerdicts, R5-6);
// this closes the last one (crucible round fable-high-r10, F2).
func resolveTargets(repo *quarry.Repo, targets []string) ([]quarry.ResolveResult, error) {
	results, err := repo.Resolve(targets)
	if err != nil {
		return nil, fmt.Errorf("%w: resolve: %v", ErrQuarryUnavailable, err)
	}
	if err := ensureResolveCoverage(targets, results); err != nil {
		return nil, err
	}
	return results, nil
}

// ensureResolveCoverage reports the ErrQuarryUnavailable-wrapped infrastructure error resolveTargets
// returns when a batched Resolve answer does not carry exactly one result per target — quarry's own
// positional contract not holding at a boundary this package cannot see inside. It is split out of
// resolveTargets so the guard is reachable from a unit test: a real quarry.Repo always satisfies
// the contract, so no test through one can produce the breach.
func ensureResolveCoverage(targets []string, results []quarry.ResolveResult) error {
	if len(results) != len(targets) {
		return fmt.Errorf("%w: resolve returned %d result(s) for %d target(s)", ErrQuarryUnavailable, len(results), len(targets))
	}
	return nil
}

// TOC opens a quarry.Repo rooted at worktreeRoot and answers a table-of-contents query for target
// under the zero quarry.TOCOptions — the same default the lym quarry toc verb reports. It returns
// quarry's own answer and error unchanged, so a caller distinguishes an infrastructure failure
// from a negative query answer with errors.Is(err, ErrQuarryUnavailable) exactly as openRepo's
// other callers do.
func TOC(worktreeRoot, target string) (quarry.DirAnswer, error) {
	repo, err := openRepo(worktreeRoot)
	if err != nil {
		return quarry.DirAnswer{}, err
	}
	return repo.TOC(target, quarry.TOCOptions{})
}

// Glyphs opens a quarry.Repo rooted at worktreeRoot and answers a glyphs query for target under
// quarry.GlyphsOptions, the frozen preset (*quarry.Repo).Glyphs already queries under. It returns
// quarry's own answer and error unchanged.
func Glyphs(worktreeRoot, target string) (quarry.GlyphsAnswer, error) {
	repo, err := openRepo(worktreeRoot)
	if err != nil {
		return quarry.GlyphsAnswer{}, err
	}
	return repo.Glyphs(target)
}

// siblingMembers returns the members declared beside g's member, each spelled as a glyph's member half, sorted.
// They are the members of g's owner type, or the unit's members with no owner when g has none.
// An owner that is no type lists none, and so does a unit whose alphabet does not spell it as a path.
// A Go external test unit has no directory of its own, so it lists from its package's directory.
// A failed query is wrapped in ErrQuarryUnavailable.
func siblingMembers(repo *quarry.Repo, g glyph.Glyph) ([]string, error) {
	var symbols []quarry.Symbol
	if n := len(g.Owner); n > 0 {
		owner := glyph.Glyph{Lang: g.Lang, Unit: g.Unit, Owner: g.Owner[:n-1], Name: g.Owner[n-1]}
		answer, err := repo.Expand(owner.String())
		var notType *quarry.NotATypeError
		if errors.As(err, &notType) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%w: expand %s: %v", ErrQuarryUnavailable, owner, err)
		}
		symbols = answer.Members
	} else {
		path, ok := glyph.Glyph{Lang: g.Lang, Unit: g.Unit}.UnitPath()
		if !ok {
			return nil, nil
		}
		answer, err := repo.Glyphs(path)
		// The path is tried as spelled first, so a real directory named with the _test suffix still lists.
		if dir := planparser.GoPackageDir(path); err != nil && g.Lang == glyph.Go && dir != path {
			path = dir
			answer, err = repo.Glyphs(path)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: glyphs %s: %v", ErrQuarryUnavailable, path, err)
		}
		symbols = answer.Symbols
	}
	var names []string
	for _, s := range symbols {
		if s.Glyph.Unit != g.Unit || !slices.Equal(s.Glyph.Owner, g.Owner) || s.Glyph.Name == "" {
			continue
		}
		_, member, _ := strings.Cut(s.ID, "#")
		names = append(names, member)
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// Resolve opens a quarry.Repo rooted at worktreeRoot and resolves every entry of targets,
// positionally, via resolveTargets. It returns quarry's own result slice and error unchanged.
func Resolve(worktreeRoot string, targets []string) ([]quarry.ResolveResult, error) {
	repo, err := openRepo(worktreeRoot)
	if err != nil {
		return nil, err
	}
	return resolveTargets(repo, targets)
}

// EncloseAt opens a quarry.Repo rooted at worktreeRoot and maps each of targets, spelled path:line, to the innermost members enclosing it, positionally.
// A non-empty rev answers against the files committed at rev, and an empty rev against the working tree.
// It returns quarry's own result slice unchanged; a failed call, or an answer that does not carry exactly one result per target, is wrapped in ErrQuarryUnavailable.
// A git call that failed other than by git rejecting it returns its error as itself, outside ErrQuarryUnavailable.
// It is this package's one call to (*quarry.Repo).EncloseAt.
func EncloseAt(worktreeRoot, rev string, targets []string) ([]quarry.EncloseResult, error) {
	repo, git, err := openRepoWithGit(worktreeRoot)
	if err != nil {
		return nil, err
	}
	results, err := repo.EncloseAt(rev, targets)
	if git.failure != nil {
		return nil, fmt.Errorf("planglyph: enclose at %q: %w", rev, git.failure)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: enclose at %q: %v", ErrQuarryUnavailable, rev, err)
	}
	if len(results) != len(targets) {
		return nil, fmt.Errorf("%w: enclose returned %d result(s) for %d target(s)", ErrQuarryUnavailable, len(results), len(targets))
	}
	return results, nil
}

// Expand opens a quarry.Repo rooted at worktreeRoot and answers an expand query for target. It
// returns quarry's own answer and error unchanged.
func Expand(worktreeRoot, target string) (quarry.ExpandAnswer, error) {
	repo, err := openRepo(worktreeRoot)
	if err != nil {
		return quarry.ExpandAnswer{}, err
	}
	return repo.Expand(target)
}
