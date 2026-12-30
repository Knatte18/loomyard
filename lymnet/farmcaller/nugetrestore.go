// nugetrestore.go restores the .NET projects of a worktree whose NuGet packages no file names yet.

package farmcaller

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/spawn"
)

// restoreErrorLine matches an output line of a restore that states an error with its code, such as `error NU1101:`.
var restoreErrorLine = regexp.MustCompile(`\berror\s+[A-Z]+[0-9]+\s*:`)

// ErrRestoreElsewhere marks a restore that succeeds but leaves no restore result beside its project.
var ErrRestoreElsewhere = errors.New("farmlisten: the restore succeeded but wrote its result elsewhere")

// UnrestoredError says that the packages of some .NET projects of a worktree are unknown.
// None of them has a current restore result or a lock file that names them all.
type UnrestoredError struct {
	// Projects are the paths of the project files, never empty.
	Projects []string
}

// Error implements error, with the way forward.
func (e *UnrestoredError) Error() string {
	return fmt.Sprintf("farmlisten: no lock file and no current restore result names the packages of %s; "+
		"way forward: run `dotnet restore` in the worktree", strings.Join(e.Projects, ", "))
}

// RestoreProjects restores the .NET project files at projects, so the worktree names their packages.
// The restore also fetches the packages this machine lacks.
// Each project is restored in its own directory, and one that already has a current restore result is left as it is.
// A failed restore leaves the lock files of the source's worktree as they were.
// The source needs no commands.
func (s DependencySource) RestoreProjects(ctx context.Context, projects []string) error {
	sdk := sdkFrameworkOf(s.Toolchain)
	for _, project := range projects {
		// The restore of a project also restores the projects it references.
		current, err := hasCurrentRestore(project, sdk)
		if err != nil {
			return err
		}
		if current {
			continue
		}
		if err := s.restoreProject(ctx, project, sdk); err != nil {
			return err
		}
	}
	return nil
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
// A project file edited during the restore may still read as not restored.
func (s DependencySource) restoreProject(ctx context.Context, project string, sdk sdkFramework) error {
	before, err := os.Stat(project)
	if err != nil {
		return fmt.Errorf("farmlisten: read the project to restore: %w", err)
	}
	if err := s.runRestore(ctx, project); err != nil {
		return err
	}
	// Such a lock file names the packages, wherever the restore wrote its result.
	if named, err := lockFileNamesAll(project, sdk); err != nil || named {
		return err
	}
	// An assets file left beside the project by an earlier restore does not show where this one wrote.
	s.Dir = filepath.Dir(project)
	written, err := s.run(ctx, "msbuild", project, "-getProperty:ProjectAssetsFile")
	if err != nil {
		return err
	}
	assetsFile := filepath.Join(s.Dir, objDirName, assetsFileName)
	if written = filepath.Clean(strings.TrimSpace(written)); written != assetsFile {
		if _, locked := restoredAssets(s.Dir).lockFile(s.Dir, project); locked {
			return fmt.Errorf("%w: the project %s targets another framework than its SDK's own, and the targeting packs that takes "+
				"are named only in %s, which is not read; way forward: keep the project's %s directory beside it",
				ErrOnlyHere, project, written, objDirName)
		}
		return fmt.Errorf("%w: `dotnet restore %s` writes %s, not %s; "+
			"way forward: set RestorePackagesWithLockFile to true for the project and restore, so a %s stands beside it, "+
			"or keep the project's %s directory beside it", ErrRestoreElsewhere, project, written, assetsFile, packagesLockName, objDirName)
	}
	if err := stampRestoreResult(assetsFile, project, before); err != nil {
		return fmt.Errorf("farmlisten: stamp the restore result of %s: %w", project, err)
	}
	return nil
}

// stampRestoreResult sets the time of assetsFile, the restore result of project, so that it tells whether it is current.
// before is the project file as it was when its restore started.
// A project file edited since then reads as not restored, and any other as restored.
func stampRestoreResult(assetsFile, project string, before fs.FileInfo) error {
	assets, err := os.Stat(assetsFile)
	if err != nil {
		return err
	}
	after, err := os.Stat(project)
	if err != nil {
		return err
	}
	// NuGet leaves the assets file untouched when the restore changes nothing in it,
	// so a project file that is only newer would still read as not restored.
	if after.ModTime().Equal(before.ModTime()) && !assets.ModTime().Before(before.ModTime()) {
		return nil
	}
	return os.Chtimes(assetsFile, before.ModTime(), before.ModTime())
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
