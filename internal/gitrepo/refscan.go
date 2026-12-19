// refscan.go holds the ref, reflog and config reads.
// They are ForEachRef, RefTips, RefObject, BranchCheckouts, and the upstream and symbolic-ref reads.
// They also cover the reflog, the config reads, the remote names and the commit-object probes.
// ForEachRef, RefTips, RefObject, BranchCheckouts, Reflog, VerifyCommit and HasCommit answer in process.
// So does the config listing.
// Each runs git only where its read in process cannot answer as git would.

package gitrepo

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/gitexec"
)

// RefEntry is one ref git lists, with the object it names and, for an annotated tag, the object the tag names.
type RefEntry struct {
	// Name is the full ref name, such as `refs/heads/main`.
	Name string

	// Type and Object are the type and full hex name of the object the ref names.
	Type   string
	Object string

	// PeeledType and PeeledObject are the type and name of the object an annotated tag names, empty for any other ref.
	PeeledType   string
	PeeledObject string
}

// Commit returns the commit the ref names, an annotated tag peeled, and false when it names no commit.
func (e RefEntry) Commit() (string, bool) {
	switch {
	case e.Type == "commit":
		return e.Object, true
	case e.PeeledType == "commit":
		return e.PeeledObject, true
	}
	return "", false
}

// ForEachRef lists the refs matching patterns, sorted by name, as `git for-each-ref` matches them:
// a pattern names a ref or a prefix of whole path components, and may hold glob characters.
// No pattern lists every ref.
// The refs are read in process.
// git answers for a pattern with a glob character and for a ref whose object is missing.
// It also answers for a wrapped handle and for a linked worktree with per-worktree refs.
// It also answers for a repository whose ref storage is not the files backend.
// So it does where the environment redirects what git reads, as GIT_INDEX_FILE does.
func (r *Repo) ForEachRef(patterns ...string) ([]RefEntry, error) {
	for _, pattern := range patterns {
		if strings.HasPrefix(pattern, "-") {
			return nil, ErrInvalidSHA
		}
	}
	if entries, answered := r.forEachRefInProcess(patterns); answered {
		return entries, nil
	}
	const format = "--format=%(refname)%00%(objecttype)%00%(objectname)%00%(*objecttype)%00%(*objectname)"
	stdout, err := r.runChecked(append([]string{"for-each-ref", format}, patterns...)...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: git for-each-ref %s in %s: %w", strings.Join(patterns, " "), r.path, err)
	}
	var refs []RefEntry
	for _, line := range strings.Split(stdout, "\n") {
		fields := strings.Split(line, "\x00")
		if len(fields) != 5 {
			continue
		}
		refs = append(refs, RefEntry{Name: fields[0], Type: fields[1], Object: fields[2], PeeledType: fields[3], PeeledObject: fields[4]})
	}
	return refs, nil
}

// RefTip is one ref git lists and the full hex name of the object it names.
type RefTip struct {
	Name   string
	Object string
}

// RefTips lists the refs matching patterns, sorted by name, with the object each names.
// A pattern names a ref or a prefix of whole path components, and may hold glob characters;
// no pattern lists every ref.
// It opens no object, so it also lists a ref whose object is missing or corrupt.
// The refs are read in process, and git answers where ForEachRef's does.
func (r *Repo) RefTips(patterns ...string) ([]RefTip, error) {
	for _, pattern := range patterns {
		if strings.HasPrefix(pattern, "-") {
			return nil, ErrInvalidSHA
		}
	}
	if tips, answered := r.refTipsInProcess(patterns); answered {
		return tips, nil
	}
	stdout, err := r.runChecked(append([]string{"for-each-ref", "--format=%(refname)%00%(objectname)"}, patterns...)...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: git for-each-ref %s in %s: %w", strings.Join(patterns, " "), r.path, err)
	}
	var tips []RefTip
	for _, line := range strings.Split(stdout, "\n") {
		name, object, found := strings.Cut(line, "\x00")
		if !found {
			continue
		}
		tips = append(tips, RefTip{Name: name, Object: object})
	}
	return tips, nil
}

