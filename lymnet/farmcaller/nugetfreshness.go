// nugetfreshness.go tells whether what a restore of a .NET project wrote still holds:
// by its age beside every file that decides the project's packages, or by a record of the restore.

package farmcaller

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// nugetConfigNames are the names NuGet reads a directory's settings file under.
var nugetConfigNames = []string{"nuget.config", "NuGet.config", "NuGet.Config"}

// RestoreRecord holds the .NET projects that have been restored, for as long as their inputs stay as they were then.
// The zero value holds none and is ready for use, also by several goroutines at once.
// A nil one stays empty.
type RestoreRecord struct {
	// mu guards projects.
	mu sync.Mutex
	// projects holds, by each project file's path, when its newest input was written as its restore started.
	projects map[string]time.Time
}

// add records that project was restored from inputs of which the newest was written at newest.
func (r *RestoreRecord) add(project string, newest time.Time) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.projects == nil {
		r.projects = map[string]time.Time{}
	}
	r.projects[project] = newest
}

// holds reports whether the record holds project and no newer input of it has been written since its restore.
func (r *RestoreRecord) holds(project string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	restored, held := r.projects[project]
	r.mu.Unlock()
	if !held {
		return false
	}
	newest, err := newestInput(project)
	return err == nil && newest.Equal(restored)
}

// newestInput returns when the last changed of the files that decide the packages of project was written.
// Those are the .NET project file at project and the build files read into it.
// Each NuGet settings file and shared build file in its directory or one above it is among them too.
// A shared build file is a Directory.Build.props, Directory.Build.targets or Directory.Packages.props.
// Any other imported build file whose path only MSBuild can tell is not among them,
// so the age of no file tells whether a project with such an import is restored.
func newestInput(project string) (time.Time, error) {
	info, err := os.Stat(project)
	if err != nil {
		return time.Time{}, err
	}
	newest := info.ModTime()
	// A build file that cannot be parsed still counts by its age.
	_, files, _, _ := readProject(project)
	// MSBuild reads an outer shared file when the nearer one imports it, in forms that only it can tell.
	above := filesAbove(filepath.Dir(project), slices.Concat(nugetConfigNames, sharedBuildFiles))
	for _, file := range append(files, above...) {
		if info, err := os.Stat(file); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest, nil
}

// filesAbove returns the files with one of names in the directory dir and in every directory above it.
func filesAbove(dir string, names []string) []string {
	var files []string
	for {
		for _, name := range names {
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

// hasCurrentResult reports whether the restore result in the obj directory of the project file at project is current:
// it exists and is not older than any file that decides the project's packages.
func hasCurrentResult(project string) bool {
	written, err := os.Stat(filepath.Join(filepath.Dir(project), objDirName, assetsFileName))
	if err != nil {
		return false
	}
	newest, err := newestInput(project)
	return err == nil && !written.ModTime().Before(newest)
}

// stampRestored sets the time of file, the restore result of project, so that it tells its age.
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
