// snapshotread.go holds the snapshot reader.
// It holds a registry of one read function per snapshot field, the bound that reads a field once a phase,
// and the repository handles the reads and a verb's lock callbacks share.

package fabricengine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// fieldRead reads one field into snapshot.
// A failure a rule may decide on is a *fieldReadError, or several of them joined;
// any other error ends the rule.
type fieldRead func(snapshot *fabriccore.Snapshot) error

// fieldEntry is one field's read in a reader's registry.
type fieldEntry struct {
	read fieldRead
	// cursor reports that each ask of the field reads the item a walk or a retry loop stands on,
	// so an ask is never answered from an earlier read.
	cursor bool
}

// snapshotReader reads a verb's snapshot, each field through the one read function its registry holds.
// Within one rule run a field is read once a phase, and read again in that phase only when an answer's reread names it.
// A field asked in a later phase is read again then, under the lock that phase took.
// The reader opens one repository handle per directory and keeps it for the reads and the verb's lock callbacks.
// It is not safe for concurrent use.
type snapshotReader struct {
	fields map[fabriccore.Field]fieldEntry
	// publish, when set, copies a verb's own facts into the snapshot after every read and reread, an empty one included,
	// so what the verb's actions changed reaches the rule.
	publish func(snapshot *fabriccore.Snapshot)
	done    map[fabriccore.Phase]map[fabriccore.Field]bool
	repos   map[string]*gitrepo.Repo
	// shared, when set, holds the repository handles in place of repos, kept across readers.
	shared *RepoHandles
	// network, when set, carries the network gate the remote calls of the handles in repos go through.
	// Its end ends those calls.
	network  context.Context
	fileRefs map[string]bool
	phase    fabriccore.Phase
	// statuses holds the worktree statuses read in the current phase since the last action list.
	statuses map[statusKey][]gitrepo.StatusEntry
	// clean holds the commits found to publish no secret since the answers were last dropped.
	clean map[checkedCommit]bool
}

// checkedCommit names a commit by its full name and the checkout it was checked in.
type checkedCommit struct{ dir, commit string }

// statusKey identifies a worktree status read by its directory, untracked mode and pathspec.
type statusKey struct {
	dir       string
	untracked gitrepo.UntrackedMode
	pathspec  string
}

// newSnapshotReader returns a reader with the read of the supplied seams registered.
// The reads of a verb's own fields are registered on it.
func newSnapshotReader() *snapshotReader {
	r := &snapshotReader{
		fields:   map[fabriccore.Field]fieldEntry{},
		done:     map[fabriccore.Phase]map[fabriccore.Field]bool{},
		repos:    map[string]*gitrepo.Repo{},
		fileRefs: map[string]bool{},
		statuses: map[statusKey][]gitrepo.StatusEntry{},
		clean:    map[checkedCommit]bool{},
	}
	r.field(fabriccore.FieldSeams, readSeams)
	return r
}

// field registers read as the read of field, replacing any registered before.
func (r *snapshotReader) field(field fabriccore.Field, read fieldRead) {
	r.fields[field] = fieldEntry{read: read}
}

// cursorField registers read as the read of the cursor field field, replacing any registered before.
// Every ask of a cursor field reads it again.
func (r *snapshotReader) cursorField(field fabriccore.Field, read fieldRead) {
	r.fields[field] = fieldEntry{read: read, cursor: true}
}

// publishing sets publish as the function that copies a verb's own facts into the snapshot.
func (r *snapshotReader) publishing(publish func(snapshot *fabriccore.Snapshot)) {
	r.publish = publish
}

// openCheckout returns a new handle on the checkout at dir, whose remote calls go through the gate network carries.
// A nil network carries none.
// The commits a handle on a records or board checkout makes carry no signature:
// they are made under a lock every other writer waits for, and a signing program may wait for a person.
func openCheckout(network context.Context, dir string) *gitrepo.Repo {
	repo := gitrepo.NewContext(network, dir)
	if isRecordsCheckout(dir) {
		return repo.WithoutCommitSigning()
	}
	return repo
}

