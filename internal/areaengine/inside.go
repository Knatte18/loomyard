// inside.go applies the inside test to a process from its `/proc` entries.
// It also finds whether an area's scopes hold any process, and judges which hubs are area hubs.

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

// AreaJudge tells area hubs apart for a caller that judges several hubs at one moment.
// It reads the scope of every process at most once: on the first hub whose area file and switch leave the answer open.
// Judging many hubs so costs one pass over the proc file system instead of one pass per hub.
// Every later answer stands on that one reading, so a judge is made for one pass and then dropped.
// It is not safe for concurrent use.
type AreaJudge struct {
	proc Proc
	// read is true once heldScopes and scopesErr hold the one reading of the processes.
	read       bool
	heldScopes map[string]bool
	scopesErr  error
}

// NewAreaJudge returns a judge that has read no process yet.
func (p Proc) NewAreaJudge() *AreaJudge {
	return &AreaJudge{proc: p}
}

// IsAreaHub reports whether the hub at hubPath, a canonical path, is an area hub.
// Its area is on, with its area file in lymConfigDir and its area.enabled on, or a scope of its area holds a process.
// A hub whose file was removed, or whose switch was turned off, while a process of its area lives stays an area hub.
// A switch that cannot be read counts as on, since processes inside the area write it and could otherwise lift the guard.
// The processes are read at most once for every hub this judge is asked about.
func (j *AreaJudge) IsAreaHub(lymConfigDir, hubPath string) (bool, error) {
	on, err := AreaOn(lymConfigDir, hubPath)
	if err != nil || on {
		return true, nil
	}
	if !j.read {
		j.heldScopes, j.scopesErr = j.proc.heldScopes()
		j.read = true
	}
	if j.scopesErr != nil {
		return false, j.scopesErr
	}
	hubKey := HubKey(hubPath)
	for scope := range j.heldScopes {
		if IsScopeOf(scope, hubKey) {
			return true, nil
		}
	}
	return false, nil
}

// heldScopes answers the set of the scopes that hold a process, by the last element of their cgroup v2 path.
// A scope removed under its process keeps the kernel's ` (deleted)` mark, so it names no live scope.
func (p Proc) heldScopes() (map[string]bool, error) {
	held := map[string]bool{}
	err := p.eachScope(func(_ int, scope string) { held[scope] = true })
	return held, err
}

// processesIn answers the process ids of the processes whose scope match accepts.
func (p Proc) processesIn(match func(scope string) bool) ([]int, error) {
	var pids []int
	err := p.eachScope(func(pid int, scope string) {
		if match(scope) {
			pids = append(pids, pid)
		}
	})
	return pids, err
}

// eachScope reads the scope of every process under Root and hands each process id and scope to visit.
// A process that ends during the scan, or whose cgroup file holds no cgroup v2 line, is skipped.
func (p Proc) eachScope(visit func(pid int, scope string)) error {
	entries, err := os.ReadDir(p.Root)
	if err != nil {
		return fmt.Errorf("area: list the processes under %s: %w", p.Root, err)
	}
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
			return err
		}
		visit(pid, scope)
	}
	return nil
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
