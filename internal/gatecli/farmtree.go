// farmtree.go reads what a farm attempt sends of the caller's git worktree:
// its files without the uncommitted secret ones, its toolchain and the dependencies the farm lacks.

package gatecli

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/secretpath"
	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
)

// farmTree is the caller's worktree as a farm attempt sends it.
type farmTree interface {
	// Identity returns the worktree's commit and whether it holds uncommitted changes.
	Identity() (buildvcs.Identity, error)
	// Excludes returns the patterns of the worktree's `info/exclude` and of its `core.excludesFile`.
	Excludes() (info, global []string, err error)
	// KeptHome returns the slash paths of the files that never travel:
	// those with a secret's name that the worktree's commit lacks and git does not ignore.
	// A worktreeStaysLocal error says why no farm can run without them.
	// It says so too for the files of a checked-out submodule, which never travel either.
	KeptHome() ([]string, error)
	// Delta returns the worktree as the tree of its commit and the files that differ from it, bar those kept home.
	// The result is for a farm whose store holds the trees held.
	// An error leaves the worktree to travel whole.
	Delta(held []string) (treeDelta, error)
	// Write writes delta to w: its pack and then a tar stream of its changed files.
	// For a delta that names no base tree, it writes the worktree's every file as a tar stream, bar those kept home.
	// It returns the regular files and symlinks the farm's tree then holds, each as it was sent.
	Write(w io.Writer, delta treeDelta) (sentFiles, error)
	// Dependencies returns the stream of the dependency cache files of missing, which are of language;
	// an empty language is the run's own.
	// This machine's dependency cache of that language holds them, or for Go `go mod download` fetches them into it.
	Dependencies(ctx context.Context, language farmwire.Language, missing []farmwire.Dependency) (*farmcaller.DependencyArchive, error)
	// Data returns what the run sends of the directories outside the worktree its tier lists.
	// An error says why they cannot be sent, with the way forward.
	Data() (farmcaller.DataDirs, error)
	// Toolchain returns this machine's toolchain as it resolves where the run's commands run, which the farm's run must use.
	Toolchain(ctx context.Context) (farmwire.Toolchain, error)
}

// treeDelta is the worktree as the tree of its commit and the files that differ.
// The zero treeDelta sends every file of the worktree instead, bar those kept home.
type treeDelta struct {
	// base is the tree of the worktree's commit.
	base string
	// pack holds the objects of base that none of the farm's held trees reaches; nil when they reach every one.
	pack []byte
	// files holds the files of base, bar those of removed.
	files sentFiles
	// changed holds the slash paths of the files to send that differ from base or that base lacks.
	// removed holds the slash paths of base's files that the worktree lacks.
	changed, removed []string
}

// worktreeTree is the farmTree of the git worktree at root.
type worktreeTree struct {
	root string
	// secrets matches the names of the files that stay on this machine while the worktree's commit lacks them.
	secrets secretpath.Matcher
	// language is the farm language of the run's tier, whose toolchain and dependencies the worktree sends.
	language farmwire.Language
	// row is the language row of the run's tier, which tells the tier's own source files; the zero row has none.
	row langtable.Row
	// languages is the language table whose farm blocks say how the run's toolchain and dependencies are read.
	languages langtable.Table
	// goBinary is the call's own go binary, which finds and fetches Go dependencies.
	goBinary string
	// env is the environment of the toolchain program that finds and fetches dependencies; nil means this process's.
	env []string
	// toolchains returns the reader of the toolchain of the language given.
	// Nil reads that of the run's own language where its first command runs, and gives any other no version.
	toolchains func(language farmwire.Language) farmcaller.ToolchainReader
	// restored returns the record of the call's restored projects of the language given; nil keeps none.
	restored func(language farmwire.Language) *farmcaller.RestoreRecord
	// commands returns the commands of the run in the language given.
	// For a language whose lock files a command's directory picks, the directories name the lock files that hold for the run.
	// Nil then takes those at root.
	// For .NET, the words and directories tell which projects' restores name the packages.
	// Nil then takes every project of the worktree.
	commands func(language farmwire.Language) []farmcaller.RunCommand
	// listener names the farm listener's state record, whose toolchains decide whether the run's may go to the farm.
	listener farmlisten.Paths
	// fetchRoot is this machine's fetch root, which keeps the dependencies fetched for the farm.
	// Its parent may still hold the retired fetch root, which Dependencies removes before it fetches.
	fetchRoot string
	// build is the build command of the run's language.
	// A toolchain cause names it when the build makes the toolchain's source.
	build string
	// data returns what the run sends of the directories outside the worktree its tier lists; nil sends none.
	data func() (farmcaller.DataDirs, error)
}

