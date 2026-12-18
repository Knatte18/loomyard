// config.go lists the config git sees in a directory, as `git config --list --show-scope` lists it, with no git process.
// It finds the repository as git does and reads the system, global, repository and worktree files in git's order.
// It follows their includes and the gitdir and onbranch conditions of an includeIf.

package dotgit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ErrConfigUnsupported is returned, wrapped with its cause, for a config whose listing only git can give:
// a construct the in-process read does not follow, or a file git refuses.
var ErrConfigUnsupported = errors.New("dotgit: only git can list this config")

// The config scopes a listing names, as `git config --show-scope` names them.
const (
	ConfigScopeSystem   = "system"
	ConfigScopeGlobal   = "global"
	ConfigScopeLocal    = "local"
	ConfigScopeWorktree = "worktree"
)

// ConfigEntry is one entry of the config a directory sees.
type ConfigEntry struct {
	// Scope is the scope of the file the entry was read from, or of the file that included it.
	Scope string
	// File is the path of the file the entry was read from.
	File string
	// Key is the key as git lists it: section and variable lower-cased, the subsection as written.
	Key string
	// Value is the entry's value, and empty for an entry written with no value.
	Value string
	// HasValue is unset for an entry written with no value, which git reads as true.
	HasValue bool
}

// ConfigSources names the config files git reads outside a repository and the directory `~/` stands for.
// It also names where the walk for a repository stops.
type ConfigSources struct {
	// Ceilings are the directories the walk for a repository enters none of, as GIT_CEILING_DIRECTORIES lists them.
	// Each is absolute and resolved through symlinks.
	Ceilings []string
	// System is the system config file, and empty when git reads none.
	System string
	// Global are the global config files in the order git reads them.
	Global []string
	// Home is the home directory a `~/` in an include path or a gitdir pattern names.
	Home string
}

// ConfigListing is the config a directory sees, in git's order, and the files the listing depends on.
type ConfigListing struct {
	Entries []ConfigEntry
	// Files are every file the read opened or looked for, present or not, and the HEAD an onbranch condition read.
	Files []string
}

// maxIncludeDepth is the deepest chain of includes git follows before it refuses the config.
const maxIncludeDepth = 10

// The conditions of an includeIf section the read evaluates, and the one it leaves to git.
// git takes every other condition as false.
const (
	gitDirCondition     = "gitdir:"
	gitDirFoldCondition = "gitdir/i:"
	onBranchCondition   = "onbranch:"
	remoteURLCondition  = "hasconfig:remote.*.url:"
)

// The repository format extensions git knows: those a version 0 repository may set, and those only version 1 may.
var (
	formatV0Extensions = map[string]bool{"noop": true, "preciousobjects": true, "partialclone": true, "worktreeconfig": true}
	formatV1Extensions = map[string]bool{"noop-v1": true, "objectformat": true, "compatobjectformat": true, "refstorage": true}
)

