// repo.go is planglyph's one call site for quarry.Open and the quarry.Repo query methods.
// It also aliases the finding types planindex declares.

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

// ErrQuarryUnavailable is planindex's error of the same name:
// quarry failing to answer at all, distinct from any per-target verdict,
// matched with errors.Is under either name.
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

// fromValidationError returns v as a Finding with SeverityBlocking.
func fromValidationError(v planparser.ValidationError) Finding {
	return Finding{Check: v.Check, Card: v.Card, Detail: v.Detail, Severity: SeverityBlocking, Ref: v.Ref}
}

// openRepo returns a quarry.Repo rooted at worktreeRoot.
// An error is wrapped in ErrQuarryUnavailable.
func openRepo(worktreeRoot string) (*quarry.Repo, error) {
	repo, _, err := openRepoWithGit(worktreeRoot)
	return repo, err
}

// openRepoWithGit returns a quarry.Repo rooted at worktreeRoot, for a query that runs git.
// It also returns the runner of that git, whose failure the caller reads after the query.
// An error is wrapped in ErrQuarryUnavailable.
func openRepoWithGit(worktreeRoot string) (*quarry.Repo, *quarryGit, error) {
	git := &quarryGit{}
	repo, err := quarry.Open(worktreeRoot, quarry.WithGitRunner(git.run))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: open %q: %v", ErrQuarryUnavailable, worktreeRoot, err)
	}
	return repo, git, nil
}

// quarryGit is the git runner of one quarry repository.
// Its git takes lym's own hooks and config overrides.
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
	// A signal reads as a negative exit code.
	if err != nil && g.failure == nil && (!errors.As(err, &rejected) || rejected.ExitCode < 0) {
		g.failure = err
	}
	return []byte(out), err
}

// resolveTargets resolves every entry of targets against repo and returns one result per target, in order.
// An error is wrapped in ErrQuarryUnavailable.
func resolveTargets(repo *quarry.Repo, targets []string) ([]quarry.ResolveResult, error) {
	results, err := repo.Resolve(targets)
	if err != nil {
		return nil, fmt.Errorf("%w: resolve: %v", ErrQuarryUnavailable, err)
	}
	return results, nil
}

// TOC returns the table of contents of target in the repository at worktreeRoot, under the zero quarry.TOCOptions.
// A failure to open the repository is wrapped in ErrQuarryUnavailable;
// the query's own answer and error come back unchanged.
func TOC(worktreeRoot, target string) (quarry.DirAnswer, error) {
	repo, err := openRepo(worktreeRoot)
	if err != nil {
		return quarry.DirAnswer{}, err
	}
	return repo.TOC(target, quarry.TOCOptions{})
}

// Glyphs returns the glyphs of target in the repository at worktreeRoot, under the frozen preset quarry.GlyphsOptions.
// A failure to open the repository is wrapped in ErrQuarryUnavailable;
// the query's own answer and error come back unchanged.
func Glyphs(worktreeRoot, target string) (quarry.GlyphsAnswer, error) {
	repo, err := openRepo(worktreeRoot)
	if err != nil {
		return quarry.GlyphsAnswer{}, err
	}
	return repo.Glyphs(target)
}

// unitListingPaths returns the paths that may hold the files of the unit at unitPath, unitPath itself first.
// A Go external test unit adds its package's directory.
func unitListingPaths(lang glyph.Language, unitPath string) []string {
	if dir := planparser.GoPackageDir(unitPath); lang == glyph.Go && dir != unitPath {
		return []string{unitPath, dir}
	}
	return []string{unitPath}
}

// treeListing lists every declaration of one repository's worktree.
// It keeps the answer of its first query, so it serves one pass over an unchanged tree.
type treeListing struct {
	repo *quarry.Repo
	// answer is nil until the first query.
	answer *quarry.GlyphsAnswer
}

// glyphs returns the listing.
func (l *treeListing) glyphs() (quarry.GlyphsAnswer, error) {
	if l.answer == nil {
		answer, err := l.repo.Glyphs(".")
		if err != nil {
			return quarry.GlyphsAnswer{}, fmt.Errorf("%w: list the worktree's declarations: %v", ErrQuarryUnavailable, err)
		}
		l.answer = &answer
	}
	return *l.answer, nil
}

