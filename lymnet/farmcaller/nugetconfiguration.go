// nugetconfiguration.go restores a .NET worktree with the build configuration a run's commands name.
// A package reference may stand under a condition on that configuration, so a plain restore leaves its package out.

package farmcaller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
)

// ErrConfiguredRestore marks a restore that failed with a build configuration a run's commands name.
var ErrConfiguredRestore = errors.New("farmlisten: the worktree cannot be restored with the build configuration")

// configurationOptions are the options of a dotnet command that name the build configuration.
var configurationOptions = []string{"-c", "--configuration"}

// configurationProperty matches a word of a dotnet command that sets the build configuration as an MSBuild property.
var configurationProperty = regexp.MustCompile(`(?i)^(?:-|--|/)p(?:roperty)?:(?:.*;)?Configuration=([^;]+)`)

// BuildConfigurations returns the build configurations that commands, those of a run of language, name, each once.
// language is a farm language of languages.
// It returns none for a language whose dependencies do not differ by configuration.
func BuildConfigurations(languages farmlang.Table, language farmwire.Language, commands []RunCommand) []string {
	facts, ok := languages.Of(string(language))
	if !ok || facts.Dependencies != farmlang.DependenciesNuGetLock {
		return nil
	}
	var named []string
	for _, command := range commands {
		for _, configuration := range commandConfigurations(command.Words) {
			if !slices.Contains(named, configuration) {
				named = append(named, configuration)
			}
		}
	}
	return named
}

// commandConfigurations returns the build configurations that words, a shell command with a dotnet command in it, name.
// One the shell expands is left out.
func commandConfigurations(words []string) []string {
	trimmed := make([]string, len(words))
	for i, word := range words {
		trimmed[i] = strings.Trim(word, `"'`)
	}
	start := slices.IndexFunc(trimmed, func(word string) bool { return filepath.Base(strings.TrimLeft(word, "(")) == dotnetProgram })
	if start < 0 {
		return nil
	}
	var named []string
	for i := start + 1; i < len(trimmed); i++ {
		word := trimmed[i]
		// The words after it go to the program the command starts.
		if word == "--" {
			break
		}
		value := ""
		if slices.Contains(configurationOptions, word) && i+1 < len(trimmed) {
			value = trimmed[i+1]
		}
		for _, option := range configurationOptions {
			rest, found := strings.CutPrefix(word, option)
			if found && len(rest) > 1 && strings.ContainsAny(rest[:1], ":=") {
				value = rest[1:]
			}
		}
		if match := configurationProperty.FindStringSubmatch(word); match != nil {
			value = match[1]
		}
		// The shell's own punctuation may follow the value with no space.
		if at := strings.IndexAny(value, ";&|)"); at >= 0 {
			value = value[:at]
		}
		if value = strings.Trim(value, `"'`); value != "" && !strings.Contains(value, "$") {
			named = append(named, value)
		}
	}
	return named
}

// ConfiguredDependencies returns the NuGet packages that the worktree names once restored for the source's commands.
// It restores with each build configuration the commands name.
// It leaves the lock files as they were and the restore results as a restore with no configuration writes them.
// When that last restore fails, as after ctx ends, the results written with a configuration read as out of date.
// Its error matches ErrOnlyHere when no farm can restore the worktree so.
// It matches ErrConfiguredRestore when such a restore fails.
func (s DependencySource) ConfiguredDependencies(ctx context.Context) (dependencies []farmwire.Dependency, err error) {
	files, err := filesToRestore(s.Dir, s.Commands)
	if err != nil {
		return nil, err
	}
	before, err := readRestoreFiles(s.Dir)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, s.resetRestore(ctx, before, files)) }()
	found := packageSet{}
	for _, configuration := range BuildConfigurations(s.Languages, s.Language, s.Commands) {
		if err := s.restoreFiles(ctx, files, "-p:Configuration="+configuration); err != nil {
			return nil, fmt.Errorf("%w %s; way forward: run `dotnet restore -p:Configuration=%s` in the worktree, and fix what stops it: %w",
				ErrConfiguredRestore, configuration, configuration, err)
		}
		named, err := worktreePackages(s.Dir, s.Commands, s.Toolchain)
		if err != nil {
			return nil, fmt.Errorf("with the build configuration %s: %w", configuration, err)
		}
		for _, pkg := range named {
			found.add(pkg.Name, pkg.Version)
		}
	}
	return found.sorted(), nil
}

// restoreAll restores the projects the source's commands reach, with no build configuration and with each they name.
func (s DependencySource) restoreAll(ctx context.Context) error {
	files, err := filesToRestore(s.Dir, s.Commands)
	if err != nil {
		return err
	}
	if err := s.restoreFiles(ctx, files); err != nil {
		return err
	}
	if len(BuildConfigurations(s.Languages, s.Language, s.Commands)) == 0 {
		return nil
	}
	_, err = s.ConfiguredDependencies(ctx)
	return err
}

// restoreFiles restores each of files, .NET solution and project files, with options.
func (s DependencySource) restoreFiles(ctx context.Context, files []string, options ...string) error {
	for _, file := range files {
		if err := s.runRestore(ctx, file, options...); err != nil {
			return err
		}
	}
	return nil
}

