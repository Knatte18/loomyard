// boardcommit.go commits the files a board write left changed in the board checkout.

package boardengine

import (
	"slices"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

// boardWriteCommitMessage is the message of the commit a board write makes of the board's files.
const boardWriteCommitMessage = "board write"

// commitBoardFiles commits every file of the board that holds an uncommitted change.
// Those are the files the write saved, moved, removed or rendered, and any an earlier write left uncommitted.
// The caller must hold the board write lock.
// A failed commit is logged and fails no write, since board.json already holds it;
// the next board write or sync commits the files.
func (b *Board) commitBoardFiles() {
	bolt := fabricengine.NewBolt(b.boardPath)
	changed, err := bolt.UncommittedFiles()
	if err == nil {
		owned := slices.DeleteFunc(changed, func(path string) bool { return !(FabricReplay{}).Claims(path) })
		_, _, err = bolt.CommitPathsHeld(boardWriteCommitMessage, owned)
	}
	if err != nil {
		logger.Warn("boardengine: the board write is saved, but committing its files failed; the next board write or sync commits them",
			"path", b.boardPath, "cause", err)
	}
}