// siblingMembers returns the members declared beside g's member, each spelled as a glyph's member half, sorted.
// They are the members of g's owner, or the unit's members with no owner when g has none.
// A C# owner stands for the types of its name at every arity.
// A C# or Rust member of g's name that g's owner declares for an interface or a trait is listed too.
// A Go external test unit's members may also sit in its package's directory, so that directory is listed too.
// tree lists the worktree of repo.
func siblingMembers(repo *quarry.Repo, tree *treeListing, g glyph.Glyph) ([]string, error) {
	var symbols []quarry.Symbol
	path, isPath := glyph.Glyph{Lang: g.Lang, Unit: g.Unit}.UnitPath()
	if !isPath {
		answer, err := tree.glyphs()
		if err != nil {
			return nil, err
		}
		symbols = answer.Symbols
	} else {
		for _, listed := range unitListingPaths(g.Lang, path) {
			answer, err := repo.Glyphs(listed)
			if errors.Is(err, quarry.ErrTargetNotFound) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("%w: glyphs %s: %v", ErrQuarryUnavailable, listed, err)
			}
			symbols = append(symbols, answer.Symbols...)
		}
	}
	var declared []quarry.Symbol
	types := make(map[string]bool)
	for _, s := range symbols {
		if s.Glyph.Lang != g.Lang || s.Glyph.Unit != g.Unit || s.Glyph.Name == "" {
			continue
		}
		declared = append(declared, s)
		if s.Kind == quarry.KindType {
			types[s.ID] = true
		}
	}
	sameOwner := codeOf(g.Lang).sameOwner
	var names []string
	for _, s := range declared {
		if !sameOwner(g.Owner, s.Glyph.Owner) && !implementsMissing(g, s.Glyph, types) {
			continue
		}
		_, member, _ := strings.Cut(s.ID, "#")
		names = append(names, member)
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// implementsMissing reports whether declared is the member missing names, declared for an interface or a trait.
// Both are members of one unit, and types holds the ids of its types, which tell a nested type from an interface.
func implementsMissing(missing, declared glyph.Glyph, types map[string]bool) bool {
	code := codeOf(missing.Lang)
	depth := len(missing.Owner)
	if !code.ownersNameInterfaces || depth == 0 || len(declared.Owner) <= depth || !code.sameOwner(missing.Owner, declared.Owner[:depth]) {
		return false
	}
	bare := func(name string) string { return strings.TrimSuffix(name, typeParameters(name)) }
	next := glyph.Glyph{Lang: declared.Lang, Unit: declared.Unit, Owner: declared.Owner[:depth], Name: declared.Owner[depth]}
	return bare(missing.Name) == bare(declared.Name) && !types[next.String()]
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

// EncloseAt maps each of targets, spelled path:line, to the innermost members enclosing it, positionally,
// in the repository at worktreeRoot.
// A non-empty rev answers against the files committed at rev, and an empty rev against the working tree.
// A failed call is wrapped in ErrQuarryUnavailable.
// A git call that failed other than by git rejecting it returns its error as itself, outside ErrQuarryUnavailable.
func EncloseAt(worktreeRoot, rev string, targets []string) ([]quarry.EncloseResult, error) {
	repo, git, err := openRepoWithGit(worktreeRoot)
	if err != nil {
		return nil, err
	}
	results, err := repo.EncloseAt(rev, targets)
	if err := gitQueryError(gitQueryFacts{
		GitFailure: git.failure,
		QuarryErr:  err,
		Op:         fmt.Sprintf("enclose at %q", rev),
	}); err != nil {
		return nil, err
	}
	return results, nil
}

// Expand returns the expansion of target in the repository at worktreeRoot.
// A failure to open the repository is wrapped in ErrQuarryUnavailable;
// the query's own answer and error come back unchanged.
func Expand(worktreeRoot, target string) (quarry.ExpandAnswer, error) {
	repo, err := openRepo(worktreeRoot)
	if err != nil {
		return quarry.ExpandAnswer{}, err
	}
	return repo.Expand(target)
}