// ListConfig lists the config git sees in dir, as `git config --list --show-scope` run there lists it.
// gitDir names the repository's git directory, as --git-dir does, read against dir when relative.
// With gitDir empty the repository is found from dir as git finds it.
// With none found, only the system and global files are read.
// It reads the system file, the global files and the repository's config in that order.
// The worktree's own config comes last, when the repository turns `extensions.worktreeConfig` on.
// An include is read in place, relative to the file naming it when its path is relative,
// and an includeIf only when its gitdir or onbranch condition holds.
// An absent file is skipped, and so is an unreadable system or global file, as git skips them.
// A file's parse is kept for the call, so a file reached through two includes is parsed once.
// It fails with ErrConfigUnsupported wherever git's answer could differ from the read:
// for a file git refuses, or accepts but its releases read differently, or a hasconfig condition;
// for an include path naming another user's home or git's prefix;
// for a repository format git does not know;
// for a bare repository while the system or global config sets `safe.bareRepository`;
// and for a gitdir condition that only a symlink in the git directory's path decides.
func ListConfig(dir, gitDir string, sources ConfigSources) (ConfigListing, error) {
	repository, bare, err := configRepository(dir, gitDir, sources.Ceilings)
	if err != nil {
		return ConfigListing{}, err
	}
	parses := configParseCache{}
	if bare {
		protected := configReader{home: sources.Home, parses: parses}
		if err := protected.readOutside(sources); err != nil {
			return ConfigListing{}, err
		}
		for _, entry := range protected.listing.Entries {
			if entry.Key == "safe.barerepository" {
				return ConfigListing{}, unsupported("the system or global config sets safe.bareRepository, which decides whether git takes %s", repository.GitDir)
			}
		}
	}
	reader := configReader{home: sources.Home, repository: repository, parses: parses}
	if repository != nil {
		if reader.worktreeConfig, reader.refStorage, err = readRepositoryFormat(repository.CommonDir, parses); err != nil {
			return ConfigListing{}, err
		}
	}
	if err := reader.readOutside(sources); err != nil {
		return ConfigListing{}, err
	}
	if repository != nil {
		if err := reader.readTop(ConfigScopeLocal, filepath.Join(repository.CommonDir, configFileName), false); err != nil {
			return ConfigListing{}, err
		}
		if reader.worktreeConfig {
			if err := reader.readTop(ConfigScopeWorktree, filepath.Join(repository.GitDir, worktreeConfigFileName), false); err != nil {
				return ConfigListing{}, err
			}
		}
	}
	return reader.listing, nil
}

// unsupported returns an ErrConfigUnsupported naming its cause.
func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrConfigUnsupported, fmt.Sprintf(format, args...))
}

// configRepository returns the repository whose config a git in dir reads.
// It is the one gitDir names, or else the one found from dir.
// bare is set for a repository found because dir lies in its git directory.
// git takes such a repository only while `safe.bareRepository` allows it.
// The walk from dir checks no ceiling that lies above dir, nor any directory above that ceiling.
// git walks from dir's real path, so a dir whose path holds a symlink is left to git while ceilings are set.
// A nil repository means git finds none.
func configRepository(dir, gitDir string, ceilings []string) (repository *Geometry, bare bool, err error) {
	if gitDir != "" {
		gitDir = resolveAgainst(dir, gitDir)
		commonDir, err := readCommonDir(gitDir)
		named := Geometry{GitDir: gitDir, CommonDir: commonDir}
		if err != nil || !IsRepository(named) {
			return nil, false, unsupported("--git-dir names %s, which is no repository", gitDir)
		}
		return &named, false, nil
	}
	stop, err := ceilingLength(filepath.Clean(dir), ceilings)
	if err != nil {
		return nil, false, err
	}
	for current := filepath.Clean(dir); ; {
		info, statErr := os.Stat(filepath.Join(current, ".git"))
		switch {
		case statErr == nil:
			found, readErr := Read(current)
			if readErr == nil && IsRepository(found) {
				return &found, false, nil
			}
			if !info.IsDir() {
				return nil, false, unsupported("%s holds a .git file git refuses", current)
			}
		case !isMissing(statErr):
			return nil, false, unsupported("stat %s: %v", filepath.Join(current, ".git"), statErr)
		}
		if found, ok := gitDirectoryAt(current); ok {
			return &found, true, nil
		}
		parent := filepath.Dir(current)
		if parent == current || len(parent) <= stop {
			return nil, false, nil
		}
		current = parent
	}
}

// ceilingLength returns the length of the longest ceiling that is a proper ancestor of dir, or -1 when none is.
// The walk checks no directory whose path is that long or shorter.
// It fails with ErrConfigUnsupported for a dir whose path holds a symlink while ceilings are set.
func ceilingLength(dir string, ceilings []string) (int, error) {
	if len(ceilings) == 0 {
		return -1, nil
	}
	if real, err := filepath.EvalSymlinks(dir); err != nil || real != dir {
		return 0, unsupported("ceilings are set and %s is no real path", dir)
	}
	longest := -1
	for _, ceiling := range ceilings {
		ceiling = filepath.Clean(ceiling)
		below := ceiling
		if !strings.HasSuffix(below, string(filepath.Separator)) {
			below += string(filepath.Separator)
		}
		if strings.HasPrefix(dir, below) && len(ceiling) > longest {
			longest = len(ceiling)
		}
	}
	return longest, nil
}

