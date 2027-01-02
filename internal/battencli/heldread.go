// heldread.go keeps what the overview read between its redraws,
// so a redraw that only moves the clocks opens no file.

package battencli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// overviewRefresh is how long the overview draws one read of a source before it reads the source again.
const overviewRefresh = 30 * time.Second

// fileMark is what tells two versions of a file apart without opening it; the zero value is an absent file.
type fileMark struct {
	modified int64
	size     int64
}

// fileMarksOf returns the mark of each of files, in order.
// A file that cannot be examined is marked as absent.
func fileMarksOf(files []string) []fileMark {
	marks := make([]fileMark, len(files))
	for i, file := range files {
		if info, err := os.Stat(file); err == nil {
			marks[i] = fileMark{modified: info.ModTime().UnixNano(), size: info.Size()}
		}
	}
	return marks
}

// heldRead is the last good read of one source.
// The zero value holds none.
// It is not safe for concurrent use.
type heldRead[T any] struct {
	held   bool
	readAt time.Time
	marks  []fileMark
	value  T
}

// get returns the held value while every one of files is unchanged and the refresh interval has not passed at now.
// Otherwise it returns what read answers, and holds it unless read fails.
// files are the same at every call.
func (h *heldRead[T]) get(now time.Time, files []string, read func() (T, error)) (T, error) {
	// A write during the read leaves the marks behind the file, so the next call reads it again.
	marks := fileMarksOf(files)
	if h.held && now.Sub(h.readAt) < overviewRefresh && slices.Equal(marks, h.marks) {
		return h.value, nil
	}
	value, err := read()
	if err != nil {
		*h = heldRead[T]{}
		return value, err
	}
	*h = heldRead[T]{held: true, readAt: now, marks: marks, value: value}
	return value, nil
}

// heldFor returns the held read of slug in reads, creating it on first use.
func heldFor[T any](reads map[string]*heldRead[T], slug string) *heldRead[T] {
	held, ok := reads[slug]
	if !ok {
		held = &heldRead[T]{}
		reads[slug] = held
	}
	return held
}

// heldDobbyView builds the View of a dobby for a window that is redrawn often.
// It reads the dobby's runs again when the dobby's state or listing record, the board or the pause record changes,
// and the board and the pause record each when its own file changes.
// It also reads each again once the refresh interval has passed.
// A change none of these files tells of shows at the next such read, such as:
// a dobby that died, a driver's lock, a changed config, a run another dobby drives or a run's own seed or status.
// It is not safe for concurrent use.
type heldDobbyView struct {
	reader *DobbyViewReader
	runs   heldRead[dobbyRunsRead]
	board  heldRead[dobbyBoardRead]
	pauses heldRead[pauserecord.Record]
}

// read builds the View at now.
func (v *heldDobbyView) read(now time.Time) (dobbyengine.View, error) {
	geom := v.reader.geom
	boardFile := filepath.Join(geom.BoardDir, boardengine.BoardFileRel())
	// Runs built from their files draw on the board and the pause record too.
	runsFiles := []string{geom.StatePath, geom.ListingPath, boardFile, v.reader.pauseRecord}
	runs, err := v.runs.get(now, runsFiles, func() (dobbyRunsRead, error) {
		v.reader.parents.ForgetBoardAnswers()
		return v.reader.readRuns(now)
	})
	if err != nil {
		return dobbyengine.View{}, err
	}
	board, err := v.board.get(now, []string{boardFile}, func() (dobbyBoardRead, error) {
		v.reader.parents.ForgetBoardAnswers()
		return v.reader.readBoard()
	})
	if err != nil {
		return dobbyengine.View{}, err
	}
	// A read without the hub's run slots is drawn but not held, so the next redraw tries them again.
	if board.hub == nil {
		v.board = heldRead[dobbyBoardRead]{}
	}
	pauses, err := v.pauses.get(now, []string{v.reader.pauseRecord}, func() (pauserecord.Record, error) {
		return pauserecord.Read(v.reader.pauseRecord)
	})
	if err != nil {
		return dobbyengine.View{}, fmt.Errorf("read the pause record: %w", err)
	}
	return v.reader.viewOf(runs, board, pauses, now), nil
}