// RepoHandles holds one repository handle per directory for a caller that makes many reads at one moment,
// so that each repository's objects are opened and indexed once for all of the reads.
// A handle kept across reads never answers a stale ref.
// The fabric config of each prime, and where its records repository stands, are read once for all of the reads too,
// so a change to either shows only in a new set.
// It is safe for concurrent use.
type RepoHandles struct {
	mu    sync.Mutex
	repos map[string]*gitrepo.Repo
	homes map[string]recordsHome
}

// recordsHome is a prime's fabric config together with the root of its records repository.
type recordsHome struct {
	config Config
	root   string
}

// NewRepoHandles returns an empty set of handles.
func NewRepoHandles() *RepoHandles {
	return &RepoHandles{repos: map[string]*gitrepo.Repo{}, homes: map[string]recordsHome{}}
}

// recordsHome returns the records home of prime, the same one for every call with that prime.
func (h *RepoHandles) recordsHome(prime *lymcwd.Location) (recordsHome, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	home, held := h.homes[prime.AnchorPath()]
	if held {
		return home, nil
	}
	config, err := LoadConfig(ConfigDirs(prime))
	if err != nil {
		return recordsHome{}, err
	}
	root, err := RecordsRepoRoot(prime)
	if err != nil {
		return recordsHome{}, fmt.Errorf("resolve the records repository: %w", err)
	}
	home = recordsHome{config: config, root: root}
	h.homes[prime.AnchorPath()] = home
	return home, nil
}

// repo returns the handle of the repository at dir, the same one for every call with that dir.
func (h *RepoHandles) repo(dir string) *gitrepo.Repo {
	h.mu.Lock()
	defer h.mu.Unlock()
	repo, held := h.repos[dir]
	if !held {
		repo = openCheckout(nil, dir)
		h.repos[dir] = repo
	}
	return repo
}

// sharedSnapshotReader returns a reader that opens its repositories through handles.
func sharedSnapshotReader(handles *RepoHandles) *snapshotReader {
	r := newSnapshotReader()
	r.shared = handles
	return r
}

// repo returns the handle of the repository at dir, the same one for every call with that dir.
func (r *snapshotReader) repo(dir string) *gitrepo.Repo {
	if r.shared != nil {
		return r.shared.repo(dir)
	}
	repo, held := r.repos[dir]
	if !held {
		repo = openCheckout(r.network, dir)
		r.repos[dir] = repo
	}
	return repo
}

// callContext returns the context the reader's network calls go out under, the background when it carries none.
func (r *snapshotReader) callContext() context.Context {
	if r.network == nil {
		return context.Background()
	}
	return r.network
}

// unpublishedSecrets returns the commits up to commit that origin lacks and that add a secret.
// dir is the hub's checkout that holds commit, a full commit name.
// A commit once found to publish none keeps that answer until the reader drops its clean answers.
func (r *snapshotReader) unpublishedSecrets(dir, commit string) ([]fabriccore.SecretCommit, error) {
	if r.clean[checkedCommit{dir, commit}] {
		return nil, nil
	}
	commits, err := unpublishedSecretCommits(r.repo(dir), dir, commit)
	if err == nil && len(commits) == 0 {
		r.rememberClean(dir, commit)
	}
	return commits, err
}

// rememberClean notes that a push of commit from the checkout at dir publishes no secret.
func (r *snapshotReader) rememberClean(dir, commit string) {
	r.clean[checkedCommit{dir, commit}] = true
}

// fetchAndDropCleanAnswers fetches origin into repo and forgets every commit found to publish no secret.
// Those answers rest on origin's tracking refs, which a fetch can move or prune.
func (r *snapshotReader) fetchAndDropCleanAnswers(repo *gitrepo.Repo) error {
	clear(r.clean)
	return repo.Fetch()
}

// begin starts a rule run, in which no field has been read yet and no status is held.
func (r *snapshotReader) begin() {
	clear(r.done)
	clear(r.statuses)
	r.phase = ""
}

// read reads the fields of phase that the current rule run has not read in it yet.
// A phase other than the one read last drops the statuses read.
func (r *snapshotReader) read(phase fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
	if phase != r.phase {
		clear(r.statuses)
		r.phase = phase
	}
	return r.readFields(phase, fields, snapshot, false)
}

