// nugetrestore.go restores the .NET projects of a worktree whose NuGet packages no file names yet.

package farmcaller

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/spawn"
)

// restoreGraphSuffix ends the name of the file in a project's obj directory that names every project its restore covered.
const restoreGraphSuffix = ".nuget.dgspec.json"

// restoreErrorLine matches an output line of a restore that states an error with its code, such as `error NU1101:`.
var restoreErrorLine = regexp.MustCompile(`\berror\s+[A-Z]+[0-9]+\s*:`)

// ErrRestoreElsewhere marks a restore that succeeds but leaves no restore result beside its project.
var ErrRestoreElsewhere = errors.New("farmlisten: the restore succeeded but wrote its result elsewhere")

// UnrestoredError says that the packages of some .NET projects of a worktree are unknown.
// None of them has a current restore result or a lock file that names them all,
// or it has an import only MSBuild can tell and has not been restored.
type UnrestoredError struct {
	// Projects are the paths of the project files, never empty.
	Projects []string
}

// Error implements error.
// The text ends with the restore to run, so a caller can continue that advice.
func (e *UnrestoredError) Error() string {
	return fmt.Sprintf("farmlisten: no lock file and no current restore result "+
		"(for a project with an import only MSBuild can tell, only a restore by a run of a .NET tier in the same call counts) "+
		"names the packages of %s; way forward: run `dotnet restore` in the worktree", strings.Join(e.Projects, ", "))
}

// RestoreProjects restores the .NET project files at projects, so the worktree names their packages.
// The restore also fetches the packages this machine lacks.
// Each project is restored in its own directory, and one whose packages are already named is left as it is.
// The source's record gets the projects restored.
// A failed restore leaves the lock files of the source's worktree as they were.
// The source needs no commands.
func (s DependencySource) RestoreProjects(ctx context.Context, projects []string) error {
	sdk := sdkFrameworkOf(s.Toolchain)
	before := make(map[string]time.Time, len(projects))
	for _, project := range projects {
		newest, err := newestInput(project)
		if err != nil {
			return fmt.Errorf("farmlisten: read the project to restore: %w", err)
		}
		before[project] = newest
	}
	for _, project := range referencingFirst(projects) {
		// The restore of a project also restores the projects it references.
		current, err := hasCurrentRestore(project, sdk, s.Restored)
		if err != nil {
			return err
		}
		if current {
			continue
		}
		if err := s.restoreProject(ctx, project, before, sdk); err != nil {
			return err
		}
	}
	return nil
}

// referencingFirst returns projects, .NET project files, with those that no other of them references first.
func referencingFirst(projects []string) []string {
	referenced := map[string]bool{}
	for _, project := range projects {
		found, _ := referencedProjects(project)
		for _, reference := range found {
			referenced[reference] = true
		}
	}
	var first, rest []string
	for _, project := range projects {
		if referenced[project] {
			rest = append(rest, project)
		} else {
			first = append(first, project)
		}
	}
	return slices.Concat(first, rest)
}

// runRestore runs `dotnet restore` of file, a .NET solution or project file, with options.
// A restore that fails leaves the lock files of the source's worktree as they were.
func (s DependencySource) runRestore(ctx context.Context, file string, options ...string) error {
	root := cmp.Or(s.Dir, filepath.Dir(file))
	before, err := readRestoreFiles(root)
	if err != nil {
		return err
	}
	if err := s.startRestore(ctx, file, options...); err != nil {
		// NuGet locks what a failed restore did find, and every later restore from that lock then fails the same way.
		after, readErr := readRestoreFiles(root)
		if readErr != nil {
			return errors.Join(err, readErr)
		}
		_, resetErr := resetLocks(before, after)
		return errors.Join(err, resetErr)
	}
	return nil
}

// startRestore runs `dotnet restore` of file with options and returns its failure with the errors it printed.
func (s DependencySource) startRestore(ctx context.Context, file string, options ...string) error {
	program := s.Program
	if program == "" {
		program = string(s.Language)
	}
	var printed bytes.Buffer
	cmd := spawn.Command(ctx, program, append([]string{"restore", file}, options...)...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = filepath.Dir(file), s.Env, toolchainWaitDelay
	cmd.Stdout, cmd.Stderr = &printed, &printed
	err := spawn.Run(cmd, "toolchain program "+program+" restore "+file)
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return fmt.Errorf("farmlisten: run `dotnet %s`: %w: %s", strings.Join(append([]string{"restore", file}, options...), " "), err,
			restoreFailure(printed.String()))
	}
	return nil
}