// RefObject returns the full hex name of the object the ref named ref points at, and false when no such ref exists.
// ref is a full ref name; a ref under it does not count.
func (r *Repo) RefObject(ref string) (string, bool, error) {
	refs, err := r.ForEachRef(ref)
	if err != nil {
		return "", false, err
	}
	for _, entry := range refs {
		if entry.Name == ref {
			return entry.Object, true, nil
		}
	}
	return "", false, nil
}

// BranchCheckout is a local branch and the worktree that has it checked out.
type BranchCheckout struct {
	// Name is the branch's short name.
	Name string

	// WorktreePath is the absolute path of the worktree that has the branch checked out, empty when none has.
	WorktreePath string
}

// BranchCheckouts lists every local branch, sorted by name, with the worktree that has it checked out.
// The branches and worktrees are read in process.
// git answers for a bare repository, a wrapped handle and a branch several worktrees have checked out.
// It also answers for a repository whose ref storage is not the files backend.
// So it does where the environment redirects what git reads, as GIT_INDEX_FILE does.
func (r *Repo) BranchCheckouts() ([]BranchCheckout, error) {
	if branches, answered := r.branchCheckoutsInProcess(); answered {
		return branches, nil
	}
	stdout, err := r.runChecked("for-each-ref", "--format=%(refname:lstrip=2)%00%(worktreepath)", "refs/heads")
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list the branches of %s: %w", r.path, err)
	}
	var branches []BranchCheckout
	for _, line := range strings.Split(stdout, "\n") {
		name, worktree, found := strings.Cut(line, "\x00")
		if !found || name == "" {
			continue
		}
		branches = append(branches, BranchCheckout{Name: name, WorktreePath: worktree})
	}
	return branches, nil
}

// BranchUpstreamRef returns the full name of the remote-tracking ref that branch is configured to track.
// An example is `refs/remotes/origin/main`.
// It returns empty when branch has no upstream configured or does not exist.
func (r *Repo) BranchUpstreamRef(branch string) (string, error) {
	stdout, err := r.runChecked("for-each-ref", "--format=%(upstream)", "refs/heads/"+branch)
	if err != nil {
		return "", fmt.Errorf("gitrepo: read the upstream of %s in %s: %w", branch, r.path, err)
	}
	return strings.TrimSpace(stdout), nil
}

// HeadUpstreamRef returns the full name of the remote-tracking ref that HEAD's branch tracks.
// A detached HEAD, or a branch with no upstream, is a *gitexec.GitError.
func (r *Repo) HeadUpstreamRef() (string, error) {
	stdout, err := r.runChecked("rev-parse", "--symbolic-full-name", "@{u}")
	if err != nil {
		return "", fmt.Errorf("gitrepo: read the upstream of HEAD in %s: %w", r.path, err)
	}
	return strings.TrimSpace(stdout), nil
}

// SymbolicRef returns the full name of the ref that the symbolic ref name points at.
// The name may be HEAD or `refs/remotes/origin/HEAD`.
// A ref that is absent or not symbolic is a *gitexec.GitError.
func (r *Repo) SymbolicRef(name string) (string, error) {
	if strings.HasPrefix(name, "-") {
		return "", ErrInvalidSHA
	}
	stdout, err := r.runChecked("symbolic-ref", name)
	if err != nil {
		return "", fmt.Errorf("gitrepo: read the symbolic ref %s in %s: %w", name, r.path, err)
	}
	return strings.TrimSpace(stdout), nil
}

// HeadBranchThroughGit reports the branch that HEAD names and whether HEAD is detached, reading through git.
// It answers as HeadRef does, and also reads a repository whose ref storage is not the files backend.
// A symbolic HEAD answers its short branch name with detached false, whether or not the branch has a commit yet.
// A HEAD holding a hash answers ("", true, nil).
func (r *Repo) HeadBranchThroughGit() (branch string, detached bool, err error) {
	stdout, err := r.runChecked("symbolic-ref", "-q", "HEAD")
	var gitErr *gitexec.GitError
	switch {
	case err == nil:
		return strings.TrimPrefix(strings.TrimSpace(stdout), "refs/heads/"), false, nil
	case errors.As(err, &gitErr) && gitErr.ExitCode == 1:
		return "", true, nil
	}
	return "", false, fmt.Errorf("gitrepo: read the HEAD branch in %s: %w", r.path, err)
}

