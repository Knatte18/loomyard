// `farmresults.go` holds the results file and the written files a farm attempt receives from the farm in chunks.
// It also holds `farmRunOutput`, which takes the run's console output and those chunks.
// It copies the written files into the worktree.

package gatecli

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/lymnet/farmwire"
)

// farmResultsFile is the results file of one farm attempt, written from the chunks the farm sends.
// It holds JUnit XML, or TRX documents joined one after another.
// It is incomplete once a chunk does not start where the earlier ones ended,
// or once a chunk would take it past the maximum size of a results file.
// That chunk and every later one are dropped.
// It is not safe for concurrent use.
type farmResultsFile struct {
	path string
	// dir is the temp directory the file lies in, removed when the file is discarded.
	// It is empty when a path was given at creation.
	dir  string
	file *os.File
	// written is the number of bytes the file holds so far.
	written    int64
	incomplete bool
	// ended says the chunk flagged as the last one was written.
	ended bool
}

// newFarmResultsFile returns a farmResultsFile that writes callerFile.
// When callerFile is empty it writes `gate.xml` in a fresh temp directory.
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

// ReceiveResults writes chunk at the end of the file.
// A chunk that leaves the file incomplete is dropped without an error.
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

// complete reports whether the chunks made the whole file:
// in order from offset 0, ending with a chunk flagged as the last one.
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

// discard closes the file and removes the temp directory made for it, if any.
// A file whose path was given at creation stays.
func (f *farmResultsFile) discard() {
	_ = f.closeFile()
	if f.dir == "" {
		return
	}
	if err := os.RemoveAll(f.dir); err != nil {
		logger.Warn("gate test: could not remove the farm's results directory", "dir", f.dir, "cause", err)
	}
}

// farmWrittenFiles holds the files a farm run's commands wrote in its tree, joined from the chunks the farm sends.
// A file is dropped once a chunk of it does not start where its earlier ones ended.
// A file is also dropped once its chunks would take all the files together past the maximum size of written files.
// The zero value is ready to use.
// It is not safe for concurrent use.
type farmWrittenFiles struct {
	// files holds each file by the slash path its chunks name.
	files map[string]*farmWrittenFile
	// received is the number of bytes the files hold together.
	received int64
}

// farmWrittenFile is a file a farm run wrote, holding the bytes received for it so far.
type farmWrittenFile struct {
	data []byte
	mode fs.FileMode
	// ended says the chunk flagged as the last one arrived.
	// broken says the file is dropped.
	ended, broken bool
}

