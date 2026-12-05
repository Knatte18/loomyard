// farmresults.go holds the JUnit XML file a farm attempt receives from the farm in chunks,
// and the output that takes both the run's console output and those chunks.

package gatecli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// farmResultsFile is the JUnit XML file of one farm attempt, written from the chunks the farm sends.
// The file is incomplete once a chunk does not start where the earlier ones ended.
// It is incomplete too once a chunk takes the file past farmwire.MaxResultsFileBytes.
// That chunk and every later one are dropped.
// It is not safe for concurrent use.
type farmResultsFile struct {
	// path is where the file is written.
	path string
	// dir is the temp directory the file lies in, which discard removes; empty when the caller named the file.
	dir  string
	file *os.File
	// written is the number of bytes the file holds so far.
	written    int64
	incomplete bool
	// ended says the chunk marked Last was written.
	ended bool
}

// newFarmResultsFile returns a farmResultsFile that writes callerFile.
// When callerFile is empty it writes gate.xml in a fresh temp directory.
func newFarmResultsFile(callerFile string) (*farmResultsFile, error) {
	if callerFile != "" {
		return &farmResultsFile{path: callerFile}, nil
	}
	dir, err := lymtemp.MkdirTemp("gate-pytest-")
	if err != nil {
		return nil, fmt.Errorf("make the directory for the farm's results file: %w", err)
	}
	return &farmResultsFile{path: filepath.Join(dir, junitFileName), dir: dir}, nil
}

// ReceiveResults implements gateslot.FarmResultsReceiver by writing chunk at the end of the file.
// A chunk that leaves the file incomplete is dropped and gives no error, so the run still finishes with its result.
// It returns an error only when writing the file fails.
func (f *farmResultsFile) ReceiveResults(chunk farmwire.ResultsChunk) error {
	if f.incomplete || f.ended {
		return nil
	}
	if chunk.Offset != f.written || f.written+int64(len(chunk.Data)) > farmwire.MaxResultsFileBytes {
		f.incomplete = true
		return nil
	}
	if f.file == nil {
		file, err := os.Create(f.path)
		if err != nil {
			return fmt.Errorf("create the farm's results file: %w", err)
		}
		f.file = file
	}
	if _, err := f.file.Write(chunk.Data); err != nil {
		return fmt.Errorf("write the farm's results file: %w", err)
	}
	f.written += int64(len(chunk.Data))
	if chunk.Last {
		f.ended = true
		return f.closeFile()
	}
	return nil
}

// complete reports whether the chunks made the whole file: in order from offset 0, ending in the one marked Last.
// It closes the file.
func (f *farmResultsFile) complete() bool {
	if err := f.closeFile(); err != nil {
		logger.Warn("gate test: could not close the farm's results file", "path", f.path, "cause", err)
		return false
	}
	return f.ended && !f.incomplete
}

// closeFile closes the file when it is open.
func (f *farmResultsFile) closeFile() error {
	if f.file == nil {
		return nil
	}
	err := f.file.Close()
	f.file = nil
	return err
}

// discard closes the file and removes the temp directory made for it; a file the caller named stays.
func (f *farmResultsFile) discard() {
	_ = f.closeFile()
	if f.dir == "" {
		return
	}
	if err := os.RemoveAll(f.dir); err != nil {
		logger.Warn("gate test: could not remove the farm's results directory", "dir", f.dir, "cause", err)
	}
}

// farmResultsOutput is the output of a farm run of a tier with a results file.
// The counter takes the run's console output, and the file takes its results chunks.
type farmResultsOutput struct {
	counter
	*farmResultsFile
}