// restoreProject restores the .NET project file at project, so that a file beside the project names its packages.
// before holds, for project and others that its restore may cover, the time of the newest input when the call started.
// A project with an input edited since then may still read as not restored.
func (s DependencySource) restoreProject(ctx context.Context, project string, before map[string]time.Time, sdk sdkFramework) error {
	if err := s.runRestore(ctx, project); err != nil {
		return err
	}
	// A build file that only MSBuild can tell, or that cannot be decoded, may name a package to download.
	_, _, doubtful, readErr := readProject(project)
	hidden := doubtful || readErr != nil
	// Such a lock file names the packages, wherever the restore wrote its result.
	// One that only the restore vouches for goes on, so a result beside the project is stamped and stays current.
	if !hidden {
		named, err := lockFileNamesAll(project, sdk, nil)
		if err != nil {
			return err
		}
		if named {
			s.Restored.add(project, before[project])
			return nil
		}
	}
	// An assets file left beside the project by an earlier restore does not show where this one wrote.
	s.Dir = filepath.Dir(project)
	written, err := s.run(ctx, "msbuild", project, "-getProperty:ProjectAssetsFile")
	if err != nil {
		return err
	}
	assetsFile := filepath.Join(s.Dir, objDirName, assetsFileName)
	if written = filepath.Clean(strings.TrimSpace(written)); written != assetsFile {
		if err := checkResultElsewhere(project, written, sdk, hidden); err != nil {
			return err
		}
		s.Restored.add(project, before[project])
		return nil
	}
	s.Restored.add(project, before[project])
	for _, restored := range append(restoredWith(project), project) {
		newest, known := before[restored]
		if !known {
			continue
		}
		if err := stampRestored(filepath.Join(filepath.Dir(restored), objDirName, assetsFileName), restored, newest); err != nil {
			return fmt.Errorf("farmlisten: stamp the restore result of %s: %w", restored, err)
		}
		// Only here is the list of covered projects known to be this restore's own.
		s.Restored.add(restored, newest)
	}
	return nil
}

// checkResultElsewhere returns nil when the lock file of the project file at project names all its packages.
// written is the file the restore just wrote its result to, which is not beside the project.
// hidden tells that a build file of the project may name a package to download without its text showing it.
// The error matches ErrOnlyHere for a project with a lock file and ErrRestoreElsewhere for one without.
func checkResultElsewhere(project, written string, sdk sdkFramework, hidden bool) error {
	dir := filepath.Dir(project)
	// The restore has just brought this lock file in step with the project.
	lockFile, _, err := packlessLock(project, sdk)
	if err != nil {
		return err
	}
	if lockFile != "" && hidden {
		var assets projectAssets
		if err := readJSON(written, &assets); err != nil {
			return fmt.Errorf("farmlisten: read the restore result of %s: %w", project, err)
		}
		if assets.namesDownloads() {
			lockFile = ""
		}
	}
	if lockFile != "" {
		return nil
	}
	if _, locked := restoredAssets(dir).lockFile(dir, project); locked {
		return fmt.Errorf("%w: the project %s names a %s or targets another framework than its SDK's own, and the packages that takes "+
			"are named only in %s, which is not read; way forward: keep the project's %s directory beside it",
			ErrOnlyHere, project, packageDownloadElement, written, objDirName)
	}
	return fmt.Errorf("%w: `dotnet restore %s` writes %s, not %s; "+
		"way forward: set RestorePackagesWithLockFile to true for the project and restore, so a %s stands beside it, "+
		"or keep the project's %s directory beside it", ErrRestoreElsewhere, project, written,
		filepath.Join(dir, objDirName, assetsFileName), packagesLockName, objDirName)
}

// restoredWith returns the other projects that the last restore of the project file at project covered.
// Only those whose restore result lies in the obj directory beside them are among them.
// The restore result of project itself must lie beside it.
func restoredWith(project string) []string {
	var graph struct {
		Projects map[string]struct {
			Restore struct {
				// OutputPath is the directory of the project's restore result.
				OutputPath string `json:"outputPath"`
			} `json:"restore"`
		} `json:"projects"`
	}
	file := filepath.Join(filepath.Dir(project), objDirName, filepath.Base(project)+restoreGraphSuffix)
	if err := readJSON(file, &graph); err != nil {
		netlog.Debug("farmlisten: the projects a restore covered are not read", "project", project, "err", err)
		return nil
	}
	var covered []string
	for other, held := range graph.Projects {
		dir := filepath.Join(filepath.Dir(other), objDirName)
		if other != project && filepath.Clean(held.Restore.OutputPath) == dir && isRegularFile(filepath.Join(dir, assetsFileName)) {
			covered = append(covered, other)
		}
	}
	return covered
}

// restoreFailure returns the distinct error lines of printed, the output of a failed restore, on one line.
// It returns the whole output, trimmed, when no line of it states an error.
func restoreFailure(printed string) string {
	var stated []string
	for line := range strings.Lines(printed) {
		if text := strings.TrimSpace(line); restoreErrorLine.MatchString(text) && !slices.Contains(stated, text) {
			stated = append(stated, text)
		}
	}
	if len(stated) == 0 {
		return strings.TrimSpace(printed)
	}
	return strings.Join(stated, "; ")
}