// ReflogEntry is one entry of a ref's reflog.
type ReflogEntry struct {
	// Value is the commit the ref held after the entry's update.
	Value string

	// Subject is the entry's message, such as `update by push`.
	Subject string
}

// Reflog returns the reflog of the full ref name ref, newest first.
// A ref with no reflog is a *gitexec.GitError.
// The reflog file is read in process when it holds only well-formed entries of commits the store holds.
// git answers otherwise.
func (r *Repo) Reflog(ref string) ([]ReflogEntry, error) {
	if strings.HasPrefix(ref, "-") {
		return nil, ErrInvalidSHA
	}
	if entries, answered := r.reflogInProcess(ref); answered {
		return entries, nil
	}
	stdout, err := r.runChecked("reflog", "show", "--format=%H%x00%gs", ref, "--")
	if err != nil {
		return nil, fmt.Errorf("gitrepo: read the reflog of %s in %s: %w", ref, r.path, err)
	}
	var entries []ReflogEntry
	for _, line := range strings.Split(stdout, "\n") {
		value, subject, found := strings.Cut(line, "\x00")
		if !found || value == "" {
			continue
		}
		entries = append(entries, ReflogEntry{Value: value, Subject: subject})
	}
	return entries, nil
}

// Config returns the value of the config key key, and false when the key is not set.
// The value is read as git reads it, from every config file that applies to the checkout.
func (r *Repo) Config(key string) (string, bool, error) {
	stdout, err := r.runChecked("config", "--get", key)
	var gitErr *gitexec.GitError
	switch {
	case err == nil:
		return strings.TrimRight(stdout, "\n"), true, nil
	case errors.As(err, &gitErr) && gitErr.ExitCode == 1:
		return "", false, nil
	default:
		return "", false, fmt.Errorf("gitrepo: read %s in %s: %w", key, r.path, err)
	}
}

// ConfigEntry is one config setting: its key, lower-cased as git prints it, and its value.
type ConfigEntry struct {
	Key   string
	Value string
}

// ConfigEntries returns every config setting whose key matches the regular expression pattern, in git's order.
// A setting written with no value has an empty value.
// A pattern that matches no key yields none.
// The settings are read in process, from every scope.
// `git config --get-regexp` answers instead for a handle that runs git through a wrapper.
// It also answers a pattern that is no Go regular expression, or that has a leading `!` or an upper-case letter.
// It also answers where the in-process read cannot answer as git would.
func (r *Repo) ConfigEntries(pattern string) ([]ConfigEntry, error) {
	if entries, answered := r.configEntriesInProcess(pattern); answered {
		return entries, nil
	}
	stdout, err := r.runChecked("config", "-z", "--get-regexp", pattern)
	var gitErr *gitexec.GitError
	switch {
	case errors.As(err, &gitErr) && gitErr.ExitCode == 1:
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("gitrepo: read the config keys matching %s in %s: %w", pattern, r.path, err)
	}
	var entries []ConfigEntry
	for _, record := range strings.Split(stdout, "\x00") {
		if record == "" {
			continue
		}
		key, value, _ := strings.Cut(record, "\n")
		entries = append(entries, ConfigEntry{Key: key, Value: value})
	}
	return entries, nil
}

// configEntriesInProcess returns the settings whose key matches pattern, read in process, and answered set.
// answered is unset when the read cannot answer as git would, and no settings are returned then.
func (r *Repo) configEntriesInProcess(pattern string) (entries []ConfigEntry, answered bool) {
	if r.wrapped != nil || strings.HasPrefix(pattern, "!") || pattern != strings.ToLower(pattern) {
		return nil, false
	}
	matcher, err := regexp.Compile(pattern)
	if err != nil {
		return nil, false
	}
	listing, answered := r.configListingInProcess()
	if !answered {
		return nil, false
	}
	for _, entry := range listing {
		if matcher.MatchString(entry.Key) {
			entries = append(entries, ConfigEntry{Key: entry.Key, Value: entry.Value})
		}
	}
	return entries, true
}