// filesToRestore returns the .NET solution and project files whose restore covers every project commands reach.
// When commands do not tell, those are the projects of the worktree at root that no other one references.
func filesToRestore(root string, commands []RunCommand) ([]string, error) {
	var files []string
	for _, command := range commands {
		named, known := namedBuildFiles(command)
		if !known {
			return unreferencedProjects(root)
		}
		for _, file := range named {
			if !slices.Contains(files, file) {
				files = append(files, file)
			}
		}
	}
	if len(files) == 0 {
		return unreferencedProjects(root)
	}
	return files, nil
}

// unreferencedProjects returns the project files of the worktree at root that no other project there references.
func unreferencedProjects(root string) ([]string, error) {
	projects, err := projectsWithReferences(root)
	if err != nil {
		return nil, fmt.Errorf("farmlisten: find the worktree's .NET projects: %w", err)
	}
	referenced := map[string]bool{}
	for project := range projects {
		found, _ := referencedProjects(project)
		for _, reference := range found {
			referenced[reference] = true
		}
	}
	return slices.DeleteFunc(slices.Sorted(maps.Keys(projects)), func(project string) bool { return referenced[project] }), nil
}

// restoreFileState is what the restores of a .NET worktree have written so far.
type restoreFileState struct {
	// locks holds the content of each lock file by its path.
	locks map[string][]byte
	// results holds the time each project's restore result was last written, by its path.
	results map[string]time.Time
	// seen holds the path of every directory read and of every file in one,
	// so it tells a file that was absent from one that was not looked for.
	seen map[string]bool
}

// readRestoreFiles returns what the restores of the worktree at root have written so far.
func readRestoreFiles(root string) (restoreFileState, error) {
	state := restoreFileState{locks: map[string][]byte{}, results: map[string]time.Time{}, seen: map[string]bool{}}
	readLock := func(file string) error {
		content, err := os.ReadFile(file)
		if err == nil {
			state.locks[file] = content
		}
		return err
	}
	err := filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return skipUnreadableDir(root, file, entry, err)
		}
		if entry.IsDir() {
			if file != root && slices.Contains(skippedDirNames, entry.Name()) {
				return filepath.SkipDir
			}
			state.seen[file] = true
			return nil
		}
		state.seen[file] = true
		dir := filepath.Dir(file)
		switch {
		case isLockFileName(entry.Name()):
			return readLock(file)
		case entry.Name() == assetsFileName && filepath.Base(dir) == objDirName:
			info, err := entry.Info()
			if err != nil {
				return err
			}
			state.results[file] = info.ModTime()
			projectDir := filepath.Dir(dir)
			assets := restoredAssets(projectDir)
			if lock, held := assets.lockFile(projectDir, assets.Project.Restore.ProjectPath); held {
				return readLock(lock)
			}
		}
		return nil
	})
	if err != nil {
		return restoreFileState{}, fmt.Errorf("farmlisten: read the lock files and restore results of the worktree: %w", err)
	}
	return state, nil
}

// resetRestore leaves the lock files as they were at before.
// It restores files with no build configuration when a restore result or a lock file has changed since before.
// When that restore fails, each restore result that changed since before reads as older than its project.
func (s DependencySource) resetRestore(ctx context.Context, before restoreFileState, files []string) error {
	after, err := readRestoreFiles(s.Dir)
	if err != nil {
		return err
	}
	locksChanged, err := resetLocks(before, after)
	if err != nil {
		return err
	}
	if !locksChanged && maps.EqualFunc(before.results, after.results, time.Time.Equal) {
		return nil
	}
	restoreErr := s.restoreFiles(ctx, files)
	if restoreErr != nil {
		restoreErr = errors.Join(restoreErr, markResultsOutOfDate(before, after))
	}
	// A restore with no configuration rewrites a lock file that was made with one.
	restored, err := readRestoreFiles(s.Dir)
	if err != nil {
		return errors.Join(restoreErr, err)
	}
	_, err = resetLocks(before, restored)
	return errors.Join(restoreErr, err)
}

// markResultsOutOfDate sets to the Unix epoch the time of each restore result of after that is new or differs in before.
func markResultsOutOfDate(before, after restoreFileState) error {
	var failed []error
	for file, written := range after.results {
		if earlier, held := before.results[file]; held && earlier.Equal(written) {
			continue
		}
		epoch := time.Unix(0, 0)
		failed = append(failed, os.Chtimes(file, epoch, epoch))
	}
	return errors.Join(failed...)
}

// resetLocks writes back each lock file that differs in after from before and removes each that was absent then.
// It reports whether there was any.
// A lock file that only a restore result newer than before names is left as it is when it stood there before.
func resetLocks(before, after restoreFileState) (changed bool, err error) {
	for file, content := range before.locks {
		if bytes.Equal(content, after.locks[file]) {
			continue
		}
		changed = true
		if err := os.WriteFile(file, content, 0o644); err != nil {
			return changed, fmt.Errorf("farmlisten: write back the lock file a restore changed: %w", err)
		}
	}
	for file := range after.locks {
		if before.seen[file] || !before.seen[filepath.Dir(file)] {
			continue
		}
		changed = true
		if err := os.Remove(file); err != nil {
			return changed, fmt.Errorf("farmlisten: remove the lock file a restore made: %w", err)
		}
	}
	return changed, nil
}
