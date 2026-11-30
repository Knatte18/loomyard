package fabricengine

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/consoletitle"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// hubWorkspaceExt is the file extension of the hub workspace file.
const hubWorkspaceExt = ".code-workspace"

// hubWorkspaceLockWait is how long a regeneration waits for the hub workspace lock before it fails.
const hubWorkspaceLockWait = 5 * time.Second

// hubWorkspaceLockFileName is the hub workspace lock's file name under the hub scratch directory.
const hubWorkspaceLockFileName = "hub-workspace.lock"

// hubWorkspaceBeforeLockHook, nil in production, runs just before the hub workspace lock is taken.
// A test that sets it must not be parallel.
var hubWorkspaceBeforeLockHook func()

// HubWorkspacePath returns <hub>/<RepoName>.code-workspace, the one VS Code workspace file of the hub.
func HubWorkspacePath(l *lymcwd.Location) string {
	return filepath.Join(l.HubPath, l.RepoName+hubWorkspaceExt)
}

// BeamWorkspacePath returns <hub>/<RepoName>-<beam>.code-workspace, the workspace file of the beam pair named beam.
// It sits beside the hub's own workspace file.
func BeamWorkspacePath(l *lymcwd.Location, beam string) string {
	return filepath.Join(l.HubPath, l.RepoName+"-"+beam+hubWorkspaceExt)
}

// HubWorkspaceLockPath returns the lock file that serializes regenerations of the hub workspace file:
// <HubScratchDir(hubPath)>/hub-workspace.lock.
func HubWorkspaceLockPath(hubPath string) string {
	return filepath.Join(fabriclayout.HubScratchDir(hubPath), hubWorkspaceLockFileName)
}

// RegenerateHubWorkspace rewrites the hub workspace file and a workspace file per beam.
// The installed workspace builder builds each file from the hub's current worktrees and the pairs' origin records.
// It returns the hub file's path.
// Each file carries a title naming its workspace.
// The hub file lists the prime, the board as Bolt and every pair of the hub.
// The pairs under each beam are included, so one window shows all of the repository's code.
// A pair's folder there takes the name the installed PairFolderNamer gives its slug, else the slug itself.
// A beam's file, BeamWorkspacePath, lists the beam, its parent, Bolt and every pair whose parent is the beam.
// Each pair there is named by its slug.
// A file of a beam that is gone is removed when it carries the generated mark.
// A pair with no readable origin record is a pair of the prime, in no beam's file.
// Each file is rewritten only when its bytes change; a write or removal is recorded in rec.
// Every file's bytes are built before any is written.
// With no workspace builder installed, no workspace file is written or removed.
// When the hub has a board, the regeneration runs under the hub workspace lock:
// two callers never interleave their listing and write.
// The regeneration returns an error and writes nothing when:
// the prime cannot be resolved, the builder's check fails, the lock stays held for the wait or a file cannot be built.
// A failed write is an error too.
func RegenerateHubWorkspace(rec *Mutations, l *lymcwd.Location) (string, error) {
	return regenerateHubWorkspace(rec, l, hubWorkspaceLockWait)
}

// PairFolderNamer returns hub workspace folder names keyed by pair slug, for the hub at hubPath.
// A pair whose slug it leaves out, or maps to "", is named by its slug.
type PairFolderNamer func(hubPath string) map[string]string

var installedPairFolderNamer atomic.Pointer[PairFolderNamer]

// InstallPairFolderNamer stores namer as the process's pair folder namer.
// It returns a function that reinstates the previous one.
// With no namer installed every pair's folder in the hub workspace file is named by its slug.
func InstallPairFolderNamer(namer PairFolderNamer) (restore func()) {
	previous := installedPairFolderNamer.Swap(&namer)
	return func() { installedPairFolderNamer.Store(previous) }
}

// pairFolderNames returns the installed namer's folder names for the hub at hubPath, and nil with none installed.
func pairFolderNames(hubPath string) map[string]string {
	namer := installedPairFolderNamer.Load()
	if namer == nil {
		return nil
	}
	return (*namer)(hubPath)
}

// WorkspaceBuilder builds the bytes of the hub's workspace files, which fabric describes and writes.
// Build returns one JSON object whose first line is a bare "{":
// fabric splices a beam file's generated mark in behind that line.
type WorkspaceBuilder struct {
	// Check reads what Build needs from the prime, at its anchor path, before anything is locked or built.
	// A nil Check is skipped.
	Check func(primeAnchor string) error
	// Build returns the bytes of one workspace file.
	Build func(file fabriclayout.WorkspaceFile) ([]byte, error)
	// Written lists the anchor-relative, slash-separated paths the builder's owner writes in a worktree and git ignores.
	Written []string
}

