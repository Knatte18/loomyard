// repoconfig.go reads the config a git child in a directory sees, and keeps it with its overrides per directory.
// The read runs in process and asks git only where it cannot answer as git would.
// A kept answer stands until a file the config was read from, or one it could be read from, changes.

package gitexec

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// configListArgs lists every config entry git sees in a directory, with its scope and the file it came from.
var configListArgs = []string{"config", "--list", "--show-scope", "--show-origin", "-z"}

// systemConfigArgs print the system config file of git's build.
var systemConfigArgs = []string{"var", "GIT_CONFIG_SYSTEM"}

// configFileOrigin prefixes the origin of an entry read from a file; the rest is the file's path.
const configFileOrigin = "file:"

// configEnvPrefixes open the environment entries that change which config files git reads or what the overrides hold.
var configEnvPrefixes = []string{
	"GIT_CONFIG", "HOME=", "XDG_CONFIG_HOME=", "GIT_SSH",
	"GIT_COMMON_DIR=", "GIT_CEILING_DIRECTORIES=", "GIT_DISCOVERY_ACROSS_FILESYSTEM=", "GIT_OBJECT_DIRECTORY=",
}

// Environment variables that place the config files git reads outside a repository.
const (
	globalConfigEnv   = "GIT_CONFIG_GLOBAL"
	systemConfigEnv   = "GIT_CONFIG_SYSTEM"
	noSystemConfigEnv = "GIT_CONFIG_NOSYSTEM"
	homeEnv           = "HOME"
	xdgConfigHomeEnv  = "XDG_CONFIG_HOME"
)

// unfollowedConfigEnv are the environment variables that add config or change which repository git finds.
// The in-process read does not follow them; while one is set, git lists the config itself.
var unfollowedConfigEnv = []string{
	"GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT",
	"GIT_COMMON_DIR", "GIT_DISCOVERY_ACROSS_FILESYSTEM", "GIT_OBJECT_DIRECTORY",
}

// ceilingEnv lists the directories git's walk for a repository enters none of.
const ceilingEnv = "GIT_CEILING_DIRECTORIES"

// fileStamp is what a file looked like when it was stamped; a nil info means it was absent.
// A stale stamp never matches, so the answer it guards is read again.
type fileStamp struct {
	path  string
	info  os.FileInfo
	stale bool
}

// stampFile stamps the file at path as it is now.
func stampFile(path string) fileStamp {
	info, err := os.Stat(path)
	if err != nil {
		info = nil
	}
	return fileStamp{path: path, info: info}
}

// current reports whether the file still looks as it did when stamped: absent still, or the same file, size and time.
func (s fileStamp) current() bool {
	if s.stale {
		return false
	}
	now := stampFile(s.path)
	if s.info == nil || now.info == nil {
		return s.info == nil && now.info == nil
	}
	return os.SameFile(s.info, now.info) && s.info.Size() == now.info.Size() && s.info.ModTime().Equal(now.info.ModTime())
}

// keptConfig is the config one directory's git children see, with its overrides and the stamps of its files.
// overridesErr is the reason no overrides could be built, such as a key no -c can name.
type keptConfig struct {
	entries      []dotgit.ConfigEntry
	overrides    []string
	overridesErr error
	stamps       []fileStamp
}

// current reports whether every stamped file still looks as it did.
func (k keptConfig) current() bool {
	for _, stamp := range k.stamps {
		if !stamp.current() {
			return false
		}
	}
	return true
}

// configStore keeps the config of each directory and environment git ran in; it is safe for concurrent use.
type configStore struct {
	mu   sync.Mutex
	kept map[string]keptConfig
}

// repoConfigs is the process's store of config.
var repoConfigs = configStore{kept: map[string]keptConfig{}}

