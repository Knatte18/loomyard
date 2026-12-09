// source.go declares the Geometry a caller passes in, the Reader interface, and the Sources snapshot of refs.

package reportengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// Geometry holds the absolute checkout paths and branch names a report reads, all supplied by the caller.
type Geometry struct {
	CodeRepo      string
	RecordsRepo   string
	BoardRepo     string
	ParentBranch  string
	RecordsBranch string
	BoardBranch   string
}

// Reader is the read set the engine uses over one git repository.
type Reader interface {
	FileAtRevision(rev, relPath string) ([]byte, error)
	FilesInDirAtRevision(rev, dir string) ([]string, error)
	FilesUnderDirAtRevision(rev, dir string) ([]string, error)
	SubdirsAtRevision(rev, dir string) ([]string, error)
	Log(tip string, q gitrepo.LogQuery) ([]gitrepo.LogCommit, error)
	PreImageLines(sha string) (map[string][]int, error)
	BlameLines(rev, relPath string, lines []int) (map[int]string, error)
}

// Sources is one snapshot of the repositories a report reads.
// The tips and the archive tags are resolved once, so every later read sees the same history while runs land concurrently.
type Sources struct {
	Code    Reader
	Records Reader
	Board   Reader

	ParentBranch  string
	RecordsBranch string
	BoardBranch   string

	ParentTip  string
	RecordsTip string
	BoardTip   string

	// Tags are the archive tags of the records repository and those only its origin holds, oldest commit first.
	Tags []gitrepo.TagRef

	// Branches are the local branches of the records repository, each resolved to its tip, sorted by name.
	Branches []gitrepo.BranchRef

	// SnapshotAt is the UTC time the snapshot was taken, after its last ref was resolved.
	SnapshotAt time.Time
}

// Open builds a reader per repository of g and takes one snapshot of their refs.
// It lists the archive tags the records repository or its origin holds, fetching the commits only origin holds.
// It then resolves each branch tip and lists the records repository's local branches.
// It stamps SnapshotAt after the last ref is resolved.
// A branch that does not resolve is an error naming it, and so is a failed read of origin's config, listing or fetch.
func Open(g Geometry) (Sources, error) {
	tags, err := fabricengine.RecordsArchiveTags(g.RecordsRepo)
	if err != nil {
		return Sources{}, fmt.Errorf("reportengine: list archive tags: %w", err)
	}
	code, records, board := gitrepo.New(g.CodeRepo), gitrepo.New(g.RecordsRepo), gitrepo.New(g.BoardRepo)

	parentTip, err := branchTip(code, g.ParentBranch)
	if err != nil {
		return Sources{}, err
	}
	recordsTip, err := branchTip(records, g.RecordsBranch)
	if err != nil {
		return Sources{}, err
	}
	boardTip, err := branchTip(board, g.BoardBranch)
	if err != nil {
		return Sources{}, err
	}
	branches, err := records.BranchRefs()
	if err != nil {
		return Sources{}, fmt.Errorf("reportengine: list records branches: %w", err)
	}

	return Sources{
		Code:          code,
		Records:       records,
		Board:         board,
		ParentBranch:  g.ParentBranch,
		RecordsBranch: g.RecordsBranch,
		BoardBranch:   g.BoardBranch,
		ParentTip:     parentTip,
		RecordsTip:    recordsTip,
		BoardTip:      boardTip,
		Tags:          tags,
		Branches:      branches,
		SnapshotAt:    time.Now().UTC(),
	}, nil
}

// branchTip resolves the local branch of repo to its commit.
func branchTip(repo *gitrepo.Repo, branch string) (string, error) {
	tip, err := repo.RefSHA("refs/heads/" + branch)
	if err != nil {
		return "", fmt.Errorf("reportengine: resolve branch %q: %w", branch, err)
	}
	return tip, nil
}