var installedWorkspaceBuilder atomic.Pointer[WorkspaceBuilder]

// SetWorkspaceBuilder stores builder, which may be nil, as the process's workspace builder.
// It returns a function that reinstates the previous one.
func SetWorkspaceBuilder(builder *WorkspaceBuilder) (restore func()) {
	previous := installedWorkspaceBuilder.Swap(builder)
	return func() { installedWorkspaceBuilder.Store(previous) }
}

// hubWorkspaceFiles describes the hub file and then one file per beam of layout, in layout order.
// A beam whose anchor cannot be read is logged and described with an empty anchor.
func hubWorkspaceFiles(l *lymcwd.Location, prime string, layout fabriccore.HubWorkspaceLayout) ([]fabriclayout.WorkspaceFile, error) {
	primeLoc, err := lymcwd.NamedWorktree(l.HubPath, prime)
	if err != nil {
		return nil, fmt.Errorf("read the prime's anchor: %w", err)
	}
	primeAnchor := primeLoc.AnchorPath()
	files := []fabriclayout.WorkspaceFile{{
		Folders:     layout.Hub,
		Title:       workspaceWindowTitle(l.HubPath, l.RepoName),
		Anchor:      primeAnchor,
		PrimeAnchor: primeAnchor,
	}}
	for _, beam := range layout.Beams {
		file := fabriclayout.WorkspaceFile{
			Beam:        beam.Slug,
			Folders:     beam.Folders,
			Title:       workspaceWindowTitle(l.HubPath, beam.Slug),
			PrimeAnchor: primeAnchor,
		}
		if beamLoc, err := lymcwd.NamedWorktree(l.HubPath, beam.Slug); err != nil {
			logger.Warn("fabricengine: a beam's anchor could not be read, so its workspace file is built without it", "beam", beam.Slug, "error", err)
		} else {
			file.Anchor = beamLoc.AnchorPath()
		}
		files = append(files, file)
	}
	return files, nil
}

// workspaceWindowTitle returns the window title of the workspace file named after name, a repository or a beam:
// "[<shortname>] <name> workspace", or "<name> workspace" when the board at the hub records no shortname.
func workspaceWindowTitle(hubPath, name string) string {
	shortname, _ := ReadShortname(fabriclayout.BoltDir(hubPath))
	return consoletitle.Workspace(shortname, name)
}

// regenerateAfterVerb regenerates the hub workspace file at the end of a fabric verb that changed the hub's worktrees.
// A failure is logged at Warn, naming the verb and the repair, and is never returned:
// a stale file is rewritten by the next regenerating verb or prime spawn, so it never fails or rolls back the verb.
func regenerateAfterVerb(rec *Mutations, l *lymcwd.Location, verb string) {
	if _, err := RegenerateHubWorkspace(rec, l); err != nil {
		logger.Warn(`fabricengine: hub workspace regeneration failed; run "lym fabric reconcile" once the cause is fixed`, "verb", verb, "error", err)
	}
}

