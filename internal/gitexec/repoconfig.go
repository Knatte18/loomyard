// repoconfig.go reads the config a git child in a directory sees and keeps, per directory, the overrides it yields.
// A kept answer stands until a file the config was read from, or one it could be read from, changes.

package gitexec

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// configListArgs lists every config entry git sees in a directory, with its scope and the file it came from.
var configListArgs = []string{"config", "--list", "--show-scope", "--show-origin", "-z"}

// configFileOrigin prefixes the origin of an entry read from a file; the rest is the file's path.
const configFileOrigin = "file:"

// configEnvPrefixes open the environment entries that change which config files git reads or what the overrides hold.
var configEnvPrefixes = []string{"GIT_CONFIG", "HOME=", "XDG_CONFIG_HOME=", "GIT_SSH"}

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

// keptOverrides is one directory's overrides with the stamps of the files they were read from.
type keptOverrides struct {
	overrides []string
	stamps    []fileStamp
}

// current reports whether every stamped file still looks as it did.
func (k keptOverrides) current() bool {
	for _, stamp := range k.stamps {
		if !stamp.current() {
			return false
		}
	}
	return true
}

// overrideStore keeps the overrides of each directory and environment git ran in; it is safe for concurrent use.
type overrideStore struct {
	mu   sync.Mutex
	kept map[string]keptOverrides
}

// repoOverrides is the process's store of overrides.
var repoOverrides = overrideStore{kept: map[string]keptOverrides{}}

// overridesFor returns the -c arguments that override the program-running keys the repository's config sets for cwd.
// It reads the config again unless every file of the last read still looks as it did.
// A file is stamped before the read that depends on it;
// one the read first names is stamped stale, so the next call reads again with it stamped.
// It fails when git cannot list the config, or for a key no -c can name.
func (s *overrideStore) overridesFor(cwd string) ([]string, error) {
	storeKey := overrideStoreKey(cwd)
	s.mu.Lock()
	kept, found := s.kept[storeKey]
	s.mu.Unlock()
	if found && kept.current() {
		return kept.overrides, nil
	}

	top, geometry, rootErr := dotgit.FindRoot(cwd)
	var watched []string
	if rootErr == nil {
		watched = candidateConfigFiles(geometry)
	} else {
		top = cwd
	}
	for _, stamp := range kept.stamps {
		watched = append(watched, stamp.path)
	}
	before := map[string]fileStamp{}
	for _, path := range watched {
		before[path] = stampFile(path)
	}
	entries, err := listConfig(cwd)
	if err != nil {
		return nil, err
	}
	overrides, err := repositoryOverrides(entries, os.Getenv)
	if err != nil {
		return nil, err
	}

	var stamps []fileStamp
	seen := map[string]bool{}
	for _, path := range append(watched, configFiles(top, entries)...) {
		if seen[path] {
			continue
		}
		seen[path] = true
		stamp, stamped := before[path]
		if !stamped {
			stamp = fileStamp{path: path, stale: true}
		}
		stamps = append(stamps, stamp)
	}
	s.mu.Lock()
	s.kept[storeKey] = keptOverrides{overrides: overrides, stamps: stamps}
	s.mu.Unlock()
	return overrides, nil
}

// overrideStoreKey keys a directory's overrides by the directory and the environment that changes them.
func overrideStoreKey(cwd string) string {
	key := []string{cwd}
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

// candidateConfigFiles returns the repository files the config of a worktree of geometry depends on, present or not:
// the common directory's config, the worktree's own, and HEAD, which decides an include on a branch.
func candidateConfigFiles(geometry dotgit.Geometry) []string {
	return []string{
		filepath.Join(geometry.CommonDir, "config"),
		filepath.Join(geometry.GitDir, "config.worktree"),
		filepath.Join(geometry.GitDir, "HEAD"),
	}
}

// configFiles returns the files entries were read from, and the files their includes name, present or not.
// A relative origin is read against top, the worktree's top directory, which git prints it against.
// A relative include is read against the directory of the file naming it.
func configFiles(top string, entries []configEntry) []string {
	var files []string
	for _, entry := range entries {
		origin, fromFile := strings.CutPrefix(entry.origin, configFileOrigin)
		if !fromFile {
			continue
		}
		if !filepath.IsAbs(origin) {
			origin = filepath.Join(top, origin)
		}
		files = append(files, origin)
		if isIncludePath(entry.key) {
			files = append(files, includeTarget(origin, entry.value))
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
		return filepath.Join(os.Getenv("HOME"), rest)
	}
	if filepath.IsAbs(value) {
		return value
	}
	return filepath.Join(filepath.Dir(origin), value)
}

// listConfig runs `git config --list` in cwd and returns its entries.
// A git that exits non-zero, as on a malformed config file, returns a *GitError;
// a git that could not run returns the exec error.
func listConfig(cwd string) ([]configEntry, error) {
	logger.Debug("gitexec: spawn", "subcommand", unconfinedSubcommand, "dir", cwd)
	git, err := RealGit()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(git, configListArgs...)
	cmd.Dir = cwd
	cmd.Env = childEnv(nil)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	proc.HideWindow(cmd)
	err = cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return nil, &GitError{Args: configListArgs, Dir: cwd, ExitCode: exitErr.ExitCode(), Stderr: stderr.String()}
	}
	if err != nil {
		return nil, err
	}
	return parseConfigList(stdout.String()), nil
}
