// passagereader.go adapts heddle's stored entries into the standing text a shuttle session is launched with.

package main

import (
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// heddlePassageReader returns the reader of a session's standing text, read through renderer.
// The text is the passages appended to the session's system prompt and the entries in its engine's instruction file.
// Both hold only the entries whose condition holds at the session's anchor, in heddle's render order.
// A failed read of the passages is an error; a failed read of the file entries keeps the passages and is logged.
func heddlePassageReader(renderer heddleengine.Renderer) shuttleengine.PassageReader {
	return func(boltDir, anchor, engine, role string) (shuttleengine.Standing, error) {
		passages, err := renderer.Passages(boltDir, anchor, engine, role)
		if err != nil {
			return shuttleengine.Standing{}, err
		}
		fileEntries, err := renderer.FileEntries(boltDir, anchor, engine)
		return standingFromHeddle(passages, fileEntries, err), nil
	}
}

// standingFromHeddle converts heddle's passages and file entries into a session's standing text.
// fileEntriesErr is the error of the file-entry read.
// When it is set, the standing holds the passages and no file entries, and the error is logged:
// the passages reach the session, while the file entries serve only the launch manifest.
func standingFromHeddle(passages, fileEntries []heddleengine.Passage, fileEntriesErr error) shuttleengine.Standing {
	toShuttle := func(entries []heddleengine.Passage) []shuttleengine.Passage {
		converted := make([]shuttleengine.Passage, len(entries))
		for i, entry := range entries {
			converted[i] = shuttleengine.Passage(entry)
		}
		return converted
	}
	standing := shuttleengine.Standing{Passages: toShuttle(passages)}
	if fileEntriesErr != nil {
		logger.Warn("heddle: the file entries cannot be read, so the session launches with its passages and the launch manifest lists no heddle file entry; way forward: inspect the store with `lym heddle list`", "error", fileEntriesErr)
		return standing
	}
	standing.FileEntries = toShuttle(fileEntries)
	return standing
}