// worktreeStaysLocal is why no farm can run an attempt of the worktree, with the way forward.
type worktreeStaysLocal string

// Error implements error.
func (c worktreeStaysLocal) Error() string {
	return string(c)
}

// Identity implements farmTree.
func (t worktreeTree) Identity() (buildvcs.Identity, error) {
	repo := gitrepo.New(t.root)
	revision, err := repo.CurrentSHA()
	if err != nil {
		return buildvcs.Identity{}, fmt.Errorf("read the commit of %s: %w", t.root, err)
	}
	modified, err := repo.HasUncommittedChanges()
	if err != nil {
		return buildvcs.Identity{}, fmt.Errorf("read the changes of %s: %w", t.root, err)
	}
	return buildvcs.Identity{Revision: revision, Modified: modified}, nil
}

// Excludes implements farmTree.
func (t worktreeTree) Excludes() (info, global []string, err error) {
	return gitrepo.New(t.root).ExcludePatterns()
}

// farmSecrets returns the matcher of secret file names that the hub of location sets.
func farmSecrets(location *lymcwd.Location) (secretpath.Matcher, error) {
	config, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(location))
	if err != nil {
		return secretpath.Matcher{}, fmt.Errorf("read which files hold secrets and stay off the farm: %w", err)
	}
	return config.SecretPathMatcher()
}

// keptHomeLine returns the line saying that tier runs on the farm machine machine without files.
// It returns "" when files is empty.
func keptHomeLine(tier, machine string, files []string) string {
	if len(files) == 0 {
		return ""
	}
	return fmt.Sprintf("gate test: %s runs on the farm machine %s without %s: each has the name of a secret file or of a settings file that may hold a secret, and would travel only as a committed file of the worktree, so not sent"+
		"; way forward: when a test needs such a file, run the tier here with --%s %s",
		tier, machine, quotedList(files), hostFlag, beamsetting.GateHostLocal)
}

// quotedList returns files, each in quotes, separated by commas.
func quotedList(files []string) string {
	quoted := make([]string, len(files))
	for i, file := range files {
		quoted[i] = fmt.Sprintf("%q", file)
	}
	return strings.Join(quoted, ", ")
}

// sourceFilesOf returns the files of paths, slash paths of the worktree, that hold code of row's language.
func sourceFilesOf(row langtable.Row, paths []string) []string {
	return slices.DeleteFunc(slices.Clone(paths), func(file string) bool {
		return !row.IsCodeFile(file) && !slices.Contains(row.Files.ComponentExtensions, path.Ext(file))
	})
}

// checkedOutSubmodules returns the slash paths of the worktree's submodules whose directories hold files.
func (t worktreeTree) checkedOutSubmodules() ([]string, error) {
	submodules, err := gitrepo.New(t.root).Submodules()
	if err != nil {
		return nil, fmt.Errorf("list the submodules of %s: %w", t.root, err)
	}
	var checkedOut []string
	for _, submodule := range submodules {
		entries, err := os.ReadDir(filepath.Join(t.root, filepath.FromSlash(submodule)))
		if err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("read the submodule %s: %w", submodule, err)
		}
		if len(entries) > 0 {
			checkedOut = append(checkedOut, submodule)
		}
	}
	return checkedOut, nil
}