// ReceiveWritten joins chunk to the file it names.
// A chunk that breaks its file is dropped without an error.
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
// It returns the names it changed in content or executable bits, those refused, those kept as secret and those dropped.
// A file named in keptHome is never written and is held back as secret, since the worktree's own has no other copy.
// Any other file whose name could run code on this machine is refused.
// A file is dropped when the chunks did not make it whole, or when it cannot be written:
// for example a path holding something other than a regular file.
// Refused paths and failed writes are logged.
// No write leaves root, whatever links the worktree holds.
func (w *farmWrittenFiles) copyBack(root string, names, keptHome []string) (copied, refused, secret, dropped []string) {
	worktree, err := os.OpenRoot(root)
	if err != nil {
		logger.Warn("gate test: could not open the worktree to copy back the files a farm run wrote", "root", root, "cause", err)
		return nil, nil, nil, names
	}
	defer worktree.Close()
	for _, name := range names {
		if slices.Contains(keptHome, name) {
			secret = append(secret, name)
			continue
		}
		if mayRunHere(name) {
			logger.Warn("gate test: a farm run names a file that could run code here, which is not copied back", "root", root, "path", name)
			refused = append(refused, name)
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
	return copied, refused, secret, dropped
}

// mayRunHere reports whether a file named name, a slash path below the worktree, could run code on this machine.
// A name that is not a clean local path may reach any file, so it is taken to.
// So is a hidden file or one in a hidden directory, such as git's own files or an agent's settings.
// So is a source, runner, build, project or test configuration file of any language lym knows, in any letter case.
// A source or runner file in one of its language's fixture directories is none, since tests only read it.
func mayRunHere(name string) bool {
	if path.Clean(name) != name || !filepath.IsLocal(filepath.FromSlash(name)) {
		return true
	}
	parts := strings.Split(name, "/")
	if slices.ContainsFunc(parts, func(part string) bool { return strings.HasPrefix(part, ".") }) {
		return true
	}
	base, dirs := parts[len(parts)-1], parts[:len(parts)-1]
	lower := strings.ToLower(base)
	extension := path.Ext(lower)
	return slices.ContainsFunc(langtable.Shipped().Rows(), func(row langtable.Row) bool {
		configuration := slices.Concat(row.Files.BuildConfig.BaseNames, row.Files.WorkspaceFiles)
		if row.IsBuildConfig(lower) || slices.ContainsFunc(configuration, func(file string) bool { return strings.EqualFold(file, base) }) {
			return true
		}
		return slices.Contains(slices.Concat(row.Files.SourceExtensions, row.Files.RunnerExtensions), extension) &&
			!slices.ContainsFunc(dirs, func(dir string) bool { return slices.Contains(row.Files.FixtureDirs, dir) })
	})
}

// writeBackFile brings the file at path in worktree to the content and executable bits of file.
// It reports whether either changed.
// A path holding something other than a regular file is not written.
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
// A file that could run code on this machine is refused.
// The line naming those goes to stderr, farm's log and its causes.
// A file named in keptHome, the uncommitted secret files this machine did not send, is not copied back.
// A line of its own naming those goes to the same three, with a run on this machine as its way forward.
// A file is dropped when the farm did not send it whole, when it could not be written, or when result leaves it unnamed.
// The line naming those, with the changes result says it cannot carry, goes to stderr, farm's log and its causes.
// So does a line of its own when result says the run's written files are unknown.
// Each of the other lines gives the ways to do without files a farm run writes as its way forward.
func copyBackWritten(farm *tierResult, stderr io.Writer, root, tier, machine string, written *farmWrittenFiles, result farmwire.RunResult, keptHome []string) {
	copied, refused, secret, dropped := written.copyBack(root, result.Written, keptHome)
	if len(copied) > 0 {
		line := fmt.Sprintf("gate test: %s on the farm machine %s wrote files in its tree, copied back to the worktree: %s",
			tier, machine, quotedPaths(copied))
		printLine(stderr, line)
		farm.log = append(farm.log, line+"\n"...)
	}
	const wayForward = "way forward: have the tests write outside the tree, or make those files in the worktree without a gate call, then re-run the same command"
	fail := func(line string) {
		printLine(stderr, line)
		farm.log = append(farm.log, line+"\n"...)
		farm.causes = append(farm.causes, line)
	}
	if len(refused) > 0 {
		fail(fmt.Sprintf("gate test: %s on the farm machine %s wrote files that could run code on this machine, "+
			"which are not copied back to the worktree: %s; %s", tier, machine, quotedPaths(refused), wayForward))
	}
	if len(secret) > 0 {
		fail(fmt.Sprintf("gate test: %s on the farm machine %s wrote files that this machine kept home as uncommitted secret files, "+
			"so yours stay as they are and the farm's are not copied back: %s; way forward: run the tier here with --%s %s",
			tier, machine, quotedPaths(secret), hostFlag, beamsetting.GateHostLocal))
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
	// watched takes the console output in the counter's place, and passes it on to the counter.
	watched io.Writer
	// results is the run's results file, nil for a run that asked for none, whose results chunks are then dropped.
	results *farmResultsFile
	written *farmWrittenFiles
}

// Write implements io.Writer.
func (o farmRunOutput) Write(p []byte) (int, error) {
	return o.watched.Write(p)
}

// ReceiveResults passes chunk to the results file, or drops it when there is none.
func (o farmRunOutput) ReceiveResults(chunk farmwire.ResultsChunk) error {
	if o.results == nil {
		return nil
	}
	return o.results.ReceiveResults(chunk)
}

// ReceiveWritten passes chunk to the written files.
func (o farmRunOutput) ReceiveWritten(chunk farmwire.WrittenChunk) error {
	return o.written.ReceiveWritten(chunk)
}
