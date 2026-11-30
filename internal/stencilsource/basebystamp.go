// basebystamp.go finds a stencil's shipped default in the board's history by the stamp of a board copy.

package stencilsource

import (
	"fmt"
	"path"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// StencilBaseByStamp returns the shipped default that the stencil named name was forked from.
// It walks the board repo's history for the stencil, newest revision first.
// It returns the contents of the first revision whose body hash equals stampHash.
// The body hash ignores the leading banner and normalises line endings to LF.
// found is false with a nil error when no revision matches.
// That happens when history was pruned, the stamp was written by hand, or the file predates its history.
// The caller must report that case explicitly, since an empty diff would read as "no upstream changes".
// rev is the matching revision's SHA, valid only when found is true.
// It mutates nothing.
func StencilBaseByStamp(hub, name, stampHash string) (base []byte, rev string, found bool, err error) {
	relPath := path.Join(fabriclayout.StencilsSubtreeRel(), stencilstore.RelPath(name))
	boardDir := fabriclayout.BoltDir(hub)

	revisions, err := fabricengine.PathRevisions(boardDir, relPath)
	if err != nil {
		return nil, "", false, fmt.Errorf("stencilsource: list revisions for %s: %w", relPath, err)
	}

	for _, sha := range revisions {
		content, held, err := fabricengine.FileAtRevision(boardDir, sha, relPath)
		if err != nil {
			return nil, "", false, fmt.Errorf("stencilsource: read %s at %s: %w", relPath, sha, err)
		}
		if held && stencilstore.BodyHash(content) == stampHash {
			return content, sha, true, nil
		}
	}

	return nil, "", false, nil
}