// gitDirectoryAt reports whether dir is itself a git directory, as git tests each directory it walks through.
// It returns the directory's Geometry.
func gitDirectoryAt(dir string) (Geometry, bool) {
	commonDir, err := readCommonDir(dir)
	if err != nil {
		return Geometry{}, false
	}
	found := Geometry{GitDir: dir, CommonDir: commonDir}
	if !IsRepository(found) {
		return Geometry{}, false
	}
	head, err := os.ReadFile(filepath.Join(dir, "HEAD"))
	if err != nil || !isValidHead(string(head)) {
		return Geometry{}, false
	}
	return found, true
}

// isValidHead reports whether content is a HEAD git accepts: a symbolic ref under refs/, or an object name.
func isValidHead(content string) bool {
	if target, symbolic := strings.CutPrefix(content, "ref:"); symbolic {
		return strings.HasPrefix(strings.TrimLeft(target, " \t"), "refs/")
	}
	name := strings.TrimRight(content, "\n")
	if len(name) != 40 && len(name) != 64 {
		return false
	}
	return strings.Trim(name, "0123456789abcdef") == ""
}

// readRepositoryFormat reads the repository format from the config in commonDir, as git reads it, with no include:
// whether the repository turns `extensions.worktreeConfig` on, and its ref storage.
// It fails with ErrConfigUnsupported for a format version or an extension git does not know, and for a file git refuses.
func readRepositoryFormat(commonDir string, parses configParseCache) (worktreeConfig bool, refStorage string, err error) {
	path := filepath.Join(commonDir, configFileName)
	parse, _, err := readConfigFile(path, parses)
	if err != nil {
		return false, "", unsupported("read %s: %v", path, err)
	}
	if parse.readsApart {
		return false, "", unsupported("%s holds a construct git releases read differently", path)
	}
	version := int64(0)
	extensions := map[string]configLine{}
	for _, line := range parse.lines {
		section, _, variable, hasSubsection := SplitConfigKey(line.key)
		switch {
		case line.key == "core.repositoryformatversion":
			if version, err = strconv.ParseInt(line.value, 10, 64); err != nil || !line.hasValue {
				return false, "", unsupported("%s sets core.repositoryformatversion to %q", path, line.value)
			}
		case section == "extensions" && hasSubsection:
			return false, "", unsupported("%s sets %s", path, line.key)
		case section == "extensions":
			extensions[variable] = line
		}
	}
	if version > 1 || version < 0 {
		return false, "", unsupported("%s is of repository format version %d", path, version)
	}
	for name := range extensions {
		if !formatV0Extensions[name] && !(version == 1 && formatV1Extensions[name]) {
			return false, "", unsupported("%s sets the extension %s, which this read does not know at format version %d", path, name, version)
		}
	}
	if line, set := extensions["worktreeconfig"]; set {
		if worktreeConfig, err = ParseConfigBool(line.value, line.hasValue); err != nil {
			return false, "", unsupported("%s: %v", path, err)
		}
	}
	return worktreeConfig, extensions["refstorage"].value, nil
}

// configReader gathers one listing: the entries read so far and the files they depend on.
type configReader struct {
	home string
	// repository is the repository the listing is for, nil outside any.
	repository *Geometry
	// worktreeConfig and refStorage are the repository's format settings.
	worktreeConfig bool
	refStorage     string
	listing        ConfigListing
	// parses keeps the parse of each file the listing read, so a file reached twice is parsed once.
	parses configParseCache
}

// readOutside reads the system file and the global files of sources.
func (r *configReader) readOutside(sources ConfigSources) error {
	if err := r.readTop(ConfigScopeSystem, sources.System, true); err != nil {
		return err
	}
	for _, path := range sources.Global {
		if err := r.readTop(ConfigScopeGlobal, path, true); err != nil {
			return err
		}
	}
	return nil
}

// readTop reads the file at path into scope; an empty path reads nothing, as git reads nothing from an empty name.
// unreadableSkipped skips a file git may not read, as git skips an unreadable system or global file.
func (r *configReader) readTop(scope, path string, unreadableSkipped bool) error {
	if path == "" {
		return nil
	}
	return r.readFile(scope, path, 0, unreadableSkipped)
}

