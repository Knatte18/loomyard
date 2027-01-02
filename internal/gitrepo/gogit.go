// gogit.go opens a checkout's go-git handle and runs reads against it.
// Handles of one common git directory share one object store in the process,
// whose bounded object cache, pack index and decoded config are released when idle or on request.

package gitrepo

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-billy/v5"
	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-billy/v5/util"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	formatconfig "github.com/go-git/go-git/v5/plumbing/format/config"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/go-git/go-git/v5/storage/filesystem/dotgit"
)

// gitConfigFile is the repository config's file name inside the git directory.
const gitConfigFile = "config"

// gitCommonDirFile is the file in a linked worktree's git directory that names the shared common directory.
const gitCommonDirFile = "commondir"

// gitDirFilePrefix opens the line of a linked worktree's .git file that names its git directory.
const gitDirFilePrefix = "gitdir: "

// packDir is the directory, relative to a common git directory, that holds its packs and their indexes.
const packDir = "objects/pack"

// refsDir is the directory, relative to a git directory, that holds its loose refs.
const refsDir = "refs"

// lockFileSuffix ends the name of the lock file git writes beside a ref it updates.
// No valid ref name ends with it.
const lockFileSuffix = ".lock"

// objectCacheSize bounds the content of the decoded objects an object store keeps between reads.
const objectCacheSize = 16 * cache.MiByte

// objectCacheIdle is how long an object store goes without an object lookup before it drops what it holds.
// It then returns the freed memory to the operating system.
const objectCacheIdle = 30 * time.Second

// goGit returns the checkout's cached go-git handle.
// A failed open is not cached, so a later call may still succeed.
// goGit takes r.goGitMu itself, so the caller must not hold it.
func (r *Repo) goGit() (*git.Repository, error) {
	r.goGitMu.Lock()
	defer r.goGitMu.Unlock()

	if r.goGitOK {
		return r.goGitRepo, nil
	}

	repo, err := openGoGitWithUnvalidatedBranchConfig(r.path)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: open go-git handle at %s: %w", r.path, err)
	}

	r.goGitRepo = repo
	r.goGitOK = true
	return repo, nil
}

// openGoGitWithUnvalidatedBranchConfig opens the repository whose worktree, or bare directory, is path.
// A linked worktree reads the shared common directory.
// The handle reads objects through the object store the process shares for the common directory.
// Its config keeps a branch merge setting that names a ref outside refs/heads/,
// as a branch tracking a namespaced remote ref has,
// and its ref listings leave out the lock files git writes beside a ref it updates.
func openGoGitWithUnvalidatedBranchConfig(path string) (*git.Repository, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	root := osfs.New(absolute)

	var worktree billy.Filesystem
	gitDir := root
	info, err := root.Stat(git.GitDirName)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		return nil, err
	case info.IsDir():
		worktree = root
		if gitDir, err = root.Chroot(git.GitDirName); err != nil {
			return nil, err
		}
	default:
		worktree = root
		if gitDir, err = linkedWorktreeGitDir(absolute, root); err != nil {
			return nil, err
		}
	}
	if _, err := gitDir.Stat(""); err != nil {
		if os.IsNotExist(err) {
			return nil, git.ErrRepositoryNotExists
		}
		return nil, err
	}

	commonDir, err := commonGitDir(gitDir)
	if err != nil {
		return nil, err
	}
	objectsRoot := gitDir
	if commonDir != nil {
		objectsRoot = commonDir
	}
	// The checkout's own storage reads its refs, config and index; it reads no object, so it gets no cache.
	storage := filesystem.NewStorage(refsWithoutLockFiles{Filesystem: dotgit.NewRepositoryFilesystem(gitDir, commonDir)}, nil)
	shared := sharedObjectStore(objectsRoot)
	// The open reads the config every checkout of the repository shares.
	shared.mu.Lock()
	defer shared.mu.Unlock()
	return git.Open(checkoutStorage{Storage: storage, ObjectStorage: shared.objects, store: shared}, worktree)
}

// refsWithoutLockFiles is a git directory's filesystem whose listings of the loose-ref tree leave out git's lock files,
// so a ref being updated fails no listing.
// A lock file is empty or holds a value not yet in effect.
type refsWithoutLockFiles struct {
	billy.Filesystem
}

// ReadDir implements billy.Dir.
// From a listing of refs or a directory under it, it drops every file whose name ends in .lock.
func (fs refsWithoutLockFiles) ReadDir(path string) ([]os.FileInfo, error) {
	entries, err := fs.Filesystem.ReadDir(path)
	if err != nil {
		return nil, err
	}
	slashed := filepath.ToSlash(path)
	if slashed != refsDir && !strings.HasPrefix(slashed, refsDir+"/") {
		return entries, nil
	}
	kept := entries[:0]
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), lockFileSuffix) {
			continue
		}
		kept = append(kept, entry)
	}
	return kept, nil
}

