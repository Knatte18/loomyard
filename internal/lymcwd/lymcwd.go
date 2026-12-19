// Package lymcwd is the entry gate for lym commands.
// It resolves a working directory to the coordinates of a legal lym worktree, or reports why the directory is not one.
// It exposes typed accessors for the paths every caller derives from that Location,
// so no other package recomputes geometry from raw os.Getwd or git --show-toplevel calls.
// WithCwd and CwdFrom carry a working directory through a context.Context instead of the process cwd.
// The value they carry is always absolute.
//
// # The hub suffix
//
// `-LYMHUB` is the only hub container suffix; no code parses, trims or recognises the older `-HUB`.
// The suffix is declared twice on purpose:
// this package's private hubSuffix derives RepoName, and internal/fabriclayout's exported HubSuffix backs HubPath.
// Both change together, with the geometryTokenOwners row of TestEnforcement_GeometryLiterals as the third site.
// Hub discovery ignores the name:
// the hub is the worktree root's parent, and looksLikeHub checks its structure.
// A hub that still carries the older suffix therefore resolves, but its display-only RepoName degrades.
// The refusal of a worktree with no recorded anchor is off there too, since the prime's name is derived from the suffix.
// Such a hub is never renamed in place.
// The tmux socket key is bound to the hub's absolute path.
// An operator removes the old container by hand and re-clones; `clone --reset` resolves the new suffix only.
package lymcwd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// Location and geometry constants name directories and files for lym configuration and fabric, board and hub geometry.
// All path construction must use these constants, never inline string literals.
const (
	// hubSuffix is the suffix appended to a repo name to form the hub container directory
	// (e.g. "loomyard" → "loomyard-LYMHUB").
	// RepoName derives from it.
	// HubPath is exported from internal/fabricengine, which declares its own copy of this literal.
	hubSuffix = "-LYMHUB"
)

// ErrNotAGitRepo is returned when a directory is not within a git repository.
var ErrNotAGitRepo = errors.New("not a git repository")

// ErrAnchorNotRecorded is returned when a worktree on disk records no anchor.
// It applies only while its hub's prime records a subdirectory anchor.
// Such a worktree is still being made, or lost its marker, and its root is never its anchor.
var ErrAnchorNotRecorded = errors.New("worktree records no lym anchor")

// ErrRecordsSiblingMissing is returned beside ErrAnchorNotRecorded when the worktree has no records sibling directory.
// Such a pair is still being made, its creation died, or its records worktree was deleted.
var ErrRecordsSiblingMissing = errors.New("the worktree's records sibling is missing")

// Location represents the resolved coordinates of a legal lym worktree.
// It records the repo name, the hub path, the worktree name within that hub, and the anchor subpath in AnchorRel.
// It stores neither the cwd nor the worktree path, since both derive from the other fields.
// Under the strict cwd gate, the cwd equals AnchorPath() after a successful resolve.
// The worktree path is always a direct child of HubPath.
type Location struct {
	RepoName     string
	HubPath      string
	WorktreeName string
	AnchorRel    string
}

// WorktreePath returns the path to this worktree: a direct child of the hub named WorktreeName.
func (l *Location) WorktreePath() string {
	return filepath.Join(l.HubPath, l.WorktreeName)
}

// AnchorPath returns the path to the anchored subpath lym operates at within this worktree.
func (l *Location) AnchorPath() string {
	return filepath.Join(l.WorktreePath(), l.AnchorRel)
}

// Getwd returns the current working directory.
//
// It wraps os.Getwd. Code outside cmd/lym/main.go calls this instead of os.Getwd.
// It returns an error if the current directory cannot be determined.
func Getwd() (string, error) {
	return os.Getwd()
}

// Resolve builds a Location from cwd.
// It finds the worktree root in-process and reads the recorded .lym-anchor marker for AnchorRel.
// It then requires cwd to equal the anchored directory exactly.
//
// AnchorRel defaults to "." when no anchor is recorded and the hub's prime records none below its root.
// Resolve does not check for _lym/; internal/configengine checks it.
//
// It returns the Location on success.
// It returns ErrNotAGitRepo when cwd is outside a git repo.
// It returns ErrAnchorNotRecorded when the worktree records no anchor and the hub's prime records a subdirectory one.
// It returns an *AnchorGateError, which wraps ErrCwdOutsideAnchor, when cwd is not exactly the anchored directory.
func Resolve(cwd string) (*Location, error) {
	return resolveCore(cwd, true)
}