// readFile reads the file at path into scope at include depth depth, reading each include it names in place.
func (r *configReader) readFile(scope, path string, depth int, unreadableSkipped bool) error {
	r.listing.Files = append(r.listing.Files, path)
	parse, found, err := readConfigFile(path, r.parses)
	if err != nil {
		if unreadableSkipped && errors.Is(err, fs.ErrPermission) {
			return nil
		}
		return unsupported("read %s: %v", path, err)
	}
	if !found {
		return nil
	}
	if parse.readsApart {
		return unsupported("%s holds a construct git releases read differently", path)
	}
	if depth > maxIncludeDepth {
		return unsupported("the includes reaching %s nest deeper than git follows", path)
	}
	for _, line := range parse.lines {
		r.listing.Entries = append(r.listing.Entries, ConfigEntry{Scope: scope, File: path, Key: line.key, Value: line.value, HasValue: line.hasValue})
		target, included, err := r.includeTarget(path, line)
		if err != nil {
			return err
		}
		if !included {
			continue
		}
		if err := r.readFile(scope, target, depth+1, false); err != nil {
			return err
		}
	}
	return nil
}

// includeTarget returns the file line includes, when it is an include whose condition holds, read from the file at path.
func (r *configReader) includeTarget(path string, line configLine) (target string, included bool, err error) {
	section, subsection, variable, hasSubsection := SplitConfigKey(line.key)
	switch {
	case line.key == "include.path":
	case section == "includeif" && hasSubsection && variable == "path":
		holds, err := r.conditionHolds(path, subsection)
		if err != nil || !holds {
			return "", false, err
		}
	default:
		return "", false, nil
	}
	if !line.hasValue || line.value == "" {
		return "", false, unsupported("%s names %s with no path", path, line.key)
	}
	target, err = r.expandHome(line.value, false)
	if err != nil {
		return "", false, err
	}
	if !filepath.IsAbs(target) {
		target = path[:strings.LastIndexAny(path, `/`+string(filepath.Separator))+1] + target
	}
	return target, true, nil
}

// expandHome returns path with a leading `~/` read as the home directory, its real path when real is set.
// It fails with ErrConfigUnsupported for a path naming another user's home or git's install prefix.
func (r *configReader) expandHome(path string, real bool) (string, error) {
	switch {
	case strings.HasPrefix(path, "%(prefix)/"):
		return "", unsupported("%q names git's install prefix", path)
	case !strings.HasPrefix(path, "~"):
		return path, nil
	case path != "~" && !strings.HasPrefix(path, "~/"):
		return "", unsupported("%q names another user's home", path)
	case r.home == "":
		return "", unsupported("%q names a home, and none is set", path)
	}
	home := r.home
	if real {
		resolved, err := filepath.EvalSymlinks(home)
		if err != nil {
			return "", unsupported("resolve the home %s: %v", home, err)
		}
		home = resolved
	}
	return home + path[1:], nil
}

// conditionHolds reports whether the includeIf condition read from the file at path holds.
func (r *configReader) conditionHolds(path, condition string) (bool, error) {
	if pattern, found := strings.CutPrefix(condition, gitDirCondition); found {
		return r.gitDirMatches(path, pattern, false)
	}
	if pattern, found := strings.CutPrefix(condition, gitDirFoldCondition); found {
		return r.gitDirMatches(path, pattern, true)
	}
	if pattern, found := strings.CutPrefix(condition, onBranchCondition); found {
		return r.onBranch(pattern)
	}
	if strings.HasPrefix(condition, remoteURLCondition) {
		return false, unsupported("%s holds a %s condition", path, remoteURLCondition)
	}
	return false, nil
}