// reread reads the fields of phase again;
// it follows an action list, which may have changed any worktree,
// so it drops the statuses read.
func (r *snapshotReader) reread(phase fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
	clear(r.statuses)
	r.phase = phase
	return r.readFields(phase, fields, snapshot, true)
}

// status returns the status of the worktree at dir for query, read once a phase and again only after an action list.
func (r *snapshotReader) status(dir string, query gitrepo.StatusQuery) ([]gitrepo.StatusEntry, error) {
	key := statusKey{dir: dir, untracked: query.Untracked, pathspec: strings.Join(query.Pathspec, "\x00")}
	if entries, read := r.statuses[key]; read {
		return entries, nil
	}
	entries, err := r.repo(dir).Status(query)
	if err != nil {
		return nil, err
	}
	r.statuses[key] = entries
	return entries, nil
}

// dirty reports whether the worktree at dir holds uncommitted changes within scope and pathspec.
// It also returns the listing of the changed paths, one per line.
func (r *snapshotReader) dirty(scope dirtyScope, dir string, pathspec ...string) (dirty bool, detail string, err error) {
	entries, err := r.status(dir, gitrepo.StatusQuery{Untracked: scope.untrackedMode(), Pathspec: pathspec})
	if err != nil {
		return false, "", fmt.Errorf("check for uncommitted changes in %s: %w", dir, err)
	}
	return len(entries) > 0, statusListing(entries), nil
}

// upstream returns the commit of the upstream that the branch checked out at dir tracks, and whether it has one.
// A detached HEAD, no configured upstream and a missing upstream ref all have none.
func (r *snapshotReader) upstream(dir string) (sha string, hasUpstream bool, err error) {
	branch, detached, err := r.headRef(dir)
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: resolve upstream in %s: %w", dir, err)
	}
	if detached {
		return "", false, nil
	}
	sha, hasUpstream, err = r.repo(dir).Upstream(branch)
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: resolve upstream in %s: %w", dir, err)
	}
	return sha, hasUpstream, nil
}

// readFields reads fields in order and counts each one that succeeded as read in phase, then publishes the facts.
// A *fieldReadError stops no other field,
// and the error joins them in read order;
// any other error stops the reads.
func (r *snapshotReader) readFields(phase fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot, again bool) error {
	if r.publish != nil {
		defer r.publish(snapshot)
	}
	var failures []error
	for _, field := range fields {
		entry, registered := r.fields[field]
		if !registered {
			return joinReadFailures(append(failures, fmt.Errorf("fabricengine: the snapshot reader has no read of the field %q", field)))
		}
		if !again && !entry.cursor && r.done[phase][field] {
			continue
		}
		if err := entry.read(snapshot); err != nil {
			failures = append(failures, errorParts(err)...)
			if !onlyFieldReadErrors(err) {
				return joinReadFailures(failures)
			}
			continue
		}
		if r.done[phase] == nil {
			r.done[phase] = map[fabriccore.Field]bool{}
		}
		r.done[phase][field] = true
	}
	return joinReadFailures(failures)
}

// joinReadFailures returns failures as one error, a single failure as it is and no failures as nil.
func joinReadFailures(failures []error) error {
	if len(failures) == 1 {
		return failures[0]
	}
	return errors.Join(failures...)
}

// errorParts returns the errors that err joins, or err alone when it joins none.
func errorParts(err error) []error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		return joined.Unwrap()
	}
	return []error{err}
}

// onlyFieldReadErrors reports whether every error that err joins, or err itself when it joins none,
// is or wraps a field read error.
func onlyFieldReadErrors(err error) bool {
	for _, part := range errorParts(err) {
		var fieldErr *fieldReadError
		if !errors.As(part, &fieldErr) {
			return false
		}
	}
	return true
}