// ResolveWorktree builds a Location like Resolve, without the cwd gate.
//
// It serves callers that hold a worktree root rather than an acting cwd, for whom the gate would fire wrongly.
// Only Resolve applies the gate; layout construction above a subpath anchor does not need it.
func ResolveWorktree(worktreeRoot string) (*Location, error) {
	return resolveCore(worktreeRoot, false)
}

// NamedWorktree builds the Location of the worktree called name in the hub at hubPath.
// AnchorRel is that worktree's own recorded anchor, with the hub-wide fallback and then "." when none is recorded.
// It applies no cwd gate, spawns no git, and needs neither the worktree nor its records sibling to exist.
// It is how code outside this package gets the Location of a worktree other than the acting one.
func NamedWorktree(hubPath, name string) (*Location, error) {
	anchorRel, err := anchorRelOrRoot(hubPath, name)
	if err != nil {
		return nil, err
	}
	return &Location{
		RepoName:     strings.TrimSuffix(filepath.Base(hubPath), hubSuffix),
		HubPath:      hubPath,
		WorktreeName: name,
		AnchorRel:    anchorRel,
	}, nil
}

// ResolveForCleanup builds a Location like ResolveWorktree, for a caller that reports or removes a pair.
// A worktree with no records sibling resolves too, anchored at its root, so that such a pair can be listed and removed.
// A removal writes under that root, so one without force may refuse the worktree as dirty.
func ResolveForCleanup(worktreeRoot string) (*Location, error) {
	location, err := ResolveWorktree(worktreeRoot)
	if !errors.Is(err, ErrRecordsSiblingMissing) {
		return location, err
	}
	return NamedWorktree(filepath.Dir(worktreeRoot), filepath.Base(worktreeRoot))
}

// NamedWorktreeForWrite builds a worktree's Location for a caller that writes under its anchor.
// The hub is at hubPath, and name is the worktree's name in it.
// It refuses a worktree on disk with no anchor, with ErrAnchorNotRecorded, on a subdirectory-anchored hub.
// A worktree with no directory gets its recorded anchor, or "." when none is recorded.
// It applies no cwd gate and spawns no git.
func NamedWorktreeForWrite(hubPath, name string) (*Location, error) {
	info, err := os.Stat(filepath.Join(hubPath, name))
	if errors.Is(err, fs.ErrNotExist) {
		return NamedWorktree(hubPath, name)
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return NamedWorktree(hubPath, name)
	}
	anchorRel, err := madeWorktreeAnchorRel(hubPath, name)
	if err != nil {
		return nil, err
	}
	return &Location{
		RepoName:     strings.TrimSuffix(filepath.Base(hubPath), hubSuffix),
		HubPath:      hubPath,
		WorktreeName: name,
		AnchorRel:    anchorRel,
	}, nil
}

// resolveCore is the shared body behind Resolve and ResolveWorktree.
// It finds the worktree root and reads the worktree's recorded anchor for AnchorRel.
// It applies the strict cwd gate when applyGate is set.
// applyGate is true only for Resolve, whose input is the acting cwd.
// ResolveWorktree passes false, because its input is a worktree root rather than an acting cwd,
// and it must never be gated against itself.
func resolveCore(cwd string, applyGate bool) (*Location, error) {
	workTreeRoot, err := gitWorktreeRoot(cwd)
	if err != nil {
		return nil, err
	}

	hubPath := filepath.Dir(workTreeRoot)
	anchorRel, err := madeWorktreeAnchorRel(hubPath, filepath.Base(workTreeRoot))
	if err != nil {
		return nil, err
	}

	return buildLocation(cwd, workTreeRoot, hubPath, anchorRel, applyGate)
}