// overridesFor returns the -c arguments that override the program-running keys the repository's config sets for cwd.
// It fails when the config cannot be read, or for a key no -c can name.
func (s *configStore) overridesFor(cwd string) ([]string, error) {
	kept, err := s.configFor("", cwd, true)
	if err != nil {
		return nil, err
	}
	return kept.overrides, kept.overridesErr
}

// configFor returns the config a git child in cwd sees.
// gitDir names the repository's git directory, and empty leaves the repository to be found from cwd.
// It reads the config again unless every file of the last read still looks as it did.
// A file is stamped before the read that depends on it;
// one the read first names is stamped stale, so the next call reads again with it stamped.
// With gitAllowed unset a read starts no git: it fails where only git could list the config or name the system file.
// It fails when the config cannot be read.
func (s *configStore) configFor(gitDir, cwd string, gitAllowed bool) (keptConfig, error) {
	storeKey := configStoreKey(gitDir, cwd)
	s.mu.Lock()
	kept, found := s.kept[storeKey]
	s.mu.Unlock()
	if found && kept.current() {
		return kept, nil
	}

	var watched []string
	if _, geometry, err := dotgit.FindRoot(cwd); err == nil {
		watched = candidateConfigFiles(geometry)
	}
	for _, stamp := range kept.stamps {
		watched = append(watched, stamp.path)
	}
	before := map[string]fileStamp{}
	for _, path := range watched {
		before[path] = stampFile(path)
	}
	var entries []dotgit.ConfigEntry
	var files []string
	var err error
	if gitAllowed {
		entries, files, err = readConfig(gitDir, cwd)
	} else {
		entries, files, err = readConfigInProcess(gitDir, cwd, false)
	}
	if err != nil {
		return keptConfig{}, err
	}
	kept = keptConfig{entries: entries}
	kept.overrides, kept.overridesErr = repositoryOverrides(entries, os.Getenv)

	seen := map[string]bool{}
	for _, path := range append(watched, files...) {
		if seen[path] {
			continue
		}
		seen[path] = true
		stamp, stamped := before[path]
		if !stamped {
			stamp = fileStamp{path: path, stale: true}
		}
		kept.stamps = append(kept.stamps, stamp)
	}
	s.mu.Lock()
	s.kept[storeKey] = kept
	s.mu.Unlock()
	return kept, nil
}

// configStoreKey keys a directory's config by the git directory named, the directory and the environment that changes it.
func configStoreKey(gitDir, cwd string) string {
	key := []string{gitDir, cwd}
	for _, entry := range os.Environ() {
		for _, prefix := range configEnvPrefixes {
			if strings.HasPrefix(entry, prefix) {
				key = append(key, entry)
				break
			}
		}
	}
	return strings.Join(key, "\x00")
}

// RepositoryConfig returns the config entries of every scope that a git child in cwd sees.
// They come in the order `git config --list` lists them.
// gitDirArgs are the global options a call names the repository's git directory with, as `--git-dir=<path>`;
// with none, the repository is found from cwd.
// It reads the config in process and keeps the answer until a file it depends on changes.
// It lists the config with git only where the in-process read cannot answer as git would.
// It fails for global options other than one `--git-dir=<path>`, and when git cannot list the config;
// a caller then asks git itself.
// The returned slice is the caller's own.
func RepositoryConfig(gitDirArgs []string, cwd string) ([]dotgit.ConfigEntry, error) {
	gitDir, named := gitDirOf(gitDirArgs)
	if !named {
		return nil, fmt.Errorf("gitexec: global options %q name more than a git directory", gitDirArgs)
	}
	kept, err := repoConfigs.configFor(gitDir, cwd, true)
	if err != nil {
		return nil, err
	}
	return slices.Clone(kept.entries), nil
}

// candidateConfigFiles returns the repository files the config of a worktree of geometry depends on, present or not:
// the common directory's config, the worktree's own, and HEAD, which decides an include on a branch.
func candidateConfigFiles(geometry dotgit.Geometry) []string {
	return []string{
		filepath.Join(geometry.CommonDir, "config"),
		filepath.Join(geometry.GitDir, "config.worktree"),
		filepath.Join(geometry.GitDir, "HEAD"),
	}
}

