// nugetlock.go tells what a .NET project's lock file and restore result say of its packages:
// where the lock file lies, whether the packages are all named, and whether a farm can restore them.

package farmcaller

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// isLockFileName reports whether name is one NuGet gives the lock file of a project that names none itself.
func isLockFileName(name string) bool {
	return name == packagesLockName || strings.HasPrefix(name, packagesLockPrefix) && strings.HasSuffix(name, packagesLockSuffix)
}

// restoredAssets returns the restore result of the project in projectDir.
// It is the zero projectAssets when no readable result lies there.
func restoredAssets(projectDir string) projectAssets {
	var assets projectAssets
	if err := readJSON(filepath.Join(projectDir, objDirName, assetsFileName), &assets); err != nil {
		return projectAssets{}
	}
	return assets
}

// folders returns the folders the restore of assets read packages from.
func (a projectAssets) folders() folderList {
	return listFolders(append([]string{a.Project.Restore.PackagesPath}, a.Project.Restore.FallbackFolders...)...)
}

// lockFile returns the lock file of the project whose restore result is a.
// dir is the project's directory and projectFile the name or path of its file.
// It reports false when the lock file does not exist.
func (a projectAssets) lockFile(dir, projectFile string) (string, bool) {
	if named := a.Project.Restore.LockProperties.LockFilePath; named != "" {
		file := worktreePath(dir, named)
		return file, isRegularFile(file)
	}
	name := strings.TrimSuffix(filepath.Base(projectFile), filepath.Ext(projectFile))
	file := filepath.Join(dir, packagesLockPrefix+strings.ReplaceAll(name, " ", "_")+packagesLockSuffix)
	if isRegularFile(file) {
		return file, true
	}
	file = filepath.Join(dir, packagesLockName)
	return file, isRegularFile(file)
}

// addLockBeside adds the packages of the lock file at file, which lies in the project directory dir.
// It adds none when the project there names another lock file.
func (r restoredPackages) addLockBeside(dir, file string) error {
	assets := restoredAssets(dir)
	if named := assets.Project.Restore.LockProperties.LockFilePath; named != "" && worktreePath(dir, named) != file {
		return nil
	}
	return r.in(assets.folders()).addLock(file)
}

// addRestoreResult adds the packages that the assets file at file names.
// The file is the restore result of the project in projectDir.
// They go to locked when the project has a lock file, whose packages are added too, and otherwise to unlocked.
func addRestoreResult(locked, unlocked restoredPackages, projectDir, file string) error {
	var assets projectAssets
	if err := readJSON(file, &assets); err != nil {
		return err
	}
	lockFile, held := assets.lockFile(projectDir, assets.Project.Restore.ProjectPath)
	if !held {
		unlocked.addAssets(assets, assets.folders())
		return nil
	}
	// A restore from a lock file takes the locked versions, so the cache may never have held a lower bound.
	packages := locked.in(assets.folders())
	packages.addResolved(assets)
	return packages.addLock(lockFile)
}

// raisedVersionCode is the code of NuGet's warning that no package source holds the lowest version a range admits.
// The restore then takes a higher one.
const raisedVersionCode = "NU1603"

// checkUnlockedVersions returns an error for the first of projects with a version only a package source tells.
// Such is a floating version, and one taken since no source holds the lowest version asked for.
// A project with a lock file has none.
// projects are .NET project files, whose current restore results tell, and the error matches ErrOnlyHere.
func checkUnlockedVersions(projects []string) error {
	for _, project := range projects {
		if !hasCurrentResult(project) {
			continue
		}
		dir := filepath.Dir(project)
		assets := restoredAssets(dir)
		if _, locked := assets.lockFile(dir, project); locked {
			continue
		}
		if floating := assets.floatingReferences(); len(floating) > 0 {
			return fmt.Errorf("%w: the project %s takes packages at a floating version (%s) with no lock file, "+
				"and only a package source, which a farm cannot reach, tells which version that is; "+
				"way forward: write the version out, or set RestorePackagesWithLockFile to true for the project and commit its lock file",
				ErrOnlyHere, project, strings.Join(floating, ", "))
		}
		if raised := assets.raisedPackages(); len(raised) > 0 {
			return fmt.Errorf("%w: no package source holds the lowest version that the project %s or a package of it asks for of %s (%s), "+
				"and with no lock file a restore asks a source for that version, which a farm cannot reach; "+
				"way forward: set RestorePackagesWithLockFile to true for the project and commit its lock file",
				ErrOnlyHere, project, strings.Join(raised, ", "), raisedVersionCode)
		}
	}
	return nil
}

// namesDownloads reports whether the restore of a took a package to download for any framework.
func (a projectAssets) namesDownloads() bool {
	for _, framework := range a.Project.Frameworks {
		if len(framework.DownloadDependencies) > 0 {
			return true
		}
	}
	return false
}