// linkedWorktreeGitDir returns the git directory a linked worktree's .git file names.
// A relative name resolves against the worktree at path.
func linkedWorktreeGitDir(path string, root billy.Filesystem) (billy.Filesystem, error) {
	content, err := util.ReadFile(root, git.GitDirName)
	if err != nil {
		return nil, err
	}
	line, _, _ := strings.Cut(string(content), "\n")
	if !strings.HasPrefix(line, gitDirFilePrefix) {
		return nil, fmt.Errorf(".git file has no %s prefix", gitDirFilePrefix)
	}
	gitDir := strings.TrimSpace(strings.TrimPrefix(line, gitDirFilePrefix))
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(path, gitDir)
	}
	return osfs.New(gitDir), nil
}

// commonGitDir returns the shared common directory a linked worktree's git directory names.
// It returns nil for a git directory that names none.
// A named directory that does not exist is git.ErrRepositoryIncomplete.
func commonGitDir(gitDir billy.Filesystem) (billy.Filesystem, error) {
	content, err := util.ReadFile(gitDir, gitCommonDirFile)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	named := strings.TrimSpace(string(content))
	if named == "" {
		return nil, nil
	}
	if !filepath.IsAbs(named) {
		named = filepath.Join(gitDir.Root(), named)
	}
	commonDir := osfs.New(named)
	if _, err := commonDir.Stat(""); err != nil {
		if os.IsNotExist(err) {
			return nil, git.ErrRepositoryIncomplete
		}
		return nil, err
	}
	return commonDir, nil
}

// objectStore is the go-git object storage of one common git directory, which every handle of the process reads through.
// The store is not safe for concurrent use by itself: each read through it must hold mu.
type objectStore struct {
	// mu serializes every read through the store and every rebuild of its index.
	// go-git builds and drops its pack index without synchronization.
	mu sync.Mutex
	// root is the common git directory whose objects the store reads.
	root    billy.Filesystem
	objects *filesystem.ObjectStorage
	// cache holds the decoded objects objects keeps between reads.
	cache *cache.ObjectLRU
	// idleRelease drops cache, the pack index and config once objectCacheIdle passes with no read that looked up an object.
	// Such a read sets or resets it, under mu.
	idleRelease *time.Timer
	// lastArmed is when, under mu, idleRelease was last set or reset.
	lastArmed time.Time
	// packs is the fingerprint of the pack set the index was built from; indexed reports whether it was built yet.
	packs   string
	indexed bool
	// lookedUp records, under mu, that a handle looked up an object since it was last cleared.
	lookedUp bool
	// synced records, under mu, that a lookup since it was last cleared brought the index level with the packs.
	// syncErr is what that returned.
	synced  bool
	syncErr error
	// config is the repository config decoded from configContent, under mu, nil before the first decode.
	config        *config.Config
	configContent []byte
}

// objectStores holds the process's object stores by the path of their common git directory.
// A store is kept for the life of the process, as the repositories a process reads are few.
var objectStores = struct {
	sync.Mutex
	byRoot map[string]*objectStore
}{byRoot: map[string]*objectStore{}}

// sharedObjectStore returns the process's object store of the common git directory root.
func sharedObjectStore(root billy.Filesystem) *objectStore {
	objectStores.Lock()
	defer objectStores.Unlock()
	if store, held := objectStores.byRoot[root.Root()]; held {
		return store
	}
	objectCache := cache.NewObjectLRU(objectCacheSize)
	store := &objectStore{root: root, objects: filesystem.NewObjectStorage(dotgit.New(root), objectCache), cache: objectCache}
	objectStores.byRoot[root.Root()] = store
	return store
}

// armIdleRelease schedules the store's idle release objectCacheIdle from now, replacing one already scheduled.
// The caller holds s.mu.
func (s *objectStore) armIdleRelease() {
	s.lastArmed = time.Now()
	if s.idleRelease == nil {
		s.idleRelease = time.AfterFunc(objectCacheIdle, s.releaseIdle)
		return
	}
	s.idleRelease.Reset(objectCacheIdle)
}

// releaseIdle drops the store's cached objects, pack index and decoded config.
// It then returns the memory the process no longer uses to the operating system.
func (s *objectStore) releaseIdle() {
	s.mu.Lock()
	// A timer that fired while a read looking up an object held the lock is stale.
	// That read restarted the wait, and the timer fires again.
	if time.Since(s.lastArmed) < objectCacheIdle {
		s.mu.Unlock()
		return
	}
	s.dropHeld()
	s.mu.Unlock()
	debug.FreeOSMemory()
}

