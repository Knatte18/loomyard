// hostprocesses.go finds the lym processes of a hub that run outside its area's scopes, from what the kernel reports.
// No record a process of the hub can write decides which processes it finds.

package areaengine

import (
	"debug/buildinfo"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// LymMainPackage is the main package path lym's Go build info carries.
// It tells a lym binary from a foreign program of the same name.
const LymMainPackage = "github.com/Knatte18/loomyard/cmd/lym"

// IsLymBinary reports whether the file at path is a Go binary whose main package is LymMainPackage.
// A file that cannot be opened or carries no Go build info is none.
// Given the `exe` link of a process, it judges the binary that process runs, even one since replaced on disk.
func IsLymBinary(path string) bool {
	info, err := buildinfo.ReadFile(path)
	return err == nil && info.Path == LymMainPackage
}

// HostProcesses answers the pids of the lym processes working in the hub at hubRoot, outside the area keyed hubKey.
// Such a process has its working directory on or under hubRoot, a canonical path.
// It sits in no scope of that area, and runs a binary isLym accepts, which is given the process's `exe` link.
// The pids in spare are left out.
// A process that ends during the scan is skipped, as is one whose working directory the caller may not read.
func (p Proc) HostProcesses(hubRoot, hubKey string, spare []int, isLym func(exe string) bool) ([]int, error) {
	entries, err := os.ReadDir(p.Root)
	if err != nil {
		return nil, fmt.Errorf("area: list the processes under %s: %w", p.Root, err)
	}
	var found []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || !entry.IsDir() || slices.Contains(spare, pid) {
			continue
		}
		directory := filepath.Join(p.Root, entry.Name())
		cwd, err := os.Readlink(filepath.Join(directory, "cwd"))
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.ESRCH) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("area: read the working directory of process %d: %w", pid, err)
		}
		if !within(strings.TrimSuffix(cwd, deletedSuffix), hubRoot) {
			continue
		}
		scope, err := p.scope(pid)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			continue
		}
		if err != nil && !errors.Is(err, errNoUnifiedCgroup) {
			return nil, err
		}
		if IsScopeOf(strings.TrimSuffix(scope, deletedSuffix), hubKey) {
			continue
		}
		if isLym(filepath.Join(directory, "exe")) {
			found = append(found, pid)
		}
	}
	return found, nil
}