// raisedPackages returns the ids of the packages whose lowest version the restore of a found at no source, each once.
// An entry recorded as an error is left out.
func (a projectAssets) raisedPackages() []string {
	raised := map[string]bool{}
	for _, entry := range a.Logs {
		if entry.Code == raisedVersionCode && entry.Level != errorLogLevel {
			raised[entry.LibraryID] = true
		}
	}
	return slices.Sorted(maps.Keys(raised))
}

// floatingReferences returns the packages the project of a references at a floating version, each once as `<id> <range>`.
func (a projectAssets) floatingReferences() []string {
	floating := map[string]bool{}
	for _, framework := range a.Project.Frameworks {
		for name, reference := range framework.Dependencies {
			if strings.Contains(reference.Version, "*") {
				floating[name+" "+reference.Version] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(floating))
}

// sdkFramework returns the target framework whose targeting packs an SDK ships, such as net10.0.
// It returns "" when the SDK's version is not known.
type sdkFramework func() (string, error)

// sdkFrameworkOf returns the sdkFramework of the SDK that toolchain returns, which it reads at most once.
// A nil toolchain names no version.
func sdkFrameworkOf(toolchain ToolchainReader) sdkFramework {
	return sync.OnceValues(func() (string, error) {
		if toolchain == nil {
			return "", nil
		}
		sdk, err := toolchain()
		if err != nil {
			return "", fmt.Errorf("farmlisten: read the SDK the worktree's lock files are judged by: %w", err)
		}
		major, _, found := strings.Cut(sdk.Version, ".")
		if !found {
			return "", nil
		}
		return "net" + major + ".0", nil
	})
}

// unrestoredProjects returns those of projects, .NET project files, whose packages no file names.
func unrestoredProjects(projects []string, sdk sdkFramework, restored *RestoreRecord) ([]string, error) {
	var unrestored []string
	for _, project := range projects {
		current, err := hasCurrentRestore(project, sdk, restored)
		if err != nil {
			return nil, err
		}
		if !current {
			unrestored = append(unrestored, project)
		}
	}
	return unrestored, nil
}

// hasCurrentRestore reports whether the packages of the .NET project file at project are named:
// by an assets file in its obj directory that is not older than any file that decides them, or by its lock file alone.
// An assets file that records an error of its restore names them not.
// Neither names those of a project with an import only MSBuild can tell, unless restored holds the project.
func hasCurrentRestore(project string, sdk sdkFramework, restored *RestoreRecord) (bool, error) {
	// A build file that cannot be parsed is left to the age and the fit below.
	if _, _, doubtful, _ := readProject(project); doubtful && !restored.holds(project) {
		return false, nil
	}
	if hasCurrentResult(project) && restoredWithoutError(project) {
		return true, nil
	}
	return lockFileNamesAll(project, sdk, restored)
}

// restoredWithoutError reports whether the restore result of the project file at project records no error.
func restoredWithoutError(project string) bool {
	// A failed restore writes the assets file too, without the packages it could not find.
	var result struct {
		Logs []struct {
			Level string `json:"level"`
		} `json:"logs"`
	}
	if err := readJSON(filepath.Join(filepath.Dir(project), objDirName, assetsFileName), &result); err != nil {
		return false
	}
	for _, entry := range result.Logs {
		if entry.Level == errorLogLevel {
			return false
		}
	}
	return true
}

// lockFileNamesAll reports whether the .NET project file at project has a lock file that names all its packages.
// Such a lock file needs no pack or download beside it.
// It fits the package references and target frameworks of the project.
// Where their text does not tell, it fits only when restored holds the project.
func lockFileNamesAll(project string, sdk sdkFramework, restored *RestoreRecord) (bool, error) {
	file, lock, err := packlessLock(project, sdk)
	if err != nil || file == "" {
		return false, err
	}
	switch agreementOf(project, lock) {
	case lockMatches:
		return true, nil
	case lockDoubtful:
		return restored.holds(project), nil
	default:
		return false, nil
	}
}

// packlessLock returns the lock file of the .NET project file at project, with its path.
// The path is empty when the project has none, and when it needs a targeting, host or runtime pack.
// So it is when a build file of the project names a package to download.
// No lock file names such a pack or download.
// A project needs no pack when its every target is the framework of sdk itself, with no platform and no runtime.
// With an sdk of no known version it is taken to need none.
func packlessLock(project string, sdk sdkFramework) (string, packagesLock, error) {
	dir := filepath.Dir(project)
	file, held := restoredAssets(dir).lockFile(dir, project)
	if !held || namesDownload(project) {
		return "", packagesLock{}, nil
	}
	own, err := sdk()
	if err != nil {
		return "", packagesLock{}, err
	}
	var lock packagesLock
	if err := readJSON(file, &lock); err != nil {
		return "", packagesLock{}, fmt.Errorf("farmlisten: read the lock file of %s: %w", project, err)
	}
	for target := range lock.Dependencies {
		if own != "" && target != own {
			return "", packagesLock{}, nil
		}
	}
	return file, lock, nil
}