// regenerateHubWorkspace rewrites the hub workspace file and the beam files.
// lockWait bounds the wait for the hub workspace lock.
// A hub without a board takes no lock and lists no Bolt folder.
func regenerateHubWorkspace(rec *Mutations, l *lymcwd.Location, lockWait time.Duration) (string, error) {
	prime, err := PrimeName(l)
	if err != nil {
		return "", err
	}
	primeLoc, err := lymcwd.NamedWorktree(l.HubPath, prime)
	if err != nil {
		return "", fmt.Errorf("read the prime's anchor: %w", err)
	}
	builder := installedWorkspaceBuilder.Load()
	if builder != nil && builder.Check != nil {
		if err := builder.Check(primeLoc.AnchorPath()); err != nil {
			return "", err
		}
	}

	// The names are read before the lock is taken: the namer may take locks of its own,
	// and the hub workspace lock is a leaf lock.
	names := pairFolderNames(l.HubPath)
	if pathPresent(fabriclayout.BoltDir(l.HubPath)) {
		release, err := lockHubWorkspace(rec, l.HubPath, lockWait)
		if err != nil {
			return "", err
		}
		defer release()
	}

	layout, err := hubWorkspaceFolders(l, prime, names)
	if err != nil {
		return "", fmt.Errorf("compute workspace folders: %w", err)
	}
	files, err := hubWorkspaceFiles(l, prime, layout)
	if err != nil {
		return "", err
	}
	path := HubWorkspacePath(l)
	if builder == nil {
		return path, nil
	}

	// Every file's bytes are built before any is written, so a failed build writes nothing.
	contents := make([][]byte, len(files))
	for i, file := range files {
		content, err := builder.Build(file)
		if err != nil {
			if file.Beam == "" {
				return "", fmt.Errorf("build workspace: %w", err)
			}
			return "", fmt.Errorf("build workspace of beam %s: %w", file.Beam, err)
		}
		if file.Beam != "" {
			content = markBeamWorkspace(content)
		}
		contents[i] = content
	}

	kept := map[string]bool{}
	for i, file := range files {
		filePath := path
		if file.Beam != "" {
			kept[file.Beam] = true
			filePath = BeamWorkspacePath(l, file.Beam)
		}
		wrote, err := writeHubWorkspace(l, filePath, contents[i])
		if err != nil {
			if file.Beam == "" {
				return "", fmt.Errorf("write workspace: %w", err)
			}
			return "", fmt.Errorf("write workspace of beam %s: %w", file.Beam, err)
		}
		if wrote {
			rec.Append(fabriclayout.KindFileWritten, filePath, "")
		}
	}
	for _, slug := range layout.Unrecorded {
		kept[slug] = true
	}
	if err := removeStaleBeamWorkspaces(rec, l, kept); err != nil {
		return "", fmt.Errorf("remove stale beam workspaces: %w", err)
	}
	return path, nil
}

// markBeamWorkspace returns content with fabriclayout.BeamWorkspaceMark set to true as its first top-level key.
// content is a workspace builder's output, which opens with a bare "{" line.
func markBeamWorkspace(content []byte) []byte {
	marked := []byte("{\n  \"" + fabriclayout.BeamWorkspaceMark + "\": true,\n")
	return append(marked, bytes.TrimPrefix(content, []byte("{\n"))...)
}

// errHubWorkspaceLockHeld is the sentinel wrapped by the error when the hub workspace lock stays held past the wait.
var errHubWorkspaceLockHeld = errors.New("the hub workspace lock is held")

// lockHubWorkspace takes the hub workspace lock exclusive, waiting at most wait, and returns its release function.
// A zero wait makes one attempt.
// The scratch directory is created through an os.Root at the hub when absent.
// A lock file this call creates is recorded in rec even when the lock is not won, since the file outlives the call.
// The lock is a leaf lock: nothing else is locked while it is held.
func lockHubWorkspace(rec *Mutations, hubPath string, wait time.Duration) (func(), error) {
	lockPath := HubWorkspaceLockPath(hubPath)
	existed := pathPresent(lockPath)

	root, err := os.OpenRoot(hubPath)
	if err != nil {
		return nil, fmt.Errorf("open hub root %s: %w", hubPath, err)
	}
	defer root.Close()
	scratchRel, err := hubRel(hubPath, fabriclayout.HubScratchDir(hubPath))
	if err != nil {
		return nil, err
	}
	if err := root.MkdirAll(scratchRel, 0o755); err != nil {
		return nil, fmt.Errorf("create hub scratch dir %s: %w", scratchRel, err)
	}

	if hubWorkspaceBeforeLockHook != nil {
		hubWorkspaceBeforeLockHook()
	}
	var held *lock.FileLock
	var acquired bool
	if wait <= 0 {
		held, acquired, err = lock.TryAcquireWriteLock(lockPath)
	} else {
		held, acquired, err = lock.AcquireWriteLockWithin(lockPath, wait)
	}
	if !existed && pathPresent(lockPath) {
		rec.Append(fabriclayout.KindFileWritten, lockPath, "")
	}
	if err != nil {
		return nil, fmt.Errorf("take the hub workspace lock %s: %w", lockPath, err)
	}
	if !acquired {
		return nil, fmt.Errorf("the hub workspace lock %s is still held after %s; re-run once the other regeneration finishes: %w", lockPath, wait, errHubWorkspaceLockHeld)
	}
	return func() { _ = held.Release() }, nil
}