// readConfig returns the config a git child in cwd sees, and the files it depends on, present or not.
// gitDir names the repository's git directory, and empty leaves the repository to be found from cwd.
// It reads the config in process and lists it with git only where that read cannot answer as git would.
// It fails when git cannot list the config.
func readConfig(gitDir, cwd string) (entries []dotgit.ConfigEntry, files []string, err error) {
	entries, files, err = readConfigInProcess(gitDir, cwd, true)
	if err == nil {
		return entries, files, nil
	}
	logger.Debug("gitexec: git lists the config", "dir", cwd, "reason", err)
	entries, err = listConfig(gitDir, cwd)
	if err != nil {
		return nil, nil, err
	}
	top := cwd
	if root, _, rootErr := dotgit.FindRoot(cwd); rootErr == nil {
		top = root
	}
	return entries, configFiles(top, entries), nil
}

// readConfigInProcess returns the config a git child in cwd sees, and the files it depends on, as readConfig does.
// It fails wherever the in-process read cannot answer as git would, with no git listing in its place.
// gitAllowed lets the read ask `git var` for the system config file's place.
func readConfigInProcess(gitDir, cwd string, gitAllowed bool) ([]dotgit.ConfigEntry, []string, error) {
	sources, err := configSources(gitAllowed)
	if err != nil {
		return nil, nil, err
	}
	listing, err := dotgit.ListConfig(cwd, gitDir, sources)
	if err != nil {
		return nil, nil, err
	}
	return listing.Entries, listing.Files, nil
}

// configSources returns the config files git reads outside a repository, as the environment and git's build place them.
// The system file's place comes from the environment, or else from `git var` once per process.
// With gitAllowed unset it asks no git.
// It then fails while the system file's place is neither in the environment nor named by an earlier `git var`.
// It fails for an environment the in-process read does not follow, and when git cannot name its system file.
func configSources(gitAllowed bool) (dotgit.ConfigSources, error) {
	for _, name := range unfollowedConfigEnv {
		if _, set := os.LookupEnv(name); set {
			return dotgit.ConfigSources{}, errors.New("gitexec: " + name + " is set, so git reads config the in-process read does not")
		}
	}
	home := os.Getenv(homeEnv)
	if home == "" {
		return dotgit.ConfigSources{}, errors.New("gitexec: no home is set, so git places the global config itself")
	}
	sources := dotgit.ConfigSources{Home: home}
	// git ignores a relative entry and resolves no entry after an empty one; such a list is left to git.
	for _, ceiling := range filepath.SplitList(os.Getenv(ceilingEnv)) {
		if ceiling == "" || !filepath.IsAbs(ceiling) {
			return dotgit.ConfigSources{}, errors.New("gitexec: " + ceilingEnv + " holds an empty or relative entry")
		}
		real, err := filepath.EvalSymlinks(ceiling)
		if err != nil {
			return dotgit.ConfigSources{}, err
		}
		sources.Ceilings = append(sources.Ceilings, real)
	}
	noSystem, err := dotgit.ParseConfigBool(os.Getenv(noSystemConfigEnv), true)
	if err != nil {
		return dotgit.ConfigSources{}, err
	}
	if !noSystem {
		if path, set := os.LookupEnv(systemConfigEnv); set {
			sources.System = path
		} else if gitAllowed {
			if sources.System, err = systemConfigFile.ask(); err != nil {
				return dotgit.ConfigSources{}, err
			}
		} else if sources.System, err = systemConfigFile.known(); err != nil {
			return dotgit.ConfigSources{}, err
		}
	}
	if path, set := os.LookupEnv(globalConfigEnv); set {
		sources.Global = []string{path}
		return sources, nil
	}
	xdgHome := os.Getenv(xdgConfigHomeEnv)
	if xdgHome == "" {
		xdgHome = filepath.Join(home, ".config")
	}
	sources.Global = []string{filepath.Join(xdgHome, "git", "config"), filepath.Join(home, ".gitconfig")}
	return sources, nil
}

