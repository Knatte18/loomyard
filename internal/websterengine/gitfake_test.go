// gitfake_test.go declares fakeGit, an in-memory websterengine.Git over a commit graph a test declares,
// and writeWorktreeFile, which puts a file in a fixture worktree without a commit.
// A fixture that sets Geometry.Git to a fakeGit runs the bracket verbs with no git process.

package websterengine_test

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/planglyph"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/websterengine"
	"github.com/Knatte18/quarry/quarry"
)

// fakeGit answers every websterengine.Git question from fields a test sets.
// Its history is the commits registered through commit, commitWith and merge; a SHA never registered does not exist.
// The zero values answer as a clean, single-worktree repository with no ignored path.
type fakeGit struct {
	// head is the SHA HeadSHA returns.
	head string
	// headErr, when set, is the error HeadSHA returns in place of head.
	headErr error
	// dirtyPaths is what DirtyPaths returns.
	dirtyPaths []string
	// dirtyPathsErr, when set, is the error DirtyPaths returns in place of dirtyPaths.
	dirtyPathsErr error
	// parents maps each registered commit to its parent SHAs.
	parents map[string][]string
	// differing lists the paths PathDiffers reports as differing.
	differing map[string]bool
	// logs maps a registered commit to the entry CommitLog returns for it; a commit not listed has an empty subject and no departures.
	logs map[string]websterengine.CommitLogEntry
	// added maps a base and head commit pair to the paths AddedPaths reports for that range.
	// A pair not listed adds none.
	added map[addedRange][]string
	// registered counts the SHAs minted so far.
	registered int
}

// addedRange is the base and head commit of one AddedPaths call.
type addedRange struct {
	base, head string
}

// fakeIndex is the real planindex.Index except Delta, which answers from fields a test sets and records the commit range of every call.
// The zero values answer an empty delta.
type fakeIndex struct {
	planindex.Index
	// delta and deltaErr are what Delta returns.
	delta    quarry.GitDeltaAnswer
	deltaErr error
	// deltaRanges records the commit range of every Delta call, in order.
	deltaRanges []deltaRange
}

// deltaRange is the commit range of one Delta call.
type deltaRange struct {
	from, to string
}

var _ planindex.Index = (*fakeIndex)(nil)

// newFakeIndex returns a fakeIndex over the real index.
func newFakeIndex() *fakeIndex {
	return &fakeIndex{Index: planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil)}
}

func (i *fakeIndex) Delta(_, fromSHA, toSHA string) (planindex.Delta, error) {
	i.deltaRanges = append(i.deltaRanges, deltaRange{from: fromSHA, to: toSHA})
	return fakeDelta{answer: i.delta}, i.deltaErr
}

// indexOver returns the index a fixture over git runs on: a fakeIndex, returned twice so the caller can steer it, when git is a fake, and the real index, with a nil fakeIndex, when git is nil and the repository on disk answers.
func indexOver(git websterengine.Git) (*fakeIndex, planindex.Index) {
	if git == nil {
		return nil, planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil)
	}
	fake := newFakeIndex()
	return fake, fake
}

// fakeDelta is a fixed quarry answer behind planindex.Delta, consumed by the real checks.
type fakeDelta struct {
	answer quarry.GitDeltaAnswer
}

func (d fakeDelta) BindHandles(plan *planparser.Plan, planDir string, cards []planparser.Card) ([]planindex.Finding, []planindex.BindOutcome, error) {
	return planglyph.BindHandles(plan, planDir, d.answer, cards)
}

func (d fakeDelta) ScopeGuard(plan *planparser.Plan, cards []planparser.Card) []planindex.Finding {
	return planglyph.ScopeGuard(plan, cards, d.answer)
}

func (d fakeDelta) RemovedTargets(fullPlan *planparser.Plan, completed, own []planparser.Card, reported []planindex.Rename) []planindex.Finding {
	return planglyph.RemovedTargets(planglyph.PendingPlan(fullPlan, completed), own, d.answer, reported)
}

