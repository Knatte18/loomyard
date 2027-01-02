// nugetconfiguration.go restores a .NET worktree with the MSBuild properties a run's commands set.
// A package reference may stand under a condition on one, as on the build configuration,
// so a plain restore leaves its package out.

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
	"unicode"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
)

// ErrConfiguredRestore marks a restore that failed with the properties a run's commands name.
var ErrConfiguredRestore = errors.New("farmlisten: the worktree cannot be restored with the run's properties")

// configurationOptions are the options of a dotnet command that name the build configuration.
var configurationOptions = []string{"-c", "--configuration"}

// propertyOptions are the options of a dotnet command that take an MSBuild property as their next word.
var propertyOptions = []string{"-p", "--property"}

// propertyWord matches a word of a dotnet command that sets MSBuild properties, and captures them.
var propertyWord = regexp.MustCompile(`(?i)^(?:-|--|/)p(?:roperty)?:(.+)$`)

// RestoreOptions returns the options under which a restore names the packages that commands need.
// Each element holds the options of one dotnet command: `-p:` words with its build configuration and MSBuild properties.
// Each distinct element is there once, and a command that sets no property gives none.
// commands are those of a run of language, a farm language of languages.
// It returns none for a language whose dependencies do not differ by property.
func RestoreOptions(languages farmlang.Table, language farmwire.Language, commands []RunCommand) [][]string {
	facts, ok := languages.Of(string(language))
	if !ok || facts.Dependencies != farmlang.DependenciesNuGetLock {
		return nil
	}
	var distinct [][]string
	for _, command := range commands {
		for _, options := range propertiesOfDotnetCommands(command.Words) {
			if !slices.ContainsFunc(distinct, func(held []string) bool { return slices.Equal(held, options) }) {
				distinct = append(distinct, options)
			}
		}
	}
	return distinct
}

// propertiesOfDotnetCommands returns the `-p:` options of each dotnet command in words, the words of a shell command.
// A dotnet command that sets no property is left out, and so is a property the shell expands.
func propertiesOfDotnetCommands(words []string) [][]string {
	var found [][]string
	var options []string
	started, passedOn, previous := false, false, ""
	for _, word := range shellWords(strings.Join(words, " ")) {
		switch {
		case !started:
			started = filepath.Base(strings.TrimLeft(word.text, "(")) == dotnetProgram
		case passedOn:
		case word.text == "--":
			// The words after it go to the program the command starts.
			passedOn = true
		default:
			if option := propertyOption(previous, word.text); option != "" {
				options = append(options, option)
			}
		}
		previous = word.text
		if word.last {
			if len(options) > 0 {
				found = append(found, options)
			}
			options, started, passedOn = nil, false, false
		}
	}
	return found
}

// propertyOption returns the `-p:` option that word, a word of a dotnet command after previous, stands for.
// It returns "" for a word that sets no property, or only ones the shell expands.
func propertyOption(previous, word string) string {
	properties := ""
	if slices.Contains(configurationOptions, previous) {
		properties = "Configuration=" + word
	}
	for _, option := range configurationOptions {
		rest, found := strings.CutPrefix(word, option)
		if found && len(rest) > 1 && strings.ContainsAny(rest[:1], ":=") {
			properties = "Configuration=" + rest[1:]
		}
	}
	if slices.Contains(propertyOptions, previous) {
		properties = word
	}
	if match := propertyWord.FindStringSubmatch(word); match != nil {
		properties = match[1]
	}
	set := slices.DeleteFunc(strings.Split(properties, ";"), func(property string) bool {
		return !strings.Contains(property, "=") || strings.ContainsAny(property, "$`")
	})
	if len(set) == 0 {
		return ""
	}
	return "-p:" + strings.Join(set, ";")
}

// shellWord is one word of a shell line, without its quotation marks.
type shellWord struct {
	text string
	// last means a command of the line ends after the word.
	last bool
}

// shellWords returns the words of line, a shell line, where a quotation holds spaces and punctuation together.
// The last word ends a command.
func shellWords(line string) []shellWord {
	var words []shellWord
	var text strings.Builder
	var quote rune
	characters := []rune(line)
	end := func(last bool) {
		if text.Len() > 0 || last {
			words = append(words, shellWord{text: text.String(), last: last})
		}
		text.Reset()
	}
	for i, character := range characters {
		// The ampersand of a redirection, such as `2>&1`, ends no command.
		redirects := character == '&' && (i > 0 && characters[i-1] == '>' || i+1 < len(characters) && characters[i+1] == '>')
		switch {
		case quote != 0 && character == quote:
			quote = 0
		case quote != 0 || redirects:
			text.WriteRune(character)
		case character == '"' || character == '\'':
			quote = character
		case unicode.IsSpace(character):
			end(false)
		case strings.ContainsRune(";&|)", character):
			end(true)
		default:
			text.WriteRune(character)
		}
	}
	end(true)
	return words
}

// ConfiguredDependencies returns the NuGet packages that the worktree names once restored for the source's commands.
// It restores with the build configuration and the MSBuild properties of each command that sets any.
// It leaves the lock files as they were and the restore results as a restore with no property writes them.
// When that last restore fails, as after ctx ends, the results written with a property read as out of date.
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
	for _, options := range RestoreOptions(s.Languages, s.Language, s.Commands) {
		written := strings.Join(options, " ")
		if err := s.restoreFiles(ctx, files, options...); err != nil {
			return nil, fmt.Errorf("%w; way forward: run `dotnet restore %s` in the worktree, and fix what stops it: %w",
				ErrConfiguredRestore, written, err)
		}
		named, err := worktreePackages(s.Dir, s.Commands, s.Toolchain)
		if err != nil {
			return nil, fmt.Errorf("with the options %s: %w", written, err)
		}
		for _, pkg := range named {
			found.add(pkg.Name, pkg.Version)
		}
	}
	return found.sorted(), nil
}

// restoreAll restores the projects the source's commands reach, with no property and with those of each command.
func (s DependencySource) restoreAll(ctx context.Context) error {
	files, err := filesToRestore(s.Dir, s.Commands)
	if err != nil {
		return err
	}
	if err := s.restoreFiles(ctx, files); err != nil {
		return err
	}
	if len(RestoreOptions(s.Languages, s.Language, s.Commands)) == 0 {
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
// It restores files with no property when a restore result or a lock file has changed since before.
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
	// A restore with no property rewrites a lock file that was made with one.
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