// KeptHome implements farmTree.
// It returns a worktreeStaysLocal naming those that are source files of the tier's language, when there are any.
// It returns one naming the checked-out submodules too, whose files no stream carries.
// A run without either would judge other code than the worktree's.
func (t worktreeTree) KeptHome() ([]string, error) {
	submodules, err := t.checkedOutSubmodules()
	if err != nil {
		return nil, err
	}
	if len(submodules) > 0 {
		return nil, worktreeStaysLocal(fmt.Sprintf("the worktree has checked-out git submodules, whose files are not sent: %s; "+
			"way forward: when no test needs one, run git submodule deinit on it, and the tier can go to the farm", quotedList(submodules)))
	}
	_, keptHome, err := t.files()
	if err != nil {
		return nil, err
	}
	// Git also names a staged file gone from disk and a nested repository's directory, which no stream carries.
	repo := gitrepo.New(t.root)
	var held []string
	for _, path := range keptHome {
		carried, err := repo.TarCarries(path)
		if err != nil {
			return nil, err
		}
		if carried {
			held = append(held, path)
		}
	}
	if sources := sourceFilesOf(t.row, held); len(sources) > 0 {
		return nil, worktreeStaysLocal(fmt.Sprintf("the run needs its own source files, and these are not sent, "+
			"since each has the name of a secret file and is not committed: %s; "+
			"way forward: rename such a file when it holds no secret, and the tier can go to the farm", quotedList(sources)))
	}
	return held, nil
}

// files returns the slash paths of the worktree's tracked and untracked, non-ignored files:
// those that may travel, and those kept home.
func (t worktreeTree) files() (sent, keptHome []string, err error) {
	paths, err := gitrepo.New(t.root).Files(gitrepo.FileQuery{Tracked: true, Untracked: true})
	if err != nil {
		return nil, nil, err
	}
	// A path with a merge conflict is listed once per index stage.
	slices.Sort(paths)
	return t.splitSecrets(slices.Compact(paths))
}

// splitSecrets splits paths, slash paths of the worktree, into those that may travel and those kept home.
func (t worktreeTree) splitSecrets(paths []string) (sent, keptHome []string, err error) {
	named := slices.DeleteFunc(slices.Clone(paths), func(path string) bool {
		_, secret := t.secrets.MatchUncommitted(path)
		return !secret
	})
	if len(named) == 0 {
		return paths, nil, nil
	}
	files, err := gitrepo.New(t.root).TreeFiles("HEAD")
	if err != nil {
		return nil, nil, err
	}
	committed := make(map[string]bool, len(files))
	for _, file := range files {
		committed[file.Path] = true
	}
	for _, path := range named {
		if !committed[path] {
			keptHome = append(keptHome, path)
		}
	}
	sent = slices.DeleteFunc(slices.Clone(paths), func(path string) bool { return slices.Contains(keptHome, path) })
	return sent, keptHome, nil
}

// Delta implements farmTree.
func (t worktreeTree) Delta(held []string) (treeDelta, error) {
	repo := gitrepo.New(t.root)
	base, err := repo.HeadTree()
	if err != nil {
		return treeDelta{}, err
	}
	present, err := repo.PresentTrees(held)
	if err != nil {
		return treeDelta{}, err
	}
	pack, err := repo.TreePack(base, present)
	if err != nil {
		return treeDelta{}, err
	}
	changed, removed, err := repo.WorktreeChanges(base)
	if err != nil {
		return treeDelta{}, err
	}
	sent, _, err := t.splitSecrets(changed)
	if err != nil {
		return treeDelta{}, err
	}
	entries, err := repo.TreeFiles(base)
	if err != nil {
		return treeDelta{}, err
	}
	files := make(sentFiles, len(entries))
	for _, entry := range entries {
		files[entry.Path] = entry.Object
	}
	for _, path := range removed {
		delete(files, path)
	}
	return treeDelta{base: base, pack: pack, files: files, changed: sent, removed: removed}, nil
}

// Write implements farmTree.
func (t worktreeTree) Write(w io.Writer, delta treeDelta) (sentFiles, error) {
	repo := gitrepo.New(t.root)
	if delta.base == "" {
		sent, _, err := t.files()
		if err != nil {
			return nil, err
		}
		return repo.WriteFilesTar(w, sent)
	}
	if _, err := w.Write(delta.pack); err != nil {
		return nil, err
	}
	changed, err := repo.WriteFilesTar(w, delta.changed)
	if err != nil {
		return nil, err
	}
	files := maps.Clone(delta.files)
	maps.Copy(files, changed)
	return files, nil
}