// systemConfigPlace holds the system config file of the git RealGit resolves, once `git var` has named it.
// It is safe for concurrent use.
type systemConfigPlace struct {
	mu       sync.Mutex
	resolved bool
	path     string
	err      error
}

// systemConfigFile is the process's one answer of `git var` for the system config file.
var systemConfigFile systemConfigPlace

// ask returns the system config file, asking `git var` the first time and keeping its answer, a failure included.
// git runs in the temporary directory, so no repository's config can fail the call.
func (p *systemConfigPlace) ask() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.resolved {
		out, err := runUnconfined(systemConfigArgs, os.TempDir())
		p.resolved, p.err = true, err
		if err == nil {
			p.path = strings.TrimRight(out, "\r\n")
		}
	}
	return p.path, p.err
}

// known returns the system config file an earlier ask named, and starts no git.
// It fails when no ask has answered yet.
func (p *systemConfigPlace) known() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.resolved {
		return "", errors.New("gitexec: only git has named the system config file so far")
	}
	return p.path, p.err
}

// configFiles returns the files entries were read from, and the files their includes name, present or not.
// A relative file is read against top, the worktree's top directory, which git prints it against.
// A relative include is read against the directory of the file naming it.
func configFiles(top string, entries []dotgit.ConfigEntry) []string {
	var files []string
	for _, entry := range entries {
		if entry.File == "" {
			continue
		}
		file := entry.File
		if !filepath.IsAbs(file) {
			file = filepath.Join(top, file)
		}
		files = append(files, file)
		if isIncludePath(entry.Key) {
			files = append(files, includeTarget(file, entry.Value))
		}
	}
	return files
}

// isIncludePath reports whether key names a file to include, always or under a condition.
func isIncludePath(key string) bool {
	return key == "include.path" || (strings.HasPrefix(key, "includeif.") && strings.HasSuffix(key, ".path"))
}

// includeTarget resolves the include path value named in the config file at origin, as git does.
func includeTarget(origin, value string) string {
	if rest, home := strings.CutPrefix(value, "~/"); home {
		return filepath.Join(os.Getenv(homeEnv), rest)
	}
	if filepath.IsAbs(value) {
		return value
	}
	return filepath.Join(filepath.Dir(origin), value)
}

// listConfig runs `git config --list` in cwd, naming gitDir with --git-dir when it is set, and returns its entries.
// A git that exits non-zero, as on a malformed config file, returns a *GitError;
// a git that could not run returns the exec error.
func listConfig(gitDir, cwd string) ([]dotgit.ConfigEntry, error) {
	args := configListArgs
	if gitDir != "" {
		args = slices.Concat([]string{gitDirOption + gitDir}, configListArgs)
	}
	out, err := runUnconfined(args, cwd)
	if err != nil {
		return nil, err
	}
	return parseConfigList(out), nil
}

// runUnconfined runs git with args in cwd, without lym's hooks, overrides or tenter's freeze, and returns its stdout.
// It serves the reads that run no hook and no program a repository's config names.
// A git that exits non-zero returns a *GitError; a git that could not run returns the exec error.
func runUnconfined(args []string, cwd string) (string, error) {
	logger.Debug("gitexec: spawn", "subcommand", subcommand(args), "dir", cwd)
	git, err := RealGit()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(git, args...)
	cmd.Dir = cwd
	cmd.Env = childEnv(nil)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	proc.HideWindow(cmd)
	err = cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return stdout.String(), &GitError{Args: args, Dir: cwd, ExitCode: exitErr.ExitCode(), Stderr: stderr.String()}
	}
	if err != nil {
		return "", err
	}
	return stdout.String(), nil
}
