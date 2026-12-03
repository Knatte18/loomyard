// snapshotread.go holds the snapshot reader.
// It holds a registry of one read function per snapshot field, the bound that reads a field once a phase,
// and the repository handles the reads and a verb's lock callbacks share.

package fabricengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// fieldRead reads one field into snapshot.
// A failure a rule may decide on is a *fieldReadError, or several of them joined; any other error ends the rule.
type fieldRead func(snapshot *fabriccore.Snapshot) error

// fieldEntry is one field's read in a reader's registry.
type fieldEntry struct {
	read fieldRead
	// cursor reports that each ask of the field reads the item a walk or a retry loop stands on.
	// Examples are the next pair of a sweep or a retry's fresh tip, so an ask is never answered from an earlier read.
	cursor bool
}

// snapshotReader reads a verb's snapshot, each field through the one read function its registry holds.
// Within one rule run a field is read once a phase, and read again in that phase only when an answer's reread names it.
// A field asked in a later phase is read again then, under the lock that phase took.
// The reader opens one repository handle per directory and keeps it for the reads and the verb's lock callbacks.
// It is not safe for concurrent use.
type snapshotReader struct {
	// hub is the hub's path; without one no field of the hub itself is read.
	hub string
	// stores maps each store the reader holds to its repository directory.
	stores map[fabriccore.Store]string
	fields map[fabriccore.Field]fieldEntry
	// publish, when set, copies a verb's own facts into the snapshot after every read and reread, an empty one included.
	// What the verb's actions changed thus reaches the rule.
	publish func(snapshot *fabriccore.Snapshot)
	// done holds, for each phase of the current rule run, the fields read in it.
	done  map[fabriccore.Phase]map[fabriccore.Field]bool
	repos map[string]*gitrepo.Repo
	// fileRefs caches, per repository directory, whether its ref storage is files.
	fileRefs map[string]bool
	// phase is the phase read last.
	phase fabriccore.Phase
	// statuses holds the worktree statuses read in the current phase since the last action list.
	statuses map[statusKey][]gitrepo.StatusEntry
}

// statusKey names one status read: the worktree and the query's shape.
type statusKey struct {
	dir       string
	untracked gitrepo.UntrackedMode
	pathspec  string
}

// newSnapshotReader returns a reader of the hub at hub and of stores, with the read of every hub-wide field registered.
// A verb registers the reads of its own fields on it, and a verb's read of a hub-wide field replaces the shared one.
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

// field registers read as the one read of field.
func (r *snapshotReader) field(field fabriccore.Field, read fieldRead) {
	r.fields[field] = fieldEntry{read: read}
}

// cursorField registers read as the one read of field, a field whose every ask reads the item a walk stands on.
func (r *snapshotReader) cursorField(field fabriccore.Field, read fieldRead) {
	r.fields[field] = fieldEntry{read: read, cursor: true}
}

// publishing sets publish as the copy of a verb's own facts into the snapshot after every read and reread.
func (r *snapshotReader) publishing(publish func(snapshot *fabriccore.Snapshot)) {
	r.publish = publish
}

// repo returns the reader's handle on the repository at dir, opened at the first ask.
func (r *snapshotReader) repo(dir string) *gitrepo.Repo {
	repo, held := r.repos[dir]
	if !held {
		repo = gitrepo.New(dir)
		r.repos[dir] = repo
	}
	return repo
}

// begin starts a rule run, so no field counts as read in any phase.
func (r *snapshotReader) begin() {
	clear(r.done)
	clear(r.statuses)
	r.phase = ""
}

// read reads the fields of phase that the current rule run has not read in it yet.
// A phase other than the one read last drops the statuses read, so its fields see the worktrees anew.
func (r *snapshotReader) read(phase fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
	if phase != r.phase {
		clear(r.statuses)
		r.phase = phase
	}
	return r.readFields(phase, fields, snapshot, false)
}

// reread reads the fields of phase again, whether or not the current rule run read them in it.
// It follows an action list, which may have changed any worktree, so it drops the statuses read.
func (r *snapshotReader) reread(phase fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
	clear(r.statuses)
	r.phase = phase
	return r.readFields(phase, fields, snapshot, true)
}

// status returns the status of the worktree at dir for query.
// A worktree's status for one query is read once a phase, and again only after an action list.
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
// It reads the worktree's status through the reader, so a phase reads it once.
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
// A field whose read failed as *fieldReadError failures stops no other, and the error joins them in read order.
// Any other error stops the reads at that field.
// A field with no registered read is a wiring fault.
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

// joinReadFailures returns nil for no failure, a lone failure as it is, and several joined in order.
func joinReadFailures(failures []error) error {
	if len(failures) == 1 {
		return failures[0]
	}
	return errors.Join(failures...)
}

// errorParts returns the errors err joins, or err alone when it joins none.
func errorParts(err error) []error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		return joined.Unwrap()
	}
	return []error{err}
}

// onlyFieldReadErrors reports whether every error err holds is a *fieldReadError.
func onlyFieldReadErrors(err error) bool {
	for _, part := range errorParts(err) {
		var fieldErr *fieldReadError
		if !errors.As(part, &fieldErr) {
			return false
		}
	}
	return true
}

// filesRefStorage reports whether the repository at dir keeps its refs as files, which the in-process reads need.
// The answer is kept for the reader's life.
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
// A repository whose ref storage is files is read in process, and any other through git.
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
// A repository whose ref storage is files is read in process, and any other through git.
func (r *snapshotReader) branchTip(dir, branch string) (string, error) {
	return r.refTip(dir, "refs/heads/"+branch)
}

// headRef returns the branch that the HEAD of the worktree at dir names, and whether that HEAD is detached.
// A symbolic HEAD answers its branch with detached false, an unborn branch included.
// A repository whose ref storage is files is read in process, and any other through git.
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
// A repository whose ref storage is files is read in process, and any other through git.
func (r *snapshotReader) branchExists(dir, branch string) (bool, error) {
	tip, err := r.branchTip(dir, branch)
	return tip != "", err
}

// headCommit returns the commit that the HEAD of the worktree at dir holds.
// An unborn branch is gitrepo.ErrNoCommits.
// A repository whose ref storage is files is read in process, and any other through git.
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
// A failed store stops no other and keeps what it held; the error joins one *fieldReadError per failure.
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

// readWorktrees reads the code repository's worktrees.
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

// readLocalRefs reads each store's branches and tags.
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

// readOriginRefs reads each store's branches on origin.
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

// readAnchors reads the committed anchor marker of each records worktree that is not prunable.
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

// readRecordsStore reads whether the records store is present and its layout.
// The layout is cached for the process, so a later read answers as the first did.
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

// readPendingTeardowns reads the hub's records of remote teardowns that have not finished.
func (r *snapshotReader) readPendingTeardowns(snapshot *fabriccore.Snapshot) error {
	if r.hub == "" {
		return nil
	}
	pending, err := pendingTeardowns(r, r.hub)
	if err != nil {
		// The read is of the hub alone, so it names no store.
		return &fieldReadError{Field: fabriccore.FieldPendingTeardowns, Err: err}
	}
	snapshot.PendingTeardowns = pending
	return nil
}

// readSeams reads which required seams the process has supplied.
func readSeams(snapshot *fabriccore.Snapshot) error {
	snapshot.Seams = suppliedSeams()
	return nil
}

// localRefs returns the branches and tags of the repository whose worktree root is dir, keyed by full ref name.
// An annotated tag maps to its commit, and a tag naming no commit is left out.
// A repository whose ref storage is not files is read through git, and any other in process.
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