// dropHeld drops the store's cached objects, its pack index and its decoded config, so the next read decodes them again.
// The caller holds s.mu.
func (s *objectStore) dropHeld() {
	s.cache.Clear()
	s.objects.Reindex()
	s.indexed = false
	s.config, s.configContent = nil, nil
}

// decodeConfig returns the config content decodes to, decoded once while the content stays the same.
// Every checkout of the repository gets the same value, so a caller reads it under s.mu and changes no setting of it.
func (s *objectStore) decodeConfig(content []byte) (*config.Config, error) {
	if s.config == nil || !bytes.Equal(content, s.configContent) {
		decoded, err := decodeConfigWithoutBranchValidation(content)
		if err != nil {
			return nil, err
		}
		s.config, s.configContent = decoded, content
	}
	return s.config, nil
}

// ReleaseObjectMemory drops the cached objects, pack indexes and decoded configs of every object store the process keeps.
// It then returns the memory the process no longer uses to the operating system.
// Call it before a long wait, so the wait holds nothing the process's git reads loaded.
// The next read of a repository that looks up an object decodes its pack index again.
func ReleaseObjectMemory() {
	objectStores.Lock()
	stores := make([]*objectStore, 0, len(objectStores.byRoot))
	for _, store := range objectStores.byRoot {
		stores = append(stores, store)
	}
	objectStores.Unlock()
	for _, store := range stores {
		store.mu.Lock()
		store.dropHeld()
		store.mu.Unlock()
	}
	debug.FreeOSMemory()
}

// syncPacks builds the store's index from the packs on disk when it holds none.
// It rebuilds the index when the pack set changed since it was built, and reports whether it rebuilt it.
// The caller holds s.mu.
func (s *objectStore) syncPacks() (bool, error) {
	current, err := packFingerprint(s.root)
	if err != nil {
		return false, fmt.Errorf("gitrepo: read the pack set of %s: %w", s.root.Root(), err)
	}
	if s.indexed && current == s.packs {
		return false, nil
	}
	rebuilt := s.indexed
	s.indexed = false
	// go-git keeps whatever a failed build, in this call or inside a read, had loaded, and trusts it as the whole index.
	s.objects.Reindex()
	// The lookup of an absent object builds the index now, under the lock, instead of in the next read.
	if err := s.objects.HasEncodedObject(plumbing.ZeroHash); err != nil && !errors.Is(err, plumbing.ErrObjectNotFound) {
		s.objects.Reindex()
		return false, fmt.Errorf("gitrepo: index the packs of %s: %w", s.root.Root(), err)
	}
	s.packs, s.indexed = current, true
	return rebuilt, nil
}

// checkoutStorage is the storer of one checkout's handle.
// It reads the checkout's refs, config and index from the checkout's own storage,
// and its objects through the object store the process shares for the checkout's common git directory.
// Its config read keeps a branch merge setting, including one naming a ref outside refs/heads/.
type checkoutStorage struct {
	*filesystem.Storage
	*filesystem.ObjectStorage
	store *objectStore
}

// prepareLookup records an object lookup.
// The first one since synced was cleared brings the index level with the packs on disk,
// and every one returns the error that gave.
// The caller holds s.mu.
func (s *objectStore) prepareLookup() error {
	s.lookedUp = true
	if !s.synced {
		s.synced = true
		_, s.syncErr = s.syncPacks()
	}
	return s.syncErr
}

// EncodedObject implements storer.EncodedObjectStorer, records the lookup and levels the index.
func (s checkoutStorage) EncodedObject(kind plumbing.ObjectType, hash plumbing.Hash) (plumbing.EncodedObject, error) {
	if err := s.store.prepareLookup(); err != nil {
		return nil, err
	}
	return s.ObjectStorage.EncodedObject(kind, hash)
}

// EncodedObjectSize implements storer.EncodedObjectStorer, records the lookup and levels the index.
func (s checkoutStorage) EncodedObjectSize(hash plumbing.Hash) (int64, error) {
	if err := s.store.prepareLookup(); err != nil {
		return 0, err
	}
	return s.ObjectStorage.EncodedObjectSize(hash)
}

// HasEncodedObject implements storer.EncodedObjectStorer, records the lookup and levels the index.
func (s checkoutStorage) HasEncodedObject(hash plumbing.Hash) error {
	if err := s.store.prepareLookup(); err != nil {
		return err
	}
	return s.ObjectStorage.HasEncodedObject(hash)
}

// IterEncodedObjects implements storer.EncodedObjectStorer, records the lookup and levels the index.
func (s checkoutStorage) IterEncodedObjects(kind plumbing.ObjectType) (storer.EncodedObjectIter, error) {
	if err := s.store.prepareLookup(); err != nil {
		return nil, err
	}
	return s.ObjectStorage.IterEncodedObjects(kind)
}