// ResolveWithin builds the Location of the worktree whose anchored directory or records sibling holds cwd.
// It serves a verb that a session runs from wherever its harness has moved the working directory.
// Such a verb only reads, or rewrites only files its caller names.
// An example is a directory in the records sibling, where the strict cwd gate of Resolve refuses.
// A cwd anywhere in a records sibling resolves to the Location of the worktree that sibling belongs to.
//
// It returns ErrNotAGitRepo when cwd is outside a git repo.
// It returns ErrCwdOutsideAnchor when cwd lies in a worktree but outside its anchored directory.
// That error names the anchored directory.
// It returns ErrAnchorNotRecorded when the worktree records no anchor and the hub's prime records a subdirectory one.
func ResolveWithin(cwd string) (*Location, error) {
	return resolveTolerant(cwd, true)
}

// ResolveInside builds the Location of the worktree that holds cwd, or whose records sibling holds it.
// It accepts every directory of the worktree, one above or beside a subdirectory anchor included.
// It serves a verb that only reads lym's records and takes no path from its caller,
// so its answer is the same wherever in the worktree the caller stands.
//
// It returns ErrNotAGitRepo when cwd is outside a git repo.
// It returns ErrAnchorNotRecorded when the worktree records no anchor and the hub's prime records a subdirectory one.
func ResolveInside(cwd string) (*Location, error) {
	return resolveTolerant(cwd, false)
}

// resolveTolerant builds the Location of the worktree that holds cwd, or whose records sibling holds it.
// When withinAnchor is set, a cwd in the worktree itself must lie at or below the anchored directory.
func resolveTolerant(cwd string, withinAnchor bool) (*Location, error) {
	workTreeRoot, err := gitWorktreeRoot(cwd)
	if err != nil {
		return nil, err
	}

	hubPath := filepath.Dir(workTreeRoot)
	ownerName, inRecordsSibling := ownerOfRecordsSibling(hubPath, filepath.Base(workTreeRoot))
	anchorRel, err := madeWorktreeAnchorRel(hubPath, ownerName)
	if err != nil {
		return nil, err
	}

	ownerRoot := filepath.Join(hubPath, ownerName)
	if withinAnchor && !inRecordsSibling {
		if err := checkCwdWithinAnchor(filepath.Clean(cwd), anchorRel, ownerRoot); err != nil {
			return nil, err
		}
	}
	return buildLocation(cwd, ownerRoot, hubPath, anchorRel, false)
}

// ownerOfRecordsSibling returns the name of the worktree whose records sibling is the worktree called name in hubPath.
// It also reports whether name is such a records sibling.
// A name that ends in the records-sibling suffix with no worktree of the trimmed name beside it is not a records sibling.
// Such a name comes back unchanged.
func ownerOfRecordsSibling(hubPath, name string) (string, bool) {
	owner, hasSuffix := strings.CutSuffix(name, weftname.Suffix)
	if !hasSuffix || owner == "" {
		return name, false
	}
	info, err := os.Stat(filepath.Join(hubPath, owner))
	if err != nil || !info.IsDir() {
		return name, false
	}
	return owner, true
}

// anchorRelOrRoot returns the recorded anchor of the worktree called name in hubPath, or "." when none is recorded.
// The fallback is never a path derived from cwd:
// a cwd-dependent value would make Location lie.
// _lym would resolve to a different place depending on where the user stood.
func anchorRelOrRoot(hubPath, name string) (string, error) {
	anchor, found, err := readRecordedAnchor(hubPath, name)
	if err != nil {
		return "", err
	}
	if !found {
		return ".", nil
	}
	return anchor, nil
}

