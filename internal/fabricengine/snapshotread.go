// snapshotread.go holds the snapshot reader.
// It holds a registry of one read function per snapshot field, the bound that reads a field once a phase,
// and the repository handles the reads and a verb's lock callbacks share.

package fabricengine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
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
	// hub is the hub's path;
	// without one no field of the hub itself is read.
	hub    string
	stores map[fabriccore.Store]string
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
}

// statusKey identifies a worktree status read by its directory, untracked mode and pathspec.
type statusKey struct {
	dir       string
	untracked gitrepo.UntrackedMode
	pathspec  string
}

// newSnapshotReader returns a reader of the hub at hub and of stores, with the read of every hub-wide field registered.
// The reads of a verb's own fields are registered on it,
// and a verb's read of a hub-wide field replaces the shared one.
func newSnapshotReader(hub string, stores map[fabriccore.Store]string) *snapshotReader {
	r := &snapshotReader{
		hub:      hub,
		stores:   stores,
		fields:   map[fabriccore.Field]fieldEntry{},
		done:     map[fabriccore.Phase]map[fabriccore.Field]bool{},
		repos:    map[string]*gitrepo.Repo{},
		fileRefs: map[string]bool{},
		statuses: map[statusKey][]gitrepo.StatusEntry{},
	}
	r.field(fabriccore.FieldWorktrees, r.readWorktrees)
	r.field(fabriccore.FieldLocalRefs, r.readLocalRefs)
	r.field(fabriccore.FieldOriginRefs, r.readOriginRefs)
	r.field(fabriccore.FieldAnchors, r.readAnchors)
	r.field(fabriccore.FieldRecordsStore, r.readRecordsStore)
	r.field(fabriccore.FieldPendingTeardowns, r.readPendingTeardowns)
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

// RepoHandles holds one repository handle per directory for a caller that makes many reads at one moment,
// so that each repository's objects are opened and indexed once for all of the reads.
// A handle kept across reads never answers a stale ref.
// It is safe for concurrent use.
type RepoHandles struct {
	mu    sync.Mutex
	repos map[string]*gitrepo.Repo
}

// NewRepoHandles returns an empty set of handles.
func NewRepoHandles() *RepoHandles {
	return &RepoHandles{repos: map[string]*gitrepo.Repo{}}
}

// repo returns the handle of the repository at dir, the same one for every call with that dir.
func (h *RepoHandles) repo(dir string) *gitrepo.Repo {
	h.mu.Lock()
	defer h.mu.Unlock()
	repo, held := h.repos[dir]
	if !held {
		repo = gitrepo.New(dir)
		h.repos[dir] = repo
	}
	return repo
}

// sharedSnapshotReader returns a reader of the hub at hub, with no stores, that opens its repositories through handles.
func sharedSnapshotReader(hub string, handles *RepoHandles) *snapshotReader {
	r := newSnapshotReader(hub, nil)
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
		repo = gitrepo.New(dir)
		if r.network != nil {
			repo = gitrepo.NewContext(r.network, dir)
		}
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
	_, err := dotgit.ListWorktrees(dir)
	switch {
	case errors.Is(err, dotgit.ErrRefStorage):
		r.fileRefs[dir] = false
	case err != nil:
		return false, fmt.Errorf("read the ref storage of %q: %w", dir, err)
	default:
		r.fileRefs[dir] = true
	}
	return r.fileRefs[dir], nil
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

// eachStore runs readStore over every store the reader holds and keeps each store's refs that it read.
// A failed store stops no other and keeps what it held;
// the error joins one *fieldReadError per failure.
func (r *snapshotReader) eachStore(field fabriccore.Field, snapshot *fabriccore.Snapshot, readStore func(store fabriccore.Store, dir string, refs *fabriccore.StoreRefs) error) error {
	var failures []error
	for _, store := range []fabriccore.Store{fabriccore.StoreCode, fabriccore.StoreRecords, fabriccore.StoreBolt} {
		dir, held := r.stores[store]
		if !held {
			continue
		}
		refs := snapshot.Stores[store]
		if err := readStore(store, dir, &refs); err != nil {
			failures = append(failures, &fieldReadError{Field: field, Store: store, Err: err})
			continue
		}
		if snapshot.Stores == nil {
			snapshot.Stores = map[fabriccore.Store]fabriccore.StoreRefs{}
		}
		snapshot.Stores[store] = refs
	}
	return errors.Join(failures...)
}

// readWorktrees reads the code store's worktrees into snapshot.
// It reads nothing when the reader holds no code store.
func (r *snapshotReader) readWorktrees(snapshot *fabriccore.Snapshot) error {
	codeDir, held := r.stores[fabriccore.StoreCode]
	if !held {
		return nil
	}
	worktrees, err := List(codeDir)
	if err != nil {
		return &fieldReadError{Field: fabriccore.FieldWorktrees, Store: fabriccore.StoreCode, Err: err}
	}
	snapshot.Worktrees = worktrees
	return nil
}

// readLocalRefs reads the local branches and tags of every store the reader holds into snapshot.
func (r *snapshotReader) readLocalRefs(snapshot *fabriccore.Snapshot) error {
	return r.eachStore(fabriccore.FieldLocalRefs, snapshot, func(_ fabriccore.Store, dir string, refs *fabriccore.StoreRefs) error {
		local, err := r.localRefs(dir)
		if err != nil {
			return err
		}
		refs.Local = local
		return nil
	})
}

// readOriginRefs reads the branches on origin of every store the reader holds into snapshot.
func (r *snapshotReader) readOriginRefs(snapshot *fabriccore.Snapshot) error {
	return r.eachStore(fabriccore.FieldOriginRefs, snapshot, func(store fabriccore.Store, dir string, refs *fabriccore.StoreRefs) error {
		heads, err := lsRemoteHeads(r.repo(dir), string(store), dir, ReconcileOptions{})
		if err != nil {
			return err
		}
		refs.Origin = fabriccore.Refs{}
		for branch, commit := range heads {
			refs.Origin["refs/heads/"+branch] = commit
		}
		refs.OriginRead = true
		return nil
	})
}

// readAnchors reads the anchor committed at HEAD in each worktree of the records store into snapshot.
// Prunable worktrees and those with no committed anchor are left out.
// It reads nothing when the reader holds no records store.
func (r *snapshotReader) readAnchors(snapshot *fabriccore.Snapshot) error {
	recordsDir, held := r.stores[fabriccore.StoreRecords]
	if !held {
		return nil
	}
	worktrees, err := List(recordsDir)
	if err != nil {
		return &fieldReadError{Field: fabriccore.FieldAnchors, Store: fabriccore.StoreRecords, Err: err}
	}
	anchors := map[string]string{}
	for _, worktree := range worktrees {
		if worktree.Prunable {
			continue
		}
		path := filepath.FromSlash(worktree.Path)
		marker, found, err := committedMarker(r.repo(path), path, "HEAD")
		if err != nil {
			return &fieldReadError{Field: fabriccore.FieldAnchors, Store: fabriccore.StoreRecords, Err: err}
		}
		if found {
			anchors[path] = marker
		}
	}
	snapshot.Anchors = anchors
	return nil
}

// readRecordsStore reads the records store into snapshot.
// Within one process a later read answers the layout as the first did.
func (r *snapshotReader) readRecordsStore(snapshot *fabriccore.Snapshot) error {
	recordsDir, held := r.stores[fabriccore.StoreRecords]
	if !held {
		return nil
	}
	if _, err := os.Stat(recordsDir); errors.Is(err, fs.ErrNotExist) {
		snapshot.RecordsStore = fabriccore.RecordsStore{}
		return nil
	} else if err != nil {
		return &fieldReadError{Field: fabriccore.FieldRecordsStore, Store: fabriccore.StoreRecords, Err: err}
	}
	namespace, err := originNamespaceAt(r.repo(recordsDir), recordsDir)
	if err != nil {
		return &fieldReadError{Field: fabriccore.FieldRecordsStore, Store: fabriccore.StoreRecords, Err: err}
	}
	snapshot.RecordsStore = fabriccore.RecordsStore{Present: true, Heads: namespace.Heads, Tags: namespace.Tags}
	return nil
}

// readPendingTeardowns reads the hub's pending teardowns into snapshot.
// It reads nothing when the reader holds no hub path.
func (r *snapshotReader) readPendingTeardowns(snapshot *fabriccore.Snapshot) error {
	if r.hub == "" {
		return nil
	}
	pending, err := pendingTeardowns(r, r.hub)
	if err != nil {
		return &fieldReadError{Field: fabriccore.FieldPendingTeardowns, Err: err}
	}
	snapshot.PendingTeardowns = pending
	return nil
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
