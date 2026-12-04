// inside.go applies the inside test to a process from its `/proc` entries.
// It also finds whether an area's scopes hold any process.

package areaengine

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// HostProcRoot is the mount point of the proc file system the inside test reads.
const HostProcRoot = "/proc"

// deletedSuffix is what the kernel appends to a cgroup path once its cgroup is removed under an unreaped process.
const deletedSuffix = " (deleted)"

// seccompFiltersField is the line of `/proc/<pid>/status` that counts the seccomp filters the process carries.
const seccompFiltersField = "Seccomp_filters:"

// unifiedCgroupPrefix opens the cgroup v2 line of `/proc/<pid>/cgroup`.
const unifiedCgroupPrefix = "0::"

// Proc reads the inside test's facts from a proc file system mounted at Root.
type Proc struct {
	// Root is the proc file system's mount point, HostProcRoot outside a test.
	Root string
}

// HostProc returns the Proc of this machine's proc file system.
func HostProc() Proc {
	return Proc{Root: HostProcRoot}
}

// Area answers the hub key of the area the process pid is inside, and false when it is inside none.
// A process is inside an area when it carries a seccomp filter and its cgroup is a scope of that area.
// It fails when the process's status cannot be read, which includes a process that is gone.
// It also fails when a process that carries a seccomp filter has a cgroup that cannot be read.
func (p Proc) Area(pid int) (string, bool, error) {
	filters, err := p.seccompFilters(pid)
	if err != nil {
		return "", false, err
	}
	if filters < 1 {
		return "", false, nil
	}
	scope, err := p.scope(pid)
	if err != nil {
		return "", false, err
	}
	hubKey, found := ParseScope(strings.TrimSuffix(scope, deletedSuffix))
	return hubKey, found, nil
}

// InsideOtherArea reports whether the process pid is inside the area of a hub other than the one keyed hubKey.
// It fails as Area does.
func (p Proc) InsideOtherArea(pid int, hubKey string) (bool, error) {
	filters, err := p.seccompFilters(pid)
	if err != nil {
		return false, err
	}
	if filters < 1 {
		return false, nil
	}
	scope, err := p.scope(pid)
	if err != nil {
		return false, err
	}
	scope = strings.TrimSuffix(scope, deletedSuffix)
	_, inArea := ParseScope(scope)
	return inArea && !IsScopeOf(scope, hubKey), nil
}

// Self answers the hub key of the area this process runs inside, and false when it runs inside none.
// Off Linux no process runs inside an area.
func (p Proc) Self() (string, bool, error) {
	if runtime.GOOS != "linux" {
		return "", false, nil
	}
	return p.Area(os.Getpid())
}

// ScopeHoldsProcess reports whether any process sits in a scope of the area of the hub keyed hubKey.
// A process whose scope was removed under it counts for no scope, and a process that ends during the scan is skipped.
func (p Proc) ScopeHoldsProcess(hubKey string) (bool, error) {
	pids, err := p.processesIn(func(scope string) bool { return IsScopeOf(scope, hubKey) })
	return len(pids) > 0, err
}

// ScopeMembers answers the process ids of the processes that sit in the scope named unit.
// It skips what ScopeHoldsProcess skips.
func (p Proc) ScopeMembers(unit string) ([]int, error) {
	return p.processesIn(func(scope string) bool { return scope == unit })
}

// processesIn answers the process ids of the processes whose scope match accepts.
func (p Proc) processesIn(match func(scope string) bool) ([]int, error) {
	entries, err := os.ReadDir(p.Root)
	if err != nil {
		return nil, fmt.Errorf("area: list the processes under %s: %w", p.Root, err)
	}
	var pids []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || !entry.IsDir() {
			continue
		}
		scope, err := p.scope(pid)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) || errors.Is(err, errNoUnifiedCgroup) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if match(scope) {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

// errNoUnifiedCgroup marks a cgroup file with no cgroup v2 line.
var errNoUnifiedCgroup = errors.New("area: the cgroup file holds no cgroup v2 line")

// seccompFilters answers the count of seccomp filters the process pid carries, 0 for a kernel that does not count them.
func (p Proc) seccompFilters(pid int) (int, error) {
	path := filepath.Join(p.Root, strconv.Itoa(pid), "status")
	value, found, err := readField(path, seccompFiltersField)
	if err != nil || !found {
		return 0, err
	}
	count, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("area: %s holds %s %q, which is no count: %w", path, seccompFiltersField, value, err)
	}
	return count, nil
}

// scope answers the last element of the cgroup v2 path of the process pid, as the kernel writes it.
// A ` (deleted)` mark is included.
func (p Proc) scope(pid int) (string, error) {
	path := filepath.Join(p.Root, strconv.Itoa(pid), "cgroup")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("area: read %s: %w", path, err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if cgroup, found := strings.CutPrefix(line, unifiedCgroupPrefix); found {
			if at := strings.LastIndex(cgroup, "/"); at >= 0 {
				return cgroup[at+1:], nil
			}
			return cgroup, nil
		}
	}
	return "", fmt.Errorf("%w: %s", errNoUnifiedCgroup, path)
}

// readField answers the trimmed value of the line of the file at path that opens with field.
func readField(path, field string) (string, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", false, fmt.Errorf("area: read %s: %w", path, err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if value, found := strings.CutPrefix(scanner.Text(), field); found {
			return strings.TrimSpace(value), true, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", false, fmt.Errorf("area: read %s: %w", path, err)
	}
	return "", false, nil
}
