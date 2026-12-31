// source.go declares the Geometry a caller passes in, the reader interfaces, and the Sources snapshot of refs.

package reportengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// Geometry holds the absolute checkout paths and branch names a report reads, all supplied by the caller.
// RecordsAnchor is the hub's anchor, relative to the root of RecordsRepo and "." for that root.
// ArchiveReads is the directory that keeps what is read from the archive tags, for later reports.
type Geometry struct {
	CodeRepo      string
	RecordsRepo   string
	RecordsAnchor string
	BoardRepo     string
	ParentBranch  string
	RecordsBranch string
	BoardBranch   string
	ArchiveReads  string
}

// Reader reads one git repository: its files and directories at a revision, and its commit log.
type Reader interface {
	FileAtRevision(rev, relPath string) ([]byte, error)
	FilesInDirAtRevision(rev, dir string) ([]string, error)
	FilesUnderDirAtRevision(rev, dir string) ([]string, error)
	SubdirsAtRevision(rev, dir string) ([]string, error)
	Log(tip string, q gitrepo.LogQuery) ([]gitrepo.LogCommit, error)
}

// CodeReader is a Reader that also reads the lines a commit replaced and the commits that wrote them.
type CodeReader interface {
	Reader
	PreImageLines(sha string) (map[string][]int, error)
	BlameLines(rev, relPath string, lines []int) (map[int]string, error)
}

// BoardReader is a Reader that also names a file's contents at a revision without reading them.
// Two revisions with one id hold the same contents,
// and a path the revision does not hold gives an error wrapping gitrepo.ErrPathNotAtRevision.
type BoardReader interface {
	Reader
	FileIDAtRevision(rev, relPath string) (string, error)
}

// Sources is one snapshot of the repositories a report reads.
// The tips and the archive tags are resolved once,
// so every later read sees the same history while runs land concurrently.
type Sources struct {
	Code CodeReader
	// Records takes and returns paths relative to the anchor of the revision read.
	Records Reader
	Board   BoardReader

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

// Open takes one snapshot of the repositories g names and returns it with a reader for each.
// The snapshot holds the tip of each branch g names, the archive tags,
// the local branches of the records repository and the time it was taken.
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
		Records:       newArchiveReads(fabricengine.NewAnchoredRecords(g.RecordsRepo, g.RecordsAnchor), g.ArchiveReads, g.RecordsAnchor, tags),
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
