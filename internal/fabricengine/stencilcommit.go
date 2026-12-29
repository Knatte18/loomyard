// stencilcommit.go holds CommitSeededStencils, which lands the files a seeding pass writes,
// and the binary label of commit subjects.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// StencilSeedResult reports the landed commit's SHA and whether a commit was made.
type StencilSeedResult struct {
	fabriclayout.MutationRecord
	SHA       string
	Committed bool
}

// CommitSeededStencils commits, under the board write lock, the files a seeding pass just wrote to one subtree.
//
// subtreeRel is the board-repo-relative, slash-separated prefix that writtenRelPaths hang off.
// subtreeDir is the absolute directory that subtreeRel names on disk, and the two must agree:
// a mismatched pair still commits correctly, but its mutation record is false.
// writtenRelPaths are relative to subtreeDir.
//
// With no writtenRelPaths it returns the zero result and takes no lock.
// It commits nothing while another file of an unfinished branch move may be uncommitted.
// It never pushes.
func CommitSeededStencils(hub, subtreeRel, subtreeDir string, writtenRelPaths []string, message string, rec *Mutations) (res StencilSeedResult, err error) {
	if len(writtenRelPaths) == 0 {
		return StencilSeedResult{}, nil
	}

	defer func() { res.Mutations = rec.Snapshot() }()

	pathspec := fabriclayout.ScopedPathspec(subtreeRel, writtenRelPaths)
	own := make([]string, len(pathspec))
	for i, file := range pathspec {
		own[i] = filepath.ToSlash(file)
	}
	boardDir := fabriclayout.BoltDir(hub)
	// The record lists the files before their commit, and none when the commit fails, so both are recorded after it.
	sha, committed, err := NewBolt(boardDir).commitBoard(nil, SyncOptions{}, boardCommit{
		message:       message,
		own:           own,
		failurePrefix: "fabricengine: commit seeded stencils: ",
		write:         func() ([]string, error) { return pathspec, nil },
	})
	if err != nil {
		return StencilSeedResult{}, err
	}

	for _, relPath := range writtenRelPaths {
		rec.Append(fabriclayout.KindFileWritten, filepath.Join(subtreeDir, relPath), "")
	}
	if committed {
		rec.Append(fabriclayout.KindCommitCreated, boardDir, sha)
	}

	return StencilSeedResult{SHA: sha, Committed: committed}, nil
}

// BinaryLabel renders the running binary for a commit subject.
// The label has the form `(<revision label> <channel> <executable path>)`.
func BinaryLabel() string {
	executable, err := os.Executable()
	if err != nil {
		executable = "unknown"
	}
	return binaryLabel(buildvcs.Running(), buildinfo.Channel, executable)
}

// binaryLabel renders the parenthesised label for an identity, a channel string and an executable path.
// An empty channel renders as `unstamped`.
func binaryLabel(id buildvcs.Identity, channel, executable string) string {
	if channel == "" {
		channel = "unstamped"
	}
	return fmt.Sprintf("(%s %s %s)", id.Label(), channel, executable)
}