// filesRefStorage reports whether the repository at dir keeps its refs as files.
func (r *snapshotReader) filesRefStorage(dir string) (bool, error) {
	if files, read := r.fileRefs[dir]; read {
		return files, nil
	}
	files, err := dotgit.RefsAreFiles(dir)
	if err != nil {
		return false, fmt.Errorf("read the ref storage of %q: %w", dir, err)
	}
	r.fileRefs[dir] = files
	return files, nil
}

// refTip returns the object the full ref name ref names in the repository at dir, empty when the ref does not exist.
func (r *snapshotReader) refTip(dir, ref string) (string, error) {
	files, err := r.filesRefStorage(dir)
	if err != nil {
		return "", err
	}
	if !files {
		tip, _, err := r.repo(dir).RefObject(ref)
		if err != nil {
			return "", fmt.Errorf("resolve ref %q: %w", ref, err)
		}
		return tip, nil
	}
	tip, err := r.repo(dir).RefSHA(ref)
	if errors.Is(err, gitrepo.ErrRefNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("resolve ref %q: %w", ref, err)
	}
	return tip, nil
}

// branchTip returns the commit of the local branch in the repository at dir, empty when the branch does not exist.
func (r *snapshotReader) branchTip(dir, branch string) (string, error) {
	return r.refTip(dir, "refs/heads/"+branch)
}

// headRef returns the branch that the HEAD of the worktree at dir names, and whether that HEAD is detached.
// A symbolic HEAD answers its branch with detached false, an unborn branch included.
func (r *snapshotReader) headRef(dir string) (branch string, detached bool, err error) {
	files, err := r.filesRefStorage(dir)
	if err != nil {
		return "", false, err
	}
	if !files {
		return r.repo(dir).HeadBranchThroughGit()
	}
	return r.repo(dir).HeadRef()
}

// branchExists reports whether the local branch exists in the repository at dir.
func (r *snapshotReader) branchExists(dir, branch string) (bool, error) {
	tip, err := r.branchTip(dir, branch)
	return tip != "", err
}

// headCommit returns the commit that the HEAD of the worktree at dir holds.
// An unborn branch is gitrepo.ErrNoCommits.
func (r *snapshotReader) headCommit(dir string) (string, error) {
	files, err := r.filesRefStorage(dir)
	if err != nil {
		return "", err
	}
	repo := r.repo(dir)
	if files {
		return repo.CurrentSHA()
	}
	branch, detached, err := repo.HeadBranchThroughGit()
	if err != nil {
		return "", err
	}
	if detached {
		return repo.VerifyCommit("HEAD")
	}
	tip, found, err := repo.RefObject("refs/heads/" + branch)
	if err != nil {
		return "", err
	}
	if !found {
		return "", gitrepo.ErrNoCommits
	}
	return tip, nil
}

// readSeams reads the supplied seams into snapshot.
func readSeams(snapshot *fabriccore.Snapshot) error {
	snapshot.Seams = suppliedSeams()
	return nil
}

// localRefs returns the branches and tags of the repository whose worktree root is dir, keyed by full ref name.
// An annotated tag maps to its commit, and a tag naming no commit is left out.
func (r *snapshotReader) localRefs(dir string) (fabriccore.Refs, error) {
	files, err := r.filesRefStorage(dir)
	if err != nil {
		return nil, err
	}
	refs := fabriccore.Refs{}
	repo := r.repo(dir)
	if !files {
		entries, err := repo.ForEachRef("refs/heads", "refs/tags")
		if err != nil {
			return nil, fmt.Errorf("list the refs of %q: %w", dir, err)
		}
		for _, entry := range entries {
			if commit, ok := entry.Commit(); ok {
				refs[entry.Name] = commit
			}
		}
		return refs, nil
	}

	branches, err := repo.BranchRefs()
	if err != nil {
		return nil, fmt.Errorf("list the branches of %q: %w", dir, err)
	}
	tags, err := repo.TagRefs("")
	if err != nil {
		return nil, fmt.Errorf("list the tags of %q: %w", dir, err)
	}
	for _, branch := range branches {
		refs["refs/heads/"+branch.Name] = branch.Commit
	}
	for _, tag := range tags {
		refs["refs/tags/"+tag.Name] = tag.Commit
	}
	return refs, nil
}