// HashesWithPrefix returns the names of the objects that start with prefix, records the lookup and levels the index.
func (s checkoutStorage) HashesWithPrefix(prefix []byte) ([]plumbing.Hash, error) {
	if err := s.store.prepareLookup(); err != nil {
		return nil, err
	}
	return s.ObjectStorage.HashesWithPrefix(prefix)
}

// Config reads the repository config, keeping a branch merge setting that names a ref outside refs/heads/.
// A missing config file reads as an empty config.
// The caller holds s.store.mu for as long as it reads the config.
func (s checkoutStorage) Config() (*config.Config, error) {
	content, err := util.ReadFile(s.Filesystem(), gitConfigFile)
	if os.IsNotExist(err) {
		return config.NewConfig(), nil
	}
	if err != nil {
		return nil, err
	}
	return s.store.decodeConfig(content)
}

// decodeConfigWithoutBranchValidation decodes a repository config without branch validation.
// A branch whose merge setting names a ref outside refs/heads/ keeps it.
// Such a setting is valid: a branch tracking a namespaced remote ref has one.
// The returned config's Raw holds every option as decoded.
func decodeConfigWithoutBranchValidation(content []byte) (*config.Config, error) {
	raw := formatconfig.New()
	if err := formatconfig.NewDecoder(bytes.NewReader(content)).Decode(raw); err != nil {
		return nil, err
	}

	validated := formatconfig.New()
	if err := formatconfig.NewDecoder(bytes.NewReader(content)).Decode(validated); err != nil {
		return nil, err
	}
	refusedMerges := map[string]plumbing.ReferenceName{}
	for _, branch := range validated.Section("branch").Subsections {
		merge := plumbing.ReferenceName(branch.Option("merge"))
		if merge != "" && !merge.IsBranch() {
			refusedMerges[branch.Name] = merge
			branch.RemoveOption("merge")
		}
	}
	var encoded bytes.Buffer
	if err := formatconfig.NewEncoder(&encoded).Encode(validated); err != nil {
		return nil, err
	}

	cfg := config.NewConfig()
	if err := cfg.Unmarshal(encoded.Bytes()); err != nil {
		return nil, err
	}
	for name, merge := range refusedMerges {
		cfg.Branches[name].Merge = merge
	}
	cfg.Raw = raw
	return cfg, nil
}

// readGoGit runs read against this Repo's go-git handle and returns its result.
// Reads of checkouts that share a common git directory run one at a time.
// A read's object lookups see the packs on disk as of its first one,
// and a read of a ref or of the config decodes no pack index.
// When read fails with plumbing.ErrObjectNotFound and the pack set changed since that first lookup,
// readGoGit runs read once more and returns that result.
// read runs whole on each attempt,
// so it must resolve everything it needs from the handle it is given and must not call another Repo method.
// A read that looks up an object restarts the wait before what the store holds is dropped;
// a read of a ref or of the config looks up no object, so it leaves a scheduled release in place.
func readGoGit[T any](r *Repo, read func(repo *git.Repository) (T, error)) (T, error) {
	var zero T

	repo, err := r.goGit()
	if err != nil {
		return zero, err
	}
	store := repo.Storer.(checkoutStorage).store

	store.mu.Lock()
	defer store.mu.Unlock()
	defer func() {
		if store.lookedUp {
			store.armIdleRelease()
		}
	}()
	store.lookedUp, store.synced, store.syncErr = false, false, nil
	result, readErr := read(repo)
	// A closure may skip an object it failed to look up and still succeed.
	if store.syncErr != nil {
		return zero, store.syncErr
	}
	if readErr == nil || !errors.Is(readErr, plumbing.ErrObjectNotFound) {
		return result, readErr
	}
	rebuilt, err := store.syncPacks()
	if err != nil {
		return zero, err
	}
	if !rebuilt {
		return result, readErr
	}
	return read(repo)
}

// packFingerprint joins the sorted (name, size) of every *.idx file under objects/pack of the common git directory root.
// A missing pack directory is not an error and yields the empty string.
func packFingerprint(root billy.Filesystem) (string, error) {
	entries, err := root.ReadDir(packDir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}

	type idxEntry struct {
		name string
		size int64
	}
	var idxFiles []idxEntry
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".idx") {
			continue
		}
		idxFiles = append(idxFiles, idxEntry{name: entry.Name(), size: entry.Size()})
	}
	sort.Slice(idxFiles, func(i, j int) bool { return idxFiles[i].name < idxFiles[j].name })

	var b strings.Builder
	for _, f := range idxFiles {
		fmt.Fprintf(&b, "%s:%d;", f.name, f.size)
	}
	return b.String(), nil
}
