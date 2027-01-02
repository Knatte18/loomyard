// runsession.go carries one granted run from its tree's tar stream to its result, and ends the runner's processes.
// It also sends back the run's results file and the files its commands wrote.

package farmserve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/gitstore"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/spawn"
)

// RunnerMode is the farm mode word that starts the runner binary on one run directory, as its PID namespace's init.
const RunnerMode = "run"

// CommandsMode is the farm mode word that starts the process that runs a run's commands.
const CommandsMode = "commands"

// runnerStartAllowance is how long a runner may take to start and ready its run directory before its commands start.
// The commands' timeout counts from their own start, so a runner slow to start still gives its result.
const runnerStartAllowance = 30 * time.Second

// junitFileName is the name of a run's JUnit results file in the run's temporary directory.
const junitFileName = "junit.xml"

// junitFilePath returns the path of the JUnit results file a run in runDir writes.
// It lies in the run's temporary directory, outside its tree, so it is no stray file of the tree.
func junitFilePath(runDir string) string {
	return filepath.Join(runDir, netdirs.FarmRunTmpName, junitFileName)
}

// writeResultsConfig writes config into the run's temporary directory, beside the JUnit file of the run in runDir.
// Each farmwire.JUnitFilePlaceholder of its text becomes that JUnit file's path.
// It returns the file's path, or a refusal for a name that is no plain base name other than the JUnit file's.
func writeResultsConfig(runDir string, config farmwire.ResultsConfig) (string, string, error) {
	if !fs.ValidPath(config.Name) || strings.ContainsAny(config.Name, `/\`) || strings.HasPrefix(config.Name, ".") || config.Name == junitFileName {
		return "", fmt.Sprintf("farm runner: the results config file is named %q; way forward: run the gate with a lym of the farm's build", config.Name), nil
	}
	file := filepath.Join(runDir, netdirs.FarmRunTmpName, config.Name)
	text := strings.ReplaceAll(config.Text, farmwire.JUnitFilePlaceholder, junitFilePath(runDir))
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		return "", "", fmt.Errorf("farmserve: write the results config file: %w", err)
	}
	return file, "", nil
}

// readRegularFile reads the file at name below root, of at most limit bytes, and returns it with its permission bits.
// It opens a regular file alone, below root:
// the run's commands own the directories there, and opening a FIFO there blocks until a writer comes.
func readRegularFile(root, name string, limit int64) ([]byte, fs.FileMode, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, 0, fmt.Errorf("farmserve: open %s: %w", root, err)
	}
	defer dir.Close()
	linked, err := dir.Lstat(name)
	if err != nil {
		return nil, 0, fmt.Errorf("farmserve: stat %s: %w", name, err)
	}
	if !linked.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("farmserve: %s is no regular file, its mode is %s", name, linked.Mode())
	}
	file, err := dir.Open(name)
	if err != nil {
		return nil, 0, fmt.Errorf("farmserve: open %s: %w", name, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, 0, fmt.Errorf("farmserve: stat %s: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("farmserve: %s is no regular file, its mode is %s", name, info.Mode())
	}
	if info.Size() > limit {
		return nil, 0, fmt.Errorf("farmserve: %s is %d bytes, over the limit of %d", name, info.Size(), limit)
	}
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(file, data); err != nil {
		return nil, 0, fmt.Errorf("farmserve: read %s: %w", name, err)
	}
	return data, info.Mode().Perm(), nil
}

// chunkPieces splits data into pieces of at most farmwire.MaxChunkBytes, in order; empty data gives one empty piece.
func chunkPieces(data []byte) [][]byte {
	var pieces [][]byte
	for offset := 0; offset < len(data); offset += farmwire.MaxChunkBytes {
		pieces = append(pieces, data[offset:min(offset+farmwire.MaxChunkBytes, len(data))])
	}
	if len(pieces) == 0 {
		pieces = append(pieces, nil)
	}
	return pieces
}

// resultsFileChunks returns the JUnit results file of the run in runDir, of at most limit bytes,
// as chunks of at most farmwire.MaxChunkBytes, the last one marked;
// an empty file gives one chunk with no data.
func resultsFileChunks(runDir string, limit int64) ([]farmwire.ResultsChunk, error) {
	data, _, err := readRegularFile(runDir, filepath.Join(netdirs.FarmRunTmpName, junitFileName), limit)
	if err != nil {
		return nil, fmt.Errorf("farmserve: read the results file: %w", err)
	}
	pieces := chunkPieces(data)
	chunks := make([]farmwire.ResultsChunk, len(pieces))
	for i, piece := range pieces {
		chunks[i] = farmwire.ResultsChunk{Offset: int64(i * farmwire.MaxChunkBytes), Data: piece, Last: i == len(pieces)-1}
	}
	return chunks, nil
}

// writtenFileChunks returns the file at the slash path below tree that a run's commands wrote, of at most limit bytes,
// as chunks of at most farmwire.MaxChunkBytes, the last one marked;
// an empty file gives one chunk with no data.
// Each chunk names path and the file's permission bits.
func writtenFileChunks(tree, path string, limit int64) ([]farmwire.WrittenChunk, error) {
	data, mode, err := readRegularFile(tree, filepath.FromSlash(path), limit)
	if err != nil {
		return nil, fmt.Errorf("farmserve: read a file the run wrote: %w", err)
	}
	pieces := chunkPieces(data)
	chunks := make([]farmwire.WrittenChunk, len(pieces))
	for i, piece := range pieces {
		chunks[i] = farmwire.WrittenChunk{
			Path: path, Mode: uint32(mode), Offset: int64(i * farmwire.MaxChunkBytes), Data: piece, Last: i == len(pieces)-1,
		}
	}
	return chunks, nil
}

// runSession is one run in its run directory. It is used for one call of run.
type runSession struct {
	dir runDir
	// launch is how the runner is started.
	launch launch
	// output takes what the runner writes to its stdout.
	output io.Writer
	// dependencies are the dependencies the run's lease names, which the runner readies the run with.
	dependencies []farmwire.Dependency
	// stores holds the caches of the run's peer, which keep the dependencies a run sends.
	stores string
	// freeMB yields the free space of the directories the run works in, the lowest where they lie in two roots.
	freeMB func() (int64, error)
	// after waits as time.After does between two readings of the free space.
	after func(time.Duration) <-chan time.Time
	// cpus reads which CPUs the run may use now.
	cpus func() farmwire.CPUs
	// busyShare reads the busy share of the time of those CPUs, for a request that asks for it.
	busyShare func(ctx context.Context) float64
	// joinShares has the run of the started runner share the farm's CPUs with the other runs, until leave is called.
	// leave returns the largest share of the CPUs the run was kept off; nil shares nothing.
	joinShares func(runner int) (leave func() float64)
	// overdueAfter waits for the runner to be overdue; nil means time.After.
	overdueAfter func(time.Duration) <-chan time.Time
	// unpack writes the stream of a whole tree into dir; nil means the tar unpack.
	unpack func(tree io.Reader, dir string) error
	// trees is the store of the caller's hub, which a request's base tree is checked out of.
	trees *treeStore
	// builds is the kept builds of the caller's hub, which a request's build key is kept under and reused from.
	builds *buildStore
	// dataFiles is the data files of the caller's hub.
	dataFiles *dataStore
	// data are the data directories the run's lease lists, which are laid out from dataFiles below the run's home.
	data []farmwire.DataDir
	// release gives up what the run holds once its directory is emptied, or once emptying it failed, as emptied says.
	release func(emptied bool)
	// sendResults sends the chunks of the run's results file to the caller; nil sends none.
	sendResults func([]farmwire.ResultsChunk)
	// sendWritten sends the chunks of one file the run's commands wrote in its tree to the caller; nil sends none.
	sendWritten func([]farmwire.WrittenChunk)
}

// run unpacks tree into the run directory, runs request there and returns the runner's result.
// It reports false when the run ended without one: its tree was not laid out, the runner gave none, or ctx ended.
// A tree that is an io.Closer is closed when ctx ends, which must end a blocked read of it.
// The run's processes are ended, its directory emptied and release called, with whether it emptied, before it returns.
// A request whose build key the hub's store keeps runs from the kept tree and skips its first command, the build.
// Otherwise the copy of the tree its build left, when the runner made one, is kept under the key.
// A build key that is no single name, or one beside no command, is dropped, so the run neither reuses nor keeps a build.
// A request that asks for the JUnit results file has it sent through sendResults once the runner gave a result.
// A file that is missing, linked, of another kind or over farmwire.MaxResultsFileBytes sends nothing and is logged.
// A result that names files the commands wrote in the tree has them sent through sendWritten, after the results file.
func (s *runSession) run(ctx context.Context, request farmwire.RunRequest, tree io.Reader) (farmwire.RunResult, bool) {
	defer func() {
		err := s.dir.empty()
		if err != nil {
			netlog.Warn("farmserve: a run directory keeps files of an ended run", "dir", s.dir.path, "err", err)
		}
		s.release(err == nil)
	}()

	if request.BuildKey != "" && (len(request.Commands) == 0 || !buildKeyPattern.MatchString(request.BuildKey)) {
		netlog.Warn("farmserve: a run's build key is dropped, since it is no single name or the run has no command", "dir", s.dir.path)
		request.BuildKey = ""
	}
	started := time.Now()
	reused, err := s.layOutTree(ctx, request, tree)
	if ctx.Err() != nil {
		return farmwire.RunResult{}, false
	}
	if err != nil {
		netlog.Warn("farmserve: a run ended before its runner", "dir", s.dir.path, "err", err)
		return farmwire.RunResult{}, false
	}
	unpacked := time.Since(started).Seconds()

	if reused {
		// The kept tree holds the build's output, so the runner runs the commands after the build and keeps nothing.
		request.Commands, request.BuildKey = request.Commands[1:], ""
	}
	result, ok := s.runCommands(ctx, request)
	// A build made while the root ran full may hold files cut short.
	if request.BuildKey != "" && !result.LowFreeSpace {
		s.keepBuild(request.BuildKey)
	}
	if ok && request.AsksForJUnitFile() && s.sendResults != nil {
		chunks, err := resultsFileChunks(s.dir.resultsParent(), farmwire.MaxResultsFileBytes)
		if err != nil {
			netlog.Warn("farmserve: a run's results file is not sent", "dir", s.dir.path, "err", err)
		} else {
			s.sendResults(chunks)
		}
	}
	if ok && len(result.Written) > 0 && s.sendWritten != nil {
		s.sendWrittenFiles(result.Written)
	}
	result.UnpackSeconds = unpacked
	result.BuildReused = reused
	return result, ok
}

// sendWrittenFiles sends the caller the files of written, slash paths below the run's tree, through sendWritten.
// It reads them in order, as the run's identity, and sends at most farmwire.MaxWrittenBytes of them together.
// A file that is missing, linked, of another kind or past that bound sends nothing and is logged.
func (s *runSession) sendWrittenFiles(written []string) {
	tree := filepath.Join(s.dir.path, netdirs.FarmRunTreeName)
	left := int64(farmwire.MaxWrittenBytes)
	for _, path := range written {
		var chunks []farmwire.WrittenChunk
		err := s.dir.peer.as.act(func() error {
			var err error
			chunks, err = writtenFileChunks(tree, path, left)
			return err
		})
		if err != nil {
			netlog.Warn("farmserve: a file a run wrote in its tree is not sent", "dir", s.dir.path, "err", err)
			continue
		}
		for _, chunk := range chunks {
			left -= int64(len(chunk.Data))
		}
		s.sendWritten(chunks)
	}
}

// keepBuild keeps the copy of the tree the run's build left under key, when the runner made one.
// Only a directory is kept, never a symlink or file in its place, since the run's user owns the run directory.
func (s *runSession) keepBuild(key string) {
	built := filepath.Join(s.dir.path, netdirs.FarmRunBuildName)
	info, err := os.Lstat(built)
	if err != nil {
		return
	}
	if !info.IsDir() {
		netlog.Debug("farmserve: a run's build entry is no directory, so it is left out of the build store", "path", built, "mode", info.Mode())
		return
	}
	s.builds.keep(key, built)
}

// layOutTree lays the request's tree out in the run directory from tree,
// and reports whether it laid it out from a build the hub's store keeps under the request's build key.
// tree opens with the dependency streams the request names, if any:
// that of the run's own language first, then each of the request's extra dependency streams in order.
// The dependencies of each are kept in the dependency cache of the stream's language.
// The data files the request sends come next and are kept in the hub's store, and the rest of tree holds the tree.
// The data directories of the run's lease are laid out below the run's home, whatever the tree is laid out from.
// With a kept build, the rest of tree is read to its end and dropped.
// Without one, a request that names a base tree is laid out from the hub's tree store, and any other as a whole tree.
// The laid-out directory becomes a repository with the request's exclude patterns,
// and the run directory is handed over to the run's identity.
func (s *runSession) layOutTree(ctx context.Context, request farmwire.RunRequest, tree io.Reader) (bool, error) {
	if closer, ok := tree.(io.Closer); ok {
		stop := context.AfterFunc(ctx, func() { _ = closer.Close() })
		defer stop()
	}
	streams := slices.Concat([]farmwire.DependencyStream{{Language: request.Toolchain.Language, Bytes: request.DependencyBytes}},
		request.ExtraDependencies)
	for _, stream := range streams {
		if stream.Bytes <= 0 {
			continue
		}
		lang, ok := languageOf(stream.Language)
		if !ok {
			return false, fmt.Errorf("keep the dependencies: %q is no language the farm runs", stream.Language)
		}
		staging := filepath.Join(s.dir.path, netdirs.FarmRunTmpName, stagedDependenciesName)
		err := s.dir.peer.as.act(func() error {
			return receiveDependencies(tree, stream.Bytes, staging, lang.dependencyCache(s.stores), stream.Language)
		})
		if err != nil {
			return false, fmt.Errorf("keep the %s dependencies: %w", stream.Language, err)
		}
	}
	if err := s.dataFiles.receive(tree, request.SentData, s.data); err != nil {
		return false, fmt.Errorf("keep the data files: %w", err)
	}
	if err := s.dataFiles.layOut(s.data, filepath.Join(s.dir.path, netdirs.FarmRunHomeName)); err != nil {
		return false, fmt.Errorf("lay out the data directories: %w", err)
	}
	dir := filepath.Join(s.dir.path, netdirs.FarmRunTreeName)
	reused := false
	if request.BuildKey != "" {
		var err error
		if reused, err = s.builds.layOut(request.BuildKey, dir); err != nil {
			return false, fmt.Errorf("lay out the kept build: %w", err)
		}
	}
	switch {
	case reused:
		// The kept build stands in for the tree the caller sent, whose data is read to its end all the same.
		if _, err := io.Copy(io.Discard, tree); err != nil {
			return false, fmt.Errorf("read the tree a kept build stands in for: %w", err)
		}
	case request.BaseTree != "":
		if err := s.layOutFromStore(request, tree, dir); err != nil {
			return false, err
		}
	default:
		unpack := s.unpack
		if unpack == nil {
			unpack = unpackTar
		}
		if err := unpack(tree, dir); err != nil {
			return false, fmt.Errorf("unpack the tree: %w", err)
		}
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	// git lets a later line win, so the info/exclude lines come last, which keeps their precedence in the caller's worktree.
	if err := gitstore.InitEmpty(ctx, dir, slices.Concat(request.ExcludesFile, request.InfoExclude)); err != nil {
		return false, err
	}
	return reused, s.dir.handOver()
}

// layOutFromStore lays the request's base tree out of the hub's tree store into dir, with the pack that opens tree.
// The result lacks the base tree's paths the request names,
// and holds the files that differ, which are the rest of tree, over what remains.
func (s *runSession) layOutFromStore(request farmwire.RunRequest, tree io.Reader, dir string) error {
	index := filepath.Join(s.dir.path, netdirs.FarmRunTmpName, checkoutIndexName)
	if err := s.trees.checkOut(tree, request.PackBytes, request.BaseTree, dir, index); err != nil {
		return fmt.Errorf("check out the base tree: %w", err)
	}
	if err := removeTreePaths(dir, request.Removed); err != nil {
		return fmt.Errorf("remove the paths the caller's worktree lacks: %w", err)
	}
	if err := unpackOver(tree, dir); err != nil {
		return fmt.Errorf("unpack the files that differ from the base tree: %w", err)
	}
	return nil
}

// runCommands runs request in a runner and returns the runner's result, with every process of the run ended.
// What the run left or found damaged in its peer's caches is dropped, and the result names the damaged file it found.
// The result also names the CPUs the run had: of those read before and after it, the reading with the fewest allowed.
// A reading that failed never stands in for one that did not.
// For a request that asks for the load, the result also holds the busy share of the time of those CPUs.
// It is the larger of the shares read before and after the run, while no process of the run is alive.
// The share of the CPUs the run was kept off counts as one more such reading.
// It reports false when ctx ended or the runner gave no result.
func (s *runSession) runCommands(ctx context.Context, request farmwire.RunRequest) (farmwire.RunResult, bool) {
	resultReader, resultWriter, err := os.Pipe()
	if err != nil {
		netlog.Warn("farmserve: a run has no pipe for its result", "err", err)
		return farmwire.RunResult{}, false
	}
	defer resultReader.Close()

	var busy float64
	if request.MeasuresLoad {
		busy = s.busyShare(ctx)
	}
	started, cpus := time.Now(), s.cpus()
	watcher := newCacheFaultWatcher(s.output, cacheMenders())
	cmd, stdin, err := s.startRunner(request, watcher, resultWriter)
	resultWriter.Close()
	if err != nil {
		netlog.Warn("farmserve: a run's runner did not start", "runner", s.launch.binary, "err", err)
		return farmwire.RunResult{}, false
	}
	leaveShares := func() float64 { return 0 }
	if s.joinShares != nil {
		leaveShares = s.joinShares(cmd.Process.Pid)
	}

	go func() {
		// The input stays open afterwards, since its end is what ends the run.
		if err := json.NewEncoder(stdin).Encode(runnerRequest{RunRequest: request, Dependencies: s.dependencies}); err != nil {
			netlog.Debug("farmserve: the runner did not take its request", "dir", s.dir.path, "err", err)
		}
	}()
	// Read from the start, so a result larger than the pipe's buffer never blocks the runner.
	encoded := make(chan []byte, 1)
	go func() {
		data, err := io.ReadAll(resultReader)
		if err != nil {
			netlog.Debug("farmserve: the result pipe was not read to its end", "dir", s.dir.path, "err", err)
		}
		encoded <- data
	}()
	exited := make(chan error, 1)
	go func() { exited <- spawn.Wait(cmd, s.runnerName()) }()
	stopSampling := make(chan struct{})
	lowSpace := make(chan bool, 1)
	go func() { lowSpace <- watchFreeSpace(stopSampling, s.freeMB, s.after) }()

	grace := time.Duration(request.GraceSeconds) * time.Second
	allowance := runnerStartAllowance + time.Duration(request.TimeoutSeconds)*time.Second + 2*grace
	waitErr := s.awaitRunner(ctx, cmd, exited, allowance)
	withheld := leaveShares()
	data := <-encoded
	close(stopSampling)
	low := <-lowSpace
	if ended := s.cpus(); ended.Allowed > 0 && (cpus.Allowed == 0 || ended.Allowed < cpus.Allowed) {
		cpus = ended
	}
	if request.MeasuresLoad {
		busy = max(busy, s.busyShare(ctx), withheld)
	}

	var result farmwire.RunResult
	resultErr := json.Unmarshal(data, &result)
	result.LowFreeSpace, result.CPUs, result.BusyShare = low, cpus, busy
	// A run cut off from its caller or its result leaves its peer's caches as damaged as any other.
	result.CacheFault = s.mendCaches(result, watcher, started)
	if ctx.Err() != nil {
		return farmwire.RunResult{}, false
	}
	if resultErr != nil {
		netlog.Warn("farmserve: a run's runner gave no result", "dir", s.dir.path, "err", errors.Join(resultErr, waitErr))
		return farmwire.RunResult{}, false
	}
	return result, true
}

// awaitRunner returns what exited yields for the runner cmd, once every process of the run has ended.
// It ends a runner that still works when ctx ends or allowance has passed.
func (s *runSession) awaitRunner(ctx context.Context, cmd *exec.Cmd, exited <-chan error, allowance time.Duration) error {
	overdueAfter := s.overdueAfter
	if overdueAfter == nil {
		overdueAfter = time.After
	}
	select {
	case err := <-exited:
		return err
	case <-ctx.Done():
	case <-overdueAfter(allowance):
		netlog.Warn("farmserve: a run's runner is overdue and is ended", "dir", s.dir.path)
	}
	return endRunner(cmd, exited)
}

// startRunner starts the runner over the run directory in its namespaces, and returns it with its input.
// The runner writes its stdout to output and gets resultWriter as its descriptor 3.
// A runner whose own user namespace the kernel refuses is started in the server's user namespace instead.
func (s *runSession) startRunner(request farmwire.RunRequest, output io.Writer, resultWriter *os.File) (*exec.Cmd, io.WriteCloser, error) {
	var cmd *exec.Cmd
	var stdin io.WriteCloser
	err := s.launch.startInNamespaces(func(nested bool) error {
		// The runner is ended by a kill of its process, so no context binds it.
		cmd = spawn.Command(context.Background(), s.launch.binary, s.launch.args(s.dir)...)
		s.launch.bind(cmd, nested)
		cmd.Stdout = output
		cmd.Stderr = os.Stderr
		if s.launch.log != nil {
			cmd.Stderr = s.launch.log
		}
		cmd.ExtraFiles = []*os.File{resultWriter}
		cmd.WaitDelay = request.PipeWaitDelay
		var err error
		if stdin, err = cmd.StdinPipe(); err != nil {
			return err
		}
		return spawn.Start(cmd, s.runnerName())
	})
	return cmd, stdin, err
}

// runnerName names the run's runner in the lines about its process.
func (s *runSession) runnerName() string {
	return "runner of the run in " + s.dir.path
}

// refusesUserNamespace reports whether err is a process start's answer to a refused new user namespace.
// The causes are a host policy, an exhausted limit, or a namespace nesting too deep.
func refusesUserNamespace(err error) bool {
	return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EINVAL)
}

// endRunner kills the runner, which is the init of its PID namespace, so every process in that namespace ends.
// It returns what waiting for the runner returned, once exited yields it.
// The kernel finishes the init's exit only once every other process of the namespace is gone,
// so the namespace is empty when it returns.
func endRunner(cmd *exec.Cmd, exited <-chan error) error {
	if err := cmd.Process.Kill(); err != nil {
		netlog.Debug("farmserve: a runner was not killed", "pid", cmd.Process.Pid, "err", err)
	}
	return <-exited
}
