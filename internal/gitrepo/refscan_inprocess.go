// refscan_inprocess.go answers the ref listings, the branch checkouts, the reflogs and the commit probes in process.
// Each read answers only where git would give the same answer.

package gitrepo

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/Knatte18/loomyard/internal/dotgit"
)

// objectNameLength is the length of a full hex object name in a SHA-1 repository.
const objectNameLength = 40

// refGlobCharacters are the characters that make a ref pattern a glob, which only git matches.
const refGlobCharacters = `*?[\`

// reflogDirName is the directory of a git directory that holds its reflog files.
const reflogDirName = "logs"

// perWorktreeRefPrefixes begin the names of the refs, and their reflogs, that each worktree holds its own of.
var perWorktreeRefPrefixes = []string{"refs/bisect/", "refs/worktree/", "refs/rewritten/"}

// refValue is a ref under refs/ and the object name it holds, a symbolic ref resolved.
type refValue struct {
	name string
	hash plumbing.Hash
}

// matchesRefPatterns reports whether a ref name matches a pattern as git matches a pattern with no glob character.
// A ref matches a pattern it equals, or one it starts with followed by a slash, or one that ends in a slash.
// No pattern matches every ref.
func matchesRefPatterns(patterns []string, name string) bool {
	if len(patterns) == 0 {
		return true
	}
	for _, pattern := range patterns {
		rest, found := strings.CutPrefix(name, pattern)
		if found && (rest == "" || rest[0] == '/' || strings.HasSuffix(pattern, "/")) {
			return true
		}
	}
	return false
}

// literalRefPatterns reports whether every pattern is a literal one: not empty, and with no glob character.
func literalRefPatterns(patterns []string) bool {
	for _, pattern := range patterns {
		if pattern == "" || strings.ContainsAny(pattern, refGlobCharacters) {
			return false
		}
	}
	return true
}

// readRefValues lists the refs under refs/ that match patterns, sorted by name.
// It also lists a ref whose object is missing or corrupt.
// A symbolic ref is listed with the object it resolves to.
// It is errAskGit for a ref git would skip or fail on: one that does not resolve, or one holding the all-zero name.
func readRefValues(repo *git.Repository, patterns []string) ([]refValue, error) {
	iter, err := repo.Storer.IterReferences()
	if err != nil {
		return nil, errAskGit
	}
	defer iter.Close()

	var values []refValue
	err = iter.ForEach(func(ref *plumbing.Reference) error {
		name := string(ref.Name())
		if !strings.HasPrefix(name, "refs/") || !matchesRefPatterns(patterns, name) {
			return nil
		}
		if ref.Type() == plumbing.SymbolicReference {
			resolved, err := repo.Reference(ref.Name(), true)
			if err != nil {
				return errAskGit
			}
			ref = resolved
		}
		if ref.Hash().IsZero() {
			return errAskGit
		}
		values = append(values, refValue{name: name, hash: ref.Hash()})
		return nil
	})
	if err != nil {
		return nil, errAskGit
	}
	slices.SortFunc(values, func(a, b refValue) int { return strings.Compare(a.name, b.name) })
	return values, nil
}

// describeRefValue reads the object a ref holds and, for an annotated tag, the object the tag names.
func describeRefValue(repo *git.Repository, value refValue) (RefEntry, error) {
	encoded, err := repo.Storer.EncodedObject(plumbing.AnyObject, value.hash)
	if err != nil {
		return RefEntry{}, err
	}
	entry := RefEntry{Name: value.name, Type: encoded.Type().String(), Object: value.hash.String()}
	if encoded.Type() != plumbing.TagObject {
		return entry, nil
	}
	tag, err := object.DecodeTag(repo.Storer, encoded)
	if err != nil {
		return RefEntry{}, err
	}
	target, err := repo.Storer.EncodedObject(plumbing.AnyObject, tag.Target)
	if err != nil {
		return RefEntry{}, err
	}
	entry.PeeledType = target.Type().String()
	entry.PeeledObject = tag.Target.String()
	return entry, nil
}

// holdsForeignWorktreeRefs reports whether this checkout is a linked worktree with per-worktree refs on disk.
// The refs may be its own or the main worktree's.
// A listing through the common directory then names the main worktree's refs in place of this one's.
func (r *Repo) holdsForeignWorktreeRefs() bool {
	gitDir, gitDirErr := r.GitDir()
	commonDir, commonDirErr := r.CommonDir()
	// A handle with no geometry is on a bare repository, which is no linked worktree.
	if gitDirErr != nil || commonDirErr != nil || gitDir == commonDir {
		return false
	}
	for _, dir := range []string{gitDir, commonDir} {
		for _, prefix := range perWorktreeRefPrefixes {
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(prefix))); !errors.Is(err, fs.ErrNotExist) {
				return true
			}
		}
	}
	return false
}

// listsRefsInProcess reports whether a listing of the refs matching patterns may be read in process.
func (r *Repo) listsRefsInProcess(patterns []string) bool {
	return literalRefPatterns(patterns) && r.readsInProcess() && !r.holdsForeignWorktreeRefs()
}

// forEachRefInProcess lists the refs matching patterns with their objects, read in process.
// answered is false when this handle reads through git, a pattern holds a glob character,
// or the read cannot answer as git would.
// Such a read is one of a ref whose object is missing, or of a linked worktree with per-worktree refs.
func (r *Repo) forEachRefInProcess(patterns []string) (entries []RefEntry, answered bool) {
	if !r.listsRefsInProcess(patterns) {
		return nil, false
	}
	entries, err := readGoGit(r, func(repo *git.Repository) ([]RefEntry, error) {
		values, err := readRefValues(repo, patterns)
		if err != nil {
			return nil, err
		}
		var described []RefEntry
		for _, value := range values {
			entry, err := describeRefValue(repo, value)
			if err != nil {
				return nil, err
			}
			described = append(described, entry)
		}
		return described, nil
	})
	if err != nil {
		return nil, false
	}
	return entries, true
}

// refTipsInProcess lists the refs matching patterns with the object each names, read in process.
// It also lists a ref whose object is missing or corrupt.
// answered is false when this handle reads through git, a pattern holds a glob character,
// or the read cannot answer as git would.
// Such a read is one of a linked worktree with per-worktree refs.
func (r *Repo) refTipsInProcess(patterns []string) (tips []RefTip, answered bool) {
	if !r.listsRefsInProcess(patterns) {
		return nil, false
	}
	values, err := readGoGit(r, func(repo *git.Repository) ([]refValue, error) {
		return readRefValues(repo, patterns)
	})
	if err != nil {
		return nil, false
	}
	for _, value := range values {
		tips = append(tips, RefTip{Name: value.name, Object: value.hash.String()})
	}
	return tips, true
}

// branchCheckoutsInProcess lists every branch under refs/heads with the worktree that has it checked out.
// answered is false when this handle reads through git.
// It is also false when the worktrees cannot be listed, as for a bare repository or one whose refs are not files.
// So it is when several worktrees have one branch checked out, since git picks which of them to name.
func (r *Repo) branchCheckoutsInProcess() (branches []BranchCheckout, answered bool) {
	if !r.readsInProcess() {
		return nil, false
	}
	absolute, err := filepath.Abs(r.path)
	if err != nil {
		return nil, false
	}
	worktrees, err := dotgit.ListWorktrees(absolute)
	if err != nil {
		return nil, false
	}
	checkedOutAt := map[string]string{}
	for _, worktree := range worktrees {
		if worktree.Branch == "" {
			continue
		}
		if _, taken := checkedOutAt[worktree.Branch]; taken {
			return nil, false
		}
		checkedOutAt[worktree.Branch] = filepath.ToSlash(worktree.Path)
	}

	values, err := readGoGit(r, func(repo *git.Repository) ([]refValue, error) {
		return readRefValues(repo, []string{strings.TrimSuffix(localHeadsPrefix, "/")})
	})
	if err != nil {
		return nil, false
	}
	for _, value := range values {
		branches = append(branches, BranchCheckout{
			Name:         strings.TrimPrefix(value.name, localHeadsPrefix),
			WorktreePath: checkedOutAt[value.name],
		})
	}
	return branches, true
}

// reflogLine is one reflog entry: the object the ref held after the update and the update's message.
type reflogLine struct {
	hash    plumbing.Hash
	subject string
}

// reflogFile returns the path of the reflog file of the full ref name ref, and false for a name git may read otherwise.
// HEAD's reflog is in the checkout's git directory, and a shared ref's is in the common directory.
// A name that is not a plain path under refs/, or is per-worktree under refs/, is false.
func (r *Repo) reflogFile(ref string) (string, bool) {
	var dir string
	var err error
	switch {
	case ref == string(plumbing.HEAD):
		dir, err = r.GitDir()
	case strings.HasPrefix(ref, "refs/") && !hasAnyPrefix(ref, perWorktreeRefPrefixes) && plainRefPath(ref):
		dir, err = r.CommonDir()
	default:
		return "", false
	}
	if err != nil {
		return "", false
	}
	return filepath.Join(dir, reflogDirName, filepath.FromSlash(ref)), true
}

// hasAnyPrefix reports whether s starts with any of prefixes.
func hasAnyPrefix(s string, prefixes []string) bool {
	return slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(s, prefix) })
}

// plainRefPath reports whether every slash-separated component of ref is a name, not empty, `.` or `..`.
func plainRefPath(ref string) bool {
	return !slices.ContainsFunc(strings.Split(ref, "/"), func(part string) bool {
		return part == "" || part == "." || part == ".."
	})
}

// lowerHex reports whether s is made of lower-case hex digits only.
func lowerHex(s string) bool {
	return !slices.ContainsFunc([]rune(s), func(c rune) bool { return !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') })
}

// parseReflog reads the content of a reflog file, oldest entry first.
// A line is `<old> <new> <identity>` and, with a message, a tab and the message, as git writes it.
// ok is false for an empty file, a line of any other shape, or an entry whose new name is all zeros.
func parseReflog(content string) (lines []reflogLine, ok bool) {
	body, terminated := strings.CutSuffix(content, "\n")
	if !terminated {
		return nil, false
	}
	for _, line := range strings.Split(body, "\n") {
		identity, subject, _ := strings.Cut(line, "\t")
		newEnd := 2*objectNameLength + 1
		if len(identity) <= newEnd || identity[objectNameLength] != ' ' || identity[newEnd] != ' ' {
			return nil, false
		}
		oldName, newName, who := identity[:objectNameLength], identity[objectNameLength+1:newEnd], identity[newEnd+1:]
		if !lowerHex(oldName) || !lowerHex(newName) || plumbing.NewHash(newName).IsZero() {
			return nil, false
		}
		if !strings.Contains(who, "<") || !strings.Contains(who, ">") {
			return nil, false
		}
		lines = append(lines, reflogLine{hash: plumbing.NewHash(newName), subject: subject})
	}
	return lines, true
}

// reflogInProcess reads the reflog of the full ref name ref from its file, newest first.
// answered is false when this handle reads through git or the file is missing or malformed.
// It is also false when the ref does not resolve to a commit or an entry's object is no commit the store holds.
// git omits an entry whose object is no commit it can read, so that case is left to git.
func (r *Repo) reflogInProcess(ref string) (entries []ReflogEntry, answered bool) {
	if !r.readsInProcess() {
		return nil, false
	}
	path, ok := r.reflogFile(ref)
	if !ok {
		return nil, false
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	lines, ok := parseReflog(string(content))
	if !ok {
		return nil, false
	}

	_, err = readGoGit(r, func(repo *git.Repository) (struct{}, error) {
		if _, err := commitOf(repo, ref); err != nil {
			return struct{}{}, err
		}
		checked := map[plumbing.Hash]bool{}
		for _, line := range lines {
			if checked[line.hash] {
				continue
			}
			if _, err := repo.Storer.EncodedObject(plumbing.CommitObject, line.hash); err != nil {
				return struct{}{}, err
			}
			checked[line.hash] = true
		}
		return struct{}{}, nil
	})
	if err != nil {
		return nil, false
	}
	for _, line := range slices.Backward(lines) {
		entries = append(entries, ReflogEntry{Value: line.hash.String(), Subject: line.subject})
	}
	return entries, true
}

// commitHashInProcess resolves rev to the name of the commit it names, read in process.
// answered is false when this handle reads through git or rev does not resolve in process,
// as for a missing object, an unusual spelling or a revision that names no commit.
func (r *Repo) commitHashInProcess(rev string) (hash plumbing.Hash, answered bool) {
	if !r.readsInProcess() {
		return plumbing.ZeroHash, false
	}
	hash, err := readGoGit(r, func(repo *git.Repository) (plumbing.Hash, error) {
		commit, err := commitOf(repo, rev)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		return commit.Hash, nil
	})
	if err != nil {
		return plumbing.ZeroHash, false
	}
	return hash, true
}
