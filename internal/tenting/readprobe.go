// readprobe.go gathers the paths a check probes for reading and reads back which of them the started program can read.

package tenting

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// readLinePrefix opens each line on which the probe script names a read path the started program can read.
const readLinePrefix = "read "

// NodeConfigFiles answers the npm config files of the Node installs fnm keeps under home, an absolute directory.
// Such a file can hold a registry token.
// They are each install's global `etc/npmrc` and npm's builtin `lib/node_modules/npm/npmrc`, where they exist, sorted.
func NodeConfigFiles(home string) []string {
	versions := filepath.Join(home, ".local", "share", "fnm", "node-versions")
	// A machine with no fnm, or one whose directory the user cannot list, has no install to look in.
	entries, _ := os.ReadDir(versions)
	var files []string
	for _, entry := range entries {
		install := filepath.Join(versions, entry.Name(), "installation")
		for _, path := range []string{
			filepath.Join(install, "etc", "npmrc"),
			filepath.Join(install, "lib", "node_modules", "npm", "npmrc"),
		} {
			if _, err := os.Lstat(path); err == nil {
				files = append(files, path)
			}
		}
	}
	slices.Sort(files)
	return files
}

// readTargets answers each path of readGuarded, and after a directory every file and directory beneath it.
// A path that is a link to a directory is walked at its target, and each path beneath it is named under the link.
// The walk beneath follows no further link, and what lies under a directory this process cannot list is left out.
func readTargets(readGuarded []string) []string {
	var targets []string
	for _, root := range readGuarded {
		targets = append(targets, root)
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			continue
		}
		resolved, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		_ = filepath.WalkDir(resolved, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				// A directory that cannot be listed was already taken itself, and nothing beneath it is.
				return fs.SkipDir
			}
			if path != resolved {
				targets = append(targets, filepath.Join(root, strings.TrimPrefix(path, resolved)))
			}
			return nil
		})
	}
	return targets
}

// readableOf answers each path of reads that the probe's output names after readLinePrefix on a line of its own.
// The paths come in reads' order.
func readableOf(output string, reads []string) []string {
	named := map[string]bool{}
	for line := range strings.Lines(output) {
		if path, found := strings.CutPrefix(strings.TrimSuffix(line, "\n"), readLinePrefix); found {
			named[path] = true
		}
	}
	var readable []string
	for _, path := range reads {
		if named[path] {
			readable = append(readable, path)
			delete(named, path)
		}
	}
	return readable
}
