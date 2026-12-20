// farmresults.go holds the JUnit XML file and the written files a farm attempt receives from the farm in chunks.
// It also holds the output that takes the run's console output and those chunks.
// It copies the written files into the worktree.

package gatecli

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/lymnet/farmwire"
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
	dir, err := lymtemp.MkdirTemp("gate-junit-")
	if err != nil {
		return nil, fmt.Errorf("make the directory for the farm's results file: %w", err)
	}
	return &farmResultsFile{path: filepath.Join(dir, junitFileName), dir: dir}, nil
}

// ReceiveResults implements farmlisten.FarmResultsReceiver by writing chunk at the end of the file.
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

// farmWrittenFiles is the files a farm run's commands wrote in its tree, joined from the chunks the farm sends.
// A file is dropped once a chunk of it does not start where its earlier ones ended.
// It is dropped too once its chunks would take the files past farmwire.MaxWrittenBytes together.
// The zero value is ready to use. It is not safe for concurrent use.
type farmWrittenFiles struct {
	// files holds each file by the slash path its chunks name.
	files map[string]*farmWrittenFile
	// received is the number of bytes the files hold together.
	received int64
}

// farmWrittenFile is one file of farmWrittenFiles.
type farmWrittenFile struct {
	data []byte
	mode fs.FileMode
	// ended says the chunk marked Last arrived, and broken that the file is dropped.
	ended, broken bool
}

// ReceiveWritten implements farmlisten.FarmWrittenReceiver by joining chunk to the file it names.
// A chunk that breaks its file is dropped and gives no error, so the run still finishes with its result.
func (w *farmWrittenFiles) ReceiveWritten(chunk farmwire.WrittenChunk) error {
	if w.files == nil {
		w.files = map[string]*farmWrittenFile{}
	}
	file := w.files[chunk.Path]
	if file == nil {
		file = &farmWrittenFile{mode: fs.FileMode(chunk.Mode).Perm()}
		w.files[chunk.Path] = file
	}
	if file.broken || file.ended {
		return nil
	}
	if chunk.Offset != int64(len(file.data)) || w.received+int64(len(chunk.Data)) > farmwire.MaxWrittenBytes {
		file.broken = true
		return nil
	}
	file.data = append(file.data, chunk.Data...)
	w.received += int64(len(chunk.Data))
	file.ended = chunk.Last
	return nil
}

// copyBack writes each file of names, slash paths below root, that the chunks made whole into the worktree at root.
// A file the worktree already holds with the same content and executable bits is left as it is.
// It returns the names whose content or executable bits it changed, and those it dropped.
// A dropped file is one the chunks did not make whole, one whose path goes through a `.git` entry or one not written.
// A path where the worktree holds something other than a regular file is among those not written.
// The last two kinds are logged.
// No write leaves root, whatever links the worktree holds.
func (w *farmWrittenFiles) copyBack(root string, names []string) (copied, dropped []string) {
	worktree, err := os.OpenRoot(root)
	if err != nil {
		logger.Warn("gate test: could not open the worktree to copy back the files a farm run wrote", "root", root, "cause", err)
		return nil, names
	}
	defer worktree.Close()
	for _, name := range names {
		// The farm is another machine, and a write into git's own files could run its code here.
		if slices.ContainsFunc(strings.Split(name, "/"), func(part string) bool { return strings.EqualFold(part, ".git") }) {
			logger.Warn("gate test: a farm run names a file of git's own, which is not copied back", "root", root, "path", name)
			dropped = append(dropped, name)
			continue
		}
		file := w.files[name]
		if file == nil || !file.ended || file.broken {
			dropped = append(dropped, name)
			continue
		}
		changed, err := writeBackFile(worktree, filepath.FromSlash(name), file)
		if err != nil {
			logger.Warn("gate test: could not copy back a file a farm run wrote", "root", root, "path", name, "cause", err)
			dropped = append(dropped, name)
			continue
		}
		if changed {
			copied = append(copied, name)
		}
	}
	return copied, dropped
}

// writeBackFile brings the file at path in worktree to the content and executable bits of file.
// It reports whether either changed.
// It returns an error for a path that holds something other than a regular file.
// It does not open such a path, since opening a FIFO would wait for its other end.
func writeBackFile(worktree *os.Root, path string, file *farmWrittenFile) (bool, error) {
	changed := true
	if held, err := worktree.Lstat(path); err == nil {
		if !held.Mode().IsRegular() {
			return false, fmt.Errorf("%s is no regular file", path)
		}
		if content, err := worktree.ReadFile(path); err == nil && bytes.Equal(content, file.data) {
			changed = false
		}
	}
	if changed {
		if err := worktree.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return false, err
		}
		if err := worktree.WriteFile(path, file.data, file.mode); err != nil {
			return false, err
		}
	}
	held, err := worktree.Lstat(path)
	if err != nil {
		return false, err
	}
	// The other permission bits follow each machine's umask, so only the executable ones are the run's own.
	mode := held.Mode().Perm()&^0o111 | file.mode&0o111
	if mode == held.Mode().Perm() {
		return changed, nil
	}
	return true, worktree.Chmod(path, mode)
}