// configListingInProcess returns every config setting of the checkout, from every scope, read in process.
// answered is unset for a handle that runs git through a wrapper, and where the read cannot answer as git would.
func (r *Repo) configListingInProcess() (listing []dotgit.ConfigEntry, answered bool) {
	if r.wrapped != nil {
		return nil, false
	}
	listing, err := gitexec.RepositoryConfig(r.gitDirArgs, r.path)
	return listing, err == nil
}

// localConfigHolds reports, read in process, which of keys the repository's own config file sets.
// Each key is spelt as a config listing spells it, its section and variable lower-cased.
// answered is unset where the config does not read in process, and held is nil then.
func (r *Repo) localConfigHolds(keys []string) (held map[string]bool, answered bool) {
	listing, answered := r.configListingInProcess()
	if !answered {
		return nil, false
	}
	held = map[string]bool{}
	for _, entry := range listing {
		if entry.Scope == dotgit.ConfigScopeLocal && slices.Contains(keys, entry.Key) {
			held[entry.Key] = true
		}
	}
	return held, true
}

// RemoteNames returns the names of the checkout's remotes, sorted.
func (r *Repo) RemoteNames() ([]string, error) {
	stdout, err := r.runChecked("remote")
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list the remotes of %s: %w", r.path, err)
	}
	return strings.Fields(stdout), nil
}

// HasCommit reports whether rev names a commit present in the object store.
// An unknown revision, or one that names no commit, gives false with a nil error;
// only a git that could not run is an error.
// A revision that resolves in process to a commit answers true without git.
func (r *Repo) HasCommit(rev string) (bool, error) {
	if strings.HasPrefix(rev, "-") {
		return false, ErrInvalidSHA
	}
	if _, answered := r.commitHashInProcess(rev); answered {
		return true, nil
	}
	_, err := r.runChecked("cat-file", "-e", rev+"^{commit}")
	var gitErr *gitexec.GitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &gitErr):
		return false, nil
	default:
		return false, fmt.Errorf("gitrepo: look up the commit %s in %s: %w", rev, r.path, err)
	}
}

// ReadCommitObject reads the commit object sha whole.
// It returns git's error when the object does not read, as for a commit whose object is missing or corrupt.
func (r *Repo) ReadCommitObject(sha string) error {
	if !validSHA(sha) {
		return ErrInvalidSHA
	}
	if _, err := r.runChecked("cat-file", "commit", sha); err != nil {
		return fmt.Errorf("gitrepo: read the commit %s in %s: %w", sha, r.path, err)
	}
	return nil
}

// VerifyCommit resolves rev to the full hex name of the commit it names.
// A revision that names no commit is a *gitexec.GitError.
// A revision that resolves in process to a commit answers without git.
func (r *Repo) VerifyCommit(rev string) (string, error) {
	if strings.HasPrefix(rev, "-") {
		return "", ErrInvalidSHA
	}
	if hash, answered := r.commitHashInProcess(rev); answered {
		return hash.String(), nil
	}
	stdout, err := r.runChecked("rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("gitrepo: resolve %s to a commit in %s: %w", rev, r.path, err)
	}
	return strings.TrimSpace(stdout), nil
}

// SharesHistory reports whether the revisions a and b have a common ancestor.
func (r *Repo) SharesHistory(a, b string) (bool, error) {
	if strings.HasPrefix(a, "-") || strings.HasPrefix(b, "-") {
		return false, ErrInvalidSHA
	}
	_, err := r.runChecked("merge-base", a, b)
	var gitErr *gitexec.GitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &gitErr) && gitErr.ExitCode == 1:
		return false, nil
	default:
		return false, fmt.Errorf("gitrepo: merge-base %s %s in %s: %w", a, b, r.path, err)
	}
}