func (d fakeDelta) DetectDrift(fullPlan *planparser.Plan, completed []planparser.Card, reported []planindex.Rename, planDir, worktreeRoot, sha, now string) ([]planindex.Finding, error) {
	return planglyph.DetectDrift(fullPlan, planglyph.PendingPlan(fullPlan, completed), planDir, worktreeRoot, d.answer, reported, sha, now)
}

var _ websterengine.Git = (*fakeGit)(nil)

// newFakeGit returns a fakeGit whose history is one root commit, which is its head.
func newFakeGit() *fakeGit {
	g := &fakeGit{
		parents:   map[string][]string{},
		differing: map[string]bool{},
		logs:      map[string]websterengine.CommitLogEntry{},
	}
	g.commit()
	return g
}

// mint returns a fresh 40-hex SHA that no commit holds yet.
// The SHA is the SHA-1 of the counter, so its leading digits differ between commits,
// and a short prefix of one commit names it alone.
func (g *fakeGit) mint() string {
	g.registered++
	sum := sha1.Sum([]byte(fmt.Sprint(g.registered)))
	return hex.EncodeToString(sum[:])
}

// commit registers a new commit on top of the current head, makes it the head, and returns its SHA.
func (g *fakeGit) commit() string {
	sha := g.mint()
	var parents []string
	if g.head != "" {
		parents = []string{g.head}
	}
	g.parents[sha] = parents
	g.logs[sha] = websterengine.CommitLogEntry{SHA: sha}
	g.head = sha
	return sha
}

// commitWith registers a new commit on top of the current head, makes it the head, and returns its SHA.
// It records the subject and the Pattern-Departure trailer values in the commit's log entry.
func (g *fakeGit) commitWith(subject string, departures ...string) string {
	sha := g.commit()
	g.logs[sha] = websterengine.CommitLogEntry{SHA: sha, Subject: subject, Departures: departures}
	return sha
}

// ensureOnFirstParentLine makes base an ancestor on head's first-parent line.
// A base the fake does not hold is registered as a new root and made the parent of the line's root commit.
func (g *fakeGit) ensureOnFirstParentLine(base, head string) {
	root := head
	for cur := head; ; {
		if cur == base {
			return
		}
		parents := g.parents[cur]
		if len(parents) == 0 {
			root = cur
			break
		}
		cur = parents[0]
	}
	if _, held := g.parents[base]; !held {
		g.parents[base] = nil
	}
	g.parents[root] = []string{base}
}

// merge registers a merge commit of the current head with a new parent-tip commit.
// It makes the merge the head and returns the merge's SHA and the parent tip's SHA.
// The fake reports the merge as a clean parent merge.
func (g *fakeGit) merge() (mergeSHA, parentTip string) {
	parentTip = g.mint()
	g.parents[parentTip] = nil
	mergeSHA = g.mint()
	g.parents[mergeSHA] = []string{g.head, parentTip}
	g.head = mergeSHA
	return mergeSHA, parentTip
}

func (g *fakeGit) HeadSHA(string) (string, error) {
	if g.headErr != nil {
		return "", g.headErr
	}
	return g.head, nil
}

func (g *fakeGit) Dirty(string) (bool, error) { return false, nil }

func (g *fakeGit) DirtyPaths(string) ([]string, error) { return g.dirtyPaths, g.dirtyPathsErr }

func (g *fakeGit) MergeInProgress(string) (bool, error) { return false, nil }

func (g *fakeGit) CommitParents(_, commit string) ([]string, error) {
	parents, ok := g.parents[commit]
	if !ok {
		return nil, fmt.Errorf("fakeGit: unknown commit %s", commit)
	}
	return parents, nil
}