// copyBackWritten copies into the worktree at root the files that a farm run of tier on machine wrote in its tree.
// result names the files, and written holds those the farm sent.
// The line naming the files that changed goes to stderr and farm's log.
// A file is dropped when the farm did not send it whole, when it could not be written, or when result leaves it unnamed.
// The line naming those, with the changes result says it cannot carry, goes to stderr, farm's log and its causes.
// So does a line of its own when result says the run's written files are unknown.
// Both lines give a run on this machine as their way forward.
func copyBackWritten(farm *tierResult, stderr io.Writer, root, tier, machine string, written *farmWrittenFiles, result farmwire.RunResult) {
	copied, dropped := written.copyBack(root, result.Written)
	if len(copied) > 0 {
		line := fmt.Sprintf("gate test: %s on the farm machine %s wrote files in its tree, copied back to the worktree: %s",
			tier, machine, quotedPaths(copied))
		printLine(stderr, line)
		farm.log = append(farm.log, line+"\n"...)
	}
	wayForward := fmt.Sprintf("way forward: pass --%s %s to run the tier on this machine, which keeps the files its tests write%s",
		hostFlag, beamsetting.GateHostLocal, timedHostCaveat)
	fail := func(line string) {
		printLine(stderr, line)
		farm.log = append(farm.log, line+"\n"...)
		farm.causes = append(farm.causes, line)
	}
	if lost := lostWrites(dropped, result); lost != "" {
		fail(fmt.Sprintf("gate test: %s on the farm machine %s wrote files in its tree that the farm dropped, "+
			"so the worktree lacks what the run wrote there: %s; %s", tier, machine, lost, wayForward))
	}
	if result.WrittenUnknown {
		fail(fmt.Sprintf("gate test: %s on the farm machine %s: the farm could not list the files the run wrote in its tree, "+
			"so the worktree may lack what the run wrote there; %s", tier, machine, wayForward))
	}
}

// lostWrites names the writes of a farm run that did not reach the worktree:
// the files of dropped by name, then those result only counts.
// It returns "" when there are none.
func lostWrites(dropped []string, result farmwire.RunResult) string {
	var items []string
	if len(dropped) > 0 {
		items = append(items, quotedPaths(dropped))
	}
	switch unnamed := result.WrittenUnnamed; {
	case unnamed == 0:
	case len(dropped) > 0:
		items = append(items, fmt.Sprintf("%d more it did not name", unnamed))
	case unnamed == 1:
		items = append(items, "1 file it did not name")
	default:
		items = append(items, fmt.Sprintf("%d files it did not name", unnamed))
	}
	switch uncarried := result.WrittenUncarried; uncarried {
	case 0:
	case 1:
		items = append(items, "1 deletion or non-regular file it did not carry")
	default:
		items = append(items, fmt.Sprintf("%d deletions or non-regular files it did not carry", uncarried))
	}
	return strings.Join(items, " and ")
}

// quotedPaths returns paths as quoted strings joined by commas, so a path with a newline or comma stays one item.
func quotedPaths(paths []string) string {
	quoted := make([]string, len(paths))
	for i, path := range paths {
		quoted[i] = strconv.Quote(path)
	}
	return strings.Join(quoted, ", ")
}

// farmRunOutput is the output of a farm run of a tier.
// The counter takes the run's console output, results its results chunks and written the chunks of its written files.
type farmRunOutput struct {
	counter
	// results is the run's results file, nil for a tier with none, whose results chunks are then dropped.
	results *farmResultsFile
	written *farmWrittenFiles
}

// ReceiveResults implements farmlisten.FarmResultsReceiver.
func (o farmRunOutput) ReceiveResults(chunk farmwire.ResultsChunk) error {
	if o.results == nil {
		return nil
	}
	return o.results.ReceiveResults(chunk)
}

// ReceiveWritten implements farmlisten.FarmWrittenReceiver.
func (o farmRunOutput) ReceiveWritten(chunk farmwire.WrittenChunk) error {
	return o.written.ReceiveWritten(chunk)
}