// madeWorktreeAnchorRel returns the recorded anchor of the worktree called name in hubPath, which exists on disk.
// With none recorded it returns ".", unless the hub's prime is another worktree and records an anchor below its root:
// then it returns ErrAnchorNotRecorded, naming the missing marker and the prime's anchor.
// A worktree in the moment between its checkout and its marker's write is such a case.
// A "." there would place every lym file at the root of a worktree whose anchor is a subdirectory.
// A hub mid-clone, whose prime records nothing yet, and a repository that is no hub still fall back to ".".
// The hub's Bolt checkout and a records sibling have no marker of their own, so both get "." too.
// With no records sibling directory the error also wraps ErrRecordsSiblingMissing.
func madeWorktreeAnchorRel(hubPath, name string) (string, error) {
	anchor, found, err := readRecordedAnchor(hubPath, name)
	if err != nil {
		return "", err
	}
	if found {
		return anchor, nil
	}
	prime := strings.TrimSuffix(filepath.Base(hubPath), hubSuffix)
	if name == prime || name == BoltDirName || strings.HasSuffix(name, weftname.Suffix) {
		return ".", nil
	}
	primeAnchor, primeFound, err := readRecordedAnchor(hubPath, prime)
	if err != nil {
		return "", err
	}
	if !primeFound || primeAnchor == "." {
		return ".", nil
	}
	sibling := weftname.SiblingPath(hubPath, name)
	root := filepath.Join(hubPath, name)
	if _, err := os.Stat(sibling); errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%w: %w: %s does not exist, and the hub's prime %s anchors at %s, so the root of %s is no anchor; "+
			"a worktree being made gets it within a moment, so run the command again; "+
			"one whose records worktree was deleted gets it back with `lym fabric reconcile`; "+
			"one whose creation died is removed with `lym fabric remove --force %s`, which discards its uncommitted files",
			ErrAnchorNotRecorded, ErrRecordsSiblingMissing, sibling, prime, primeAnchor, root, name)
	}
	marker := filepath.Join(sibling, AnchorFileName)
	state := "absent"
	if _, err := os.Stat(marker); err == nil {
		state = "empty"
	}
	return "", fmt.Errorf("%w: %s is %s, and the hub's prime %s anchors at %s, so the root of %s is no anchor; "+
		"a worktree being made gets its marker within a moment, so run the command again; "+
		"a worktree made in full with none needs its anchor written into %s and committed there with `git -C %s`",
		ErrAnchorNotRecorded, marker, state, prime, primeAnchor, root, marker, sibling)
}

// MainWorktreeRoot returns the root of the main worktree of the git repository that holds dir.
// For a linked worktree it is the worktree whose `.git` directory holds the repository's objects and refs;
// for a main worktree it is that worktree's own root.
// It serves a caller in a linked worktree made outside every hub, which finds the hub of its repository this way.
// It returns ErrNotAGitRepo when dir is in no git repository, or the repository has no main worktree, as a bare one.
func MainWorktreeRoot(dir string) (string, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", ErrNotAGitRepo
	}
	_, geometry, err := dotgit.FindRoot(resolved)
	if err != nil || filepath.Base(geometry.CommonDir) != ".git" {
		return "", ErrNotAGitRepo
	}
	return filepath.Dir(geometry.CommonDir), nil
}

// gitWorktreeRoot finds the worktree root at or above cwd in-process, as `git rev-parse --show-toplevel` does.
// It resolves the symlinks in cwd first, so the walk climbs the real parent directories.
// A cwd reached through a symlinked path then gets the same hub path and reed socket key as through its real path.
// Any failure returns the bare ErrNotAGitRepo sentinel.
// That covers a missing cwd, a pruned worktree, and a gitfile naming a missing git dir.
// It is returned unwrapped, so callers that pin the exact error text still see ErrNotAGitRepo.
func gitWorktreeRoot(cwd string) (string, error) {
	resolved, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", ErrNotAGitRepo
	}
	workTreeRoot, _, err := dotgit.FindRoot(resolved)
	if err != nil {
		return "", ErrNotAGitRepo
	}
	return workTreeRoot, nil
}

// buildLocation assembles the Location from its resolved parts.
// When applyGate is set, it applies the strict cwd gate before returning.
func buildLocation(cwd, workTreeRoot, hubPath, anchorRel string, applyGate bool) (*Location, error) {
	if applyGate {
		if err := checkCwdAnchorGate(filepath.Clean(cwd), anchorRel, workTreeRoot); err != nil {
			return nil, err
		}
	}

	return &Location{
		RepoName:     strings.TrimSuffix(filepath.Base(hubPath), hubSuffix),
		HubPath:      hubPath,
		WorktreeName: filepath.Base(workTreeRoot),
		AnchorRel:    anchorRel,
	}, nil
}
