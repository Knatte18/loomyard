// pathuse_linux.go finds which paths live processes use, read from /proc.

package proc

import (
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// PathsInUse returns those of paths, all absolute, that a live process uses.
// A process uses its working directory, root, executable, open files and the files mapped into its memory.
// It uses a path when one of those is the path or lies below it.
// A process that ends during the scan counts as using nothing, and so does one the caller may not read.
// A Unix socket and a path that a process only holds as text count as no use.
func PathsInUse(paths []string) (map[string]bool, error) {
	if len(paths) == 0 {
		return map[string]bool{}, nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("proc: list /proc: %w", err)
	}
	// The kernel names files by their resolved paths.
	resolved := make(map[string]string, len(paths))
	for _, path := range paths {
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			real = filepath.Clean(path)
		}
		resolved[path] = real
	}
	used := map[string]bool{}
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		for file := range filesOfProcess(filepath.Join("/proc", entry.Name())) {
			for path, real := range resolved {
				if file == real || strings.HasPrefix(file, real+"/") {
					used[path] = true
				}
			}
		}
	}
	return used, nil
}

// filesOfProcess yields the paths of the files the process with the /proc directory processDir uses.
// A path may come more than once.
func filesOfProcess(processDir string) iter.Seq[string] {
	return func(yield func(string) bool) {
		links := []string{"cwd", "root", "exe"}
		// ReadDir returns the entries it read before a failure, so those are used either way.
		descriptors, _ := os.ReadDir(filepath.Join(processDir, "fd"))
		for _, descriptor := range descriptors {
			links = append(links, filepath.Join("fd", descriptor.Name()))
		}
		for _, link := range links {
			target, err := os.Readlink(filepath.Join(processDir, link))
			if err == nil && !yield(target) {
				return
			}
		}
		maps, err := os.ReadFile(filepath.Join(processDir, "maps"))
		if err != nil {
			return
		}
		for line := range strings.Lines(string(maps)) {
			// The path is the last field and the only one that can hold a slash.
			if start := strings.IndexByte(line, '/'); start >= 0 && !yield(strings.TrimSuffix(line[start:], "\n")) {
				return
			}
		}
	}
}