func (g *fakeGit) MergeRejection(_, _ string, _ []string, parentBranch websterengine.ParentBranchFunc) string {
	if parentBranch == nil {
		return "the run has no known parent branch"
	}
	return ""
}

func (g *fakeGit) SHAExists(_, sha string) bool {
	_, ok := g.parents[sha]
	return ok
}

func (g *fakeGit) CommitsNamedBy(_, prefix string) ([]string, error) {
	var named []string
	for sha := range g.parents {
		if strings.HasPrefix(sha, prefix) {
			named = append(named, sha)
		}
	}
	sort.Strings(named)
	return named, nil
}

func (g *fakeGit) IsAncestor(_, sha, ref string) (bool, error) {
	if !g.SHAExists("", sha) || !g.SHAExists("", ref) {
		return false, errors.New("fakeGit: unknown commit")
	}
	seen := map[string]bool{}
	queue := []string{ref}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == sha {
			return true, nil
		}
		if seen[cur] {
			continue
		}
		seen[cur] = true
		queue = append(queue, g.parents[cur]...)
	}
	return false, nil
}

// NonMergeCommitsBetween walks head's first-parent chain down to base, which must be a registered commit.
// It reports whether a commit with fewer than two parents lies on that chain.
func (g *fakeGit) NonMergeCommitsBetween(_, base, head string) (bool, error) {
	if !g.SHAExists("", base) || !g.SHAExists("", head) {
		return false, errors.New("fakeGit: unknown commit")
	}
	for cur := head; cur != base; {
		parents := g.parents[cur]
		if len(parents) < 2 {
			return true, nil
		}
		cur = parents[0]
	}
	return false, nil
}

// CommitLog walks head's first-parent line down to base, skipping commits with two parents.
// It returns the commits it passes, oldest first.
// A head or base the fake does not hold, or a base off the line, is an error.
func (g *fakeGit) CommitLog(_, base, head string) ([]websterengine.CommitLogEntry, error) {
	if !g.SHAExists("", base) || !g.SHAExists("", head) {
		return nil, errors.New("fakeGit: unknown commit")
	}
	var entries []websterengine.CommitLogEntry
	for cur := head; cur != base; {
		parents := g.parents[cur]
		if len(parents) == 0 {
			return nil, fmt.Errorf("fakeGit: %s is not on the first-parent line of %s", base, head)
		}
		if len(parents) < 2 {
			entries = append(entries, g.logs[cur])
		}
		cur = parents[0]
	}
	slices.Reverse(entries)
	return entries, nil
}

func (g *fakeGit) IgnoredPath(string, string) (bool, error) { return false, nil }

// EnclosingCommit answers HEAD with the fake's head and a registered commit with itself.
func (g *fakeGit) EnclosingCommit(_, rev string) (string, error) {
	if rev == "HEAD" {
		return g.head, nil
	}
	if g.SHAExists("", rev) {
		return rev, nil
	}
	return "", nil
}

func (g *fakeGit) OtherWorktrees(string) ([]string, error) { return nil, nil }

func (g *fakeGit) TrackedChangesFromHead(string) ([]string, error) { return nil, nil }

func (g *fakeGit) AddedPaths(_, base, head string) ([]string, error) {
	return g.added[addedRange{base: base, head: head}], nil
}

func (g *fakeGit) PathDiffers(_, _, path string) (bool, error) { return g.differing[path], nil }

// WorktreeBlob returns the SHA-1 of the file's bytes, or an empty string when the file does not exist.
func (g *fakeGit) WorktreeBlob(_, path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	sum := sha1.Sum(data)
	return hex.EncodeToString(sum[:]), nil
}

func (g *fakeGit) CommitBlob(string, string, string) (string, error) { return "", nil }

func (g *fakeGit) TreePathsWithBlob(string, string, string) ([]string, error) { return nil, nil }

// writeWorktreeFile writes content at the slash-separated path rel under root, creating its directories.
func writeWorktreeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create the directory of %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