// gitDirMatches reports whether the repository's git directory matches the gitdir pattern read from the file at path.
// git matches the directory's real path, and then the path it holds, which a symlink in the path may make differ;
// a match only the second could make is left to git.
func (r *configReader) gitDirMatches(path, raw string, fold bool) (bool, error) {
	if r.repository == nil {
		return false, nil
	}
	pattern, prefix, err := r.gitDirPattern(path, raw)
	if err != nil {
		return false, err
	}
	real, err := filepath.EvalSymlinks(r.repository.GitDir)
	if err != nil {
		return false, unsupported("resolve %s: %v", r.repository.GitDir, err)
	}
	matched, err := gitDirPatternMatches(pattern, prefix, filepath.ToSlash(real), fold)
	if err != nil || matched || real == r.repository.GitDir {
		return matched, err
	}
	if spelled, err := gitDirPatternMatches(pattern, prefix, filepath.ToSlash(r.repository.GitDir), fold); err != nil || spelled {
		return false, unsupported("only a symlink in %s decides the gitdir condition %q", r.repository.GitDir, raw)
	}
	return false, nil
}

// gitDirPattern returns the glob a gitdir condition's pattern stands for, read from the file at path,
// and the length of its leading part that is compared as written.
// A leading `~/` is the real home, and a leading `./` the real directory of the file at path, compared as written.
// A pattern that is not absolute matches at any depth, and one ending in a slash matches everything below.
func (r *configReader) gitDirPattern(path, raw string) (pattern string, prefix int, err error) {
	pattern, err = r.expandHome(raw, true)
	if err != nil {
		return "", 0, err
	}
	switch {
	case strings.HasPrefix(pattern, "./") || strings.HasPrefix(pattern, "."+string(filepath.Separator)):
		realFile, err := filepath.EvalSymlinks(path)
		if err != nil {
			return "", 0, unsupported("resolve %s: %v", path, err)
		}
		dir := filepath.ToSlash(filepath.Dir(realFile))
		pattern = dir + pattern[1:]
		prefix = len(dir) + 1
	case !filepath.IsAbs(pattern):
		pattern = "**/" + pattern
	}
	pattern = filepath.ToSlash(pattern)
	if strings.HasSuffix(pattern, "/") {
		pattern += "**"
	}
	return pattern, prefix, nil
}

// gitDirPatternMatches reports whether text matches pattern, its first prefix bytes compared as written.
func gitDirPatternMatches(pattern string, prefix int, text string, fold bool) (bool, error) {
	if prefix > 0 {
		if len(text) < prefix {
			return false, nil
		}
		for i := range prefix {
			a, b := pattern[i], text[i]
			if fold {
				a, b = lowerASCII(a), lowerASCII(b)
			}
			if a != b {
				return false, nil
			}
		}
	}
	matched, err := matchGlob(pattern[prefix:], text[prefix:], fold)
	if err != nil {
		return false, unsupported("the gitdir pattern %q: %v", pattern, err)
	}
	return matched, nil
}

// onBranch reports whether the repository's HEAD names a branch that matches the onbranch pattern.
// A pattern ending in a slash matches every branch below it.
func (r *configReader) onBranch(pattern string) (bool, error) {
	if r.repository == nil {
		return false, nil
	}
	if r.refStorage != "" && r.refStorage != "files" {
		return false, unsupported("an onbranch condition in a repository whose refs are in %s", r.refStorage)
	}
	headPath := filepath.Join(r.repository.GitDir, "HEAD")
	r.listing.Files = append(r.listing.Files, headPath)
	content, err := os.ReadFile(headPath)
	if isMissing(err) {
		return false, nil
	}
	if err != nil {
		return false, unsupported("read %s: %v", headPath, err)
	}
	branch, detached := ParseHead(content)
	if detached || branch == "" {
		return false, nil
	}
	branchRef, err := os.ReadFile(filepath.Join(r.repository.CommonDir, "refs", "heads", filepath.FromSlash(branch)))
	if err == nil && strings.HasPrefix(string(branchRef), "ref:") {
		return false, unsupported("the branch %s is itself a symbolic ref", branch)
	}
	if strings.HasSuffix(pattern, "/") {
		pattern += "**"
	}
	matched, err := matchGlob(pattern, branch, false)
	if err != nil {
		return false, unsupported("the onbranch pattern %q: %v", pattern, err)
	}
	return matched, nil
}
