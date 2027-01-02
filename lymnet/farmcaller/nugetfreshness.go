// nugetfreshness.go tells by age whether what a restore of a .NET project wrote still holds:
// it is compared with every file that decides the project's packages.

package farmcaller

import (
	"os"
	"path/filepath"
	"time"
)

// nugetConfigNames are the names NuGet reads a directory's settings file under.
var nugetConfigNames = []string{"nuget.config", "NuGet.config", "NuGet.Config"}

// newestInput returns when the last changed of the files that decide the packages of project was written.
// Those are the .NET project file at project and the build files read into it.
// Each NuGet settings file in its directory or one above it is among them too.
// A build file whose path only MSBuild can tell is not among them.
func newestInput(project string) (time.Time, error) {
	info, err := os.Stat(project)
	if err != nil {
		return time.Time{}, err
	}
	newest := info.ModTime()
	// A build file that cannot be parsed still counts by its age.
	_, files, _ := readProject(project)
	for _, file := range append(files, settingsFilesAbove(filepath.Dir(project))...) {
		if info, err := os.Stat(file); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest, nil
}

// settingsFilesAbove returns the NuGet settings files in the directory dir and in every directory above it.
func settingsFilesAbove(dir string) []string {
	var files []string
	for {
		for _, name := range nugetConfigNames {
			if file := filepath.Join(dir, name); isRegularFile(file) {
				files = append(files, file)
			}
		}
		if dir == filepath.Dir(dir) {
			return files
		}
		dir = filepath.Dir(dir)
	}
}

// newerThanInputs reports whether file exists and is not older than any file that decides the packages of project.
// A restore of project, a .NET project file, writes file.
func newerThanInputs(file, project string) bool {
	written, err := os.Stat(file)
	if err != nil {
		return false
	}
	newest, err := newestInput(project)
	return err == nil && !written.ModTime().Before(newest)
}

// hasCurrentResult reports whether the restore result in the obj directory of the project file at project is current.
func hasCurrentResult(project string) bool {
	return newerThanInputs(filepath.Join(filepath.Dir(project), objDirName, assetsFileName), project)
}

// stampRestored sets the time of file, which a restore of project wrote or found right, so that it tells its age.
// before is the time of the project's newest input when the restore started.
// A project with an input edited since then reads as not restored, and any other as restored.
func stampRestored(file, project string, before time.Time) error {
	written, err := os.Stat(file)
	if err != nil {
		return err
	}
	after, err := newestInput(project)
	if err != nil {
		return err
	}
	// NuGet leaves a file untouched when the restore changes nothing in it,
	// so a project with an input that is only newer would still read as not restored.
	if after.Equal(before) && !written.ModTime().Before(before) {
		return nil
	}
	return os.Chtimes(file, before, before)
}