// hubWorkspaceFolders reads the hub's worktrees and returns the layout of its workspace files.
// The prime's folder is its anchor dir, named after its branch (its directory name when HEAD is detached);
// the board's folder is named Bolt, and names holds the hub file's folder names keyed by slug.
// A folder whose directory does not exist is left out, and a stat error other than not-exist is returned.
// A pair whose origin record cannot be read is logged at debug and listed as unrecorded.
// A pair that fails to resolve, or whose worktree is not a direct child of the hub, is skipped with a debug log;
// one half-made pair never drops the others.
func hubWorkspaceFolders(l *lymcwd.Location, primeName string, names map[string]string) (fabriccore.HubWorkspaceLayout, error) {
	var none fabriccore.HubWorkspaceLayout
	facts := fabriccore.HubWorkspaceFacts{Names: names}

	primeRoot := WorktreePath(l, primeName)
	primeLoc, err := lymcwd.NamedWorktree(l.HubPath, primeName)
	if err != nil {
		return none, fmt.Errorf("read the prime's anchor: %w", err)
	}
	primeAnchor := filepath.Join(primeRoot, primeLoc.AnchorRel)
	present, err := dirPresent(primeAnchor)
	if err != nil {
		return none, err
	}
	if present {
		primeLabel := primeName
		branch, err := readBranch(primeRoot)
		if err != nil {
			return none, err
		}
		if branch != "HEAD" {
			primeLabel = branch
		}
		folder, err := hubWorkspaceFolder(l.HubPath, primeLabel, primeAnchor)
		if err != nil {
			return none, err
		}
		facts.Prime = &folder
	}

	boardPresent, err := dirPresent(fabriclayout.BoltDir(l.HubPath))
	if err != nil {
		return none, err
	}
	if boardPresent {
		folder, err := hubWorkspaceFolder(l.HubPath, "Bolt", fabriclayout.BoltDir(l.HubPath))
		if err != nil {
			return none, err
		}
		facts.Bolt = &folder
	}

	entries, err := List(l.AnchorPath())
	if err != nil {
		return none, err
	}
	hub := filepath.Clean(l.HubPath)
	for _, entry := range entries {
		if entry.Main || entry.Prunable {
			continue
		}
		worktree := filepath.Clean(filepath.FromSlash(entry.Path))
		if filepath.Dir(worktree) != hub {
			logger.Debug("fabricengine: a warp worktree outside the hub is left out of the hub workspace", "path", worktree)
			continue
		}
		pairLocation, err := lymcwd.ResolveWorktree(worktree)
		if err != nil {
			logger.Debug("fabricengine: a warp worktree that does not resolve is left out of the hub workspace", "path", worktree, "error", err)
			continue
		}
		anchor := pairLocation.AnchorPath()
		present, err := dirPresent(anchor)
		if err != nil {
			return none, err
		}
		if !present {
			continue
		}
		slug := filepath.Base(worktree)
		folder, err := hubWorkspaceFolder(l.HubPath, slug, anchor)
		if err != nil {
			return none, err
		}
		pair := fabriccore.WorkspacePair{Slug: slug, Folder: folder}
		origin, found, err := ReadOriginFor(l, slug)
		if err != nil {
			logger.Debug("fabricengine: a pair whose origin record cannot be read is listed in the hub workspace as a pair of the prime", "slug", slug, "error", err)
			pair.Unrecorded = true
		} else if found {
			pair.Beam = origin.Beam
			pair.ParentWorktree = origin.ParentWorktree
		}
		facts.Pairs = append(facts.Pairs, pair)
	}
	return fabriccore.LayOutHubWorkspace(facts), nil
}

// hubWorkspaceFolder returns the folder entry for dir, its path relative to the hub and slash-separated.
// A filepath.Rel error is returned rather than collapsed to an empty path:
// a wrong path written into the file is worse than a failed write.
func hubWorkspaceFolder(hubPath, name, dir string) (fabriclayout.WorkspaceFolder, error) {
	rel, err := filepath.Rel(hubPath, dir)
	if err != nil {
		return fabriclayout.WorkspaceFolder{}, fmt.Errorf("relate hub %s to workspace folder %s at %s: %w", hubPath, name, dir, err)
	}
	return fabriclayout.WorkspaceFolder{Name: name, Path: filepath.ToSlash(rel)}, nil
}

// hubRel returns path expressed relative to hubPath, the form every os.Root call under the hub takes.
// It returns an error rather than degrading.
// A path that cannot be related to hubPath is a bug in the geometry derivation, not a case to write blindly.
func hubRel(hubPath, path string) (string, error) {
	rel, err := filepath.Rel(hubPath, path)
	if err != nil {
		return "", fmt.Errorf("relate %s to hub %s: %w", path, hubPath, err)
	}
	return rel, nil
}

// dirPresent reports whether dir exists; a stat error other than not-exist is returned.
func dirPresent(dir string) (bool, error) {
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("stat workspace folder %s: %w", dir, err)
	}
	return true, nil
}