// Data implements farmTree.
func (t worktreeTree) Data() (farmcaller.DataDirs, error) {
	if t.data == nil {
		return farmcaller.DataDirs{}, nil
	}
	return t.data()
}

// dependencyHeaderTimeout bounds the wait for a server's response headers to a fetch of a dependency file the farm lacks.
// A caching proxy may hold the headers while it pulls a large file upstream, so the bound allows a few minutes.
const dependencyHeaderTimeout = 3 * time.Minute

// dependencyFetchClient fetches the dependency files the farm lacks.
// A server that sends no response headers within its bound is cut off,
// and a body still arriving is never cut short, so a large download completes.
var dependencyFetchClient = newDependencyFetchClient()

// newDependencyFetchClient returns a client on the default transport that bounds the wait for response headers.
func newDependencyFetchClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = dependencyHeaderTimeout
	return &http.Client{Transport: transport}
}

// Dependencies implements farmTree.
func (t worktreeTree) Dependencies(ctx context.Context, language farmwire.Language, missing []farmwire.Dependency) (*farmcaller.DependencyArchive, error) {
	if language == "" {
		language = t.language
	}
	facts := gateslot.FarmFacts(t.languages)
	program := farmcaller.DependencyProgram(facts, language, t.goBinary)
	toolchain := t.toolchainReader(ctx, language)
	if language == t.language {
		toolchain = func() (farmwire.Toolchain, error) { return t.Toolchain(ctx) }
	}
	if t.fetchRoot != "" {
		retired := filepath.Join(filepath.Dir(t.fetchRoot), lymdirs.FarmRetiredFetchRootName)
		if err := os.RemoveAll(retired); err != nil {
			logger.Warn("gate test: could not remove the retired fetch root of the farm's dependencies", "dir", retired, "cause", err)
		}
	}
	source := farmcaller.DependencySource{
		Language: language, Languages: facts, Program: program, Dir: t.root, Env: t.env, Toolchain: toolchain, FetchRoot: t.fetchRoot,
		Client: dependencyFetchClient,
	}
	if t.commands != nil {
		source.Commands = t.commands(language)
	}
	if t.restored != nil {
		source.Restored = t.restored(language)
	}
	return source.Archive(ctx, missing)
}

// toolchainReader returns the reader of the toolchain of language for the run.
func (t worktreeTree) toolchainReader(ctx context.Context, language farmwire.Language) farmcaller.ToolchainReader {
	switch {
	case t.toolchains != nil:
		return t.toolchains(language)
	case language != t.language:
		return unversionedToolchain(language)
	}
	return func() (farmwire.Toolchain, error) {
		toolchain, _, err := farmcaller.CallerToolchain(ctx, gateslot.FarmFacts(t.languages), language, t.toolchainDir())
		return toolchain, err
	}
}

// toolchainDir returns the directory that decides the run's toolchain: the one its first command runs in, or else root.
func (t worktreeTree) toolchainDir() string {
	if t.commands != nil {
		if commands := t.commands(t.language); len(commands) > 0 {
			return commands[0].Dir
		}
	}
	return t.root
}

// Toolchain implements farmTree.
// For a toolchain the farm neither holds nor is provisioned with it returns a worktreeStaysLocal.
// That names why, and the folder that resolves the toolchain.
// The farm listener's state record names those.
// A record that cannot be read leaves the farm to judge the toolchain.
func (t worktreeTree) Toolchain(ctx context.Context) (farmwire.Toolchain, error) {
	toolchain, err := t.toolchainReader(ctx, t.language)()
	if err != nil {
		return farmwire.Toolchain{}, err
	}
	if t.listener.State == "" {
		return toolchain, nil
	}
	record, found, err := farmlisten.ReadState(t.listener)
	if err != nil || !found {
		return toolchain, nil
	}
	place := worktreePlace(t.root, t.toolchainDir())
	if cause := farmcaller.ToolchainCause(record, gateslot.FarmFacts(t.languages), place, toolchain, t.build); cause != "" {
		return farmwire.Toolchain{}, worktreeStaysLocal(cause)
	}
	return toolchain, nil
}
