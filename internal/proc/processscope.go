// processscope.go caps the memory of a process that is already running and reads the OOM kills its scope saw.

package proc

// OOMKill is one process the kernel's OOM killer ended.
type OOMKill struct {
	// PID is the pid the killed process had.
	PID int
	// Name is the command name the kernel logged for it.
	Name string
}

// CapProcessMemory moves the running process pid into a new transient scope named unit.
// The scope caps the memory at limit bytes and allows no swap.
// It exists so a long-lived process tree, such as an agent's pane, has a runaway descendant killed inside its scope.
// The kill happens before the host runs out of memory.
// Every process pid starts from then on joins the scope; one it started before stays where it was.
// The scope's OOM policy is continue, so a kill at the cap ends the process the kernel picks and nothing else.
// The scope is collected once it empties.
// The scope is delegated, so a program in the tree may make child cgroups below it.
// A confinement that freezes and kills what it starts needs such a child cgroup.
// It returns the scope's cgroup path below the cgroup v2 mount.
// An error wraps ErrMemoryCap and names its cause.
// A cause is an environment that names no user bus, whose error also wraps ErrNoUserBus.
// Another is no `busctl` on PATH.
// A third is a user manager that refuses the scope or never moves the process.
// A fourth is a user manager that does not hand the memory controller to its scopes.
// On Windows it always returns an error that wraps ErrMemoryCap and errors.ErrUnsupported.
func CapProcessMemory(pid int, unit string, limit int64) (cgroup string, err error) {
	return capProcessMemoryPlatform(pid, unit, limit)
}

// LowCPUWeight is the CPU weight of a scope that yields the CPU, against the default of 100.
// Sibling cgroups share a busy CPU in proportion to their weights, whatever the nice values inside them.
// So the processes of another cgroup, such as a desktop application, take nearly all of it before the scope's.
const LowCPUWeight uint64 = 1

// CapScope moves the running process pid into a new transient scope named unit with the OOM policy continue.
// It exists so the supervisor of a closed area makes a capped scope for a process of the area.
// A limit above 0 caps the scope's memory at limit bytes with no swap, and a cpuWeight above 0 sets its CPU weight.
// With delegate set the scope is delegated, so a process in it may make child cgroups below it.
// It asks the systemd user manager even where an AreaCapper is installed.
// It returns the scope's cgroup path below the cgroup v2 mount, once pid has joined it and its limit holds.
// An error wraps ErrMemoryCap and names its cause.
// An error for an environment that names no user bus also wraps ErrNoUserBus.
// On Windows it always returns an error that wraps ErrMemoryCap and errors.ErrUnsupported.
func CapScope(pid int, unit string, limit int64, cpuWeight uint64, delegate bool) (cgroup string, err error) {
	return capScopePlatform(pid, unit, limit, cpuWeight, delegate)
}

// StartScope moves the running process pid into a new transient scope named unit that sets no memory property.
// It exists so the supervisor of a closed area and an attach client run in scopes of their own.
// An operator can stop such a scope by name.
// It returns the scope's cgroup path below the cgroup v2 mount.
// An error names its cause, and one for an environment that names no user bus also wraps ErrNoUserBus.
// On Windows it always returns errors.ErrUnsupported.
func StartScope(pid int, unit string) (cgroup string, err error) {
	return startScopePlatform(pid, unit)
}

// StopScope stops the unit named unit in the systemd user manager, ending every process in it.
// It returns once the manager has queued the stop, and a unit that is not loaded is no error.
// An error names its cause, and one for an environment that names no user bus also wraps ErrNoUserBus.
// On Windows it always returns errors.ErrUnsupported.
func StopScope(unit string) error {
	return stopScopePlatform(unit)
}

// UnitsWithPrefix returns the names of the loaded units of the systemd user manager whose names open with prefix.
// An error names its cause, and one for an environment that names no user bus also wraps ErrNoUserBus.
// On Windows it always returns errors.ErrUnsupported.
func UnitsWithPrefix(prefix string) ([]string, error) {
	return unitsWithPrefixPlatform(prefix)
}

// ProcessOOMKills returns the cgroup of process pid and the count of processes the kernel's OOM killer ended in it.
// The count covers a kill at the cgroup's own limit and one at the limit of a cgroup above it or of the host.
// On Windows it always returns errors.ErrUnsupported.
func ProcessOOMKills(pid int) (cgroup string, kills int, err error) {
	return processOOMKillsPlatform(pid)
}

// OOMKillsInCgroup returns the processes of cgroup that the current boot's kernel journal records as OOM-killed.
// It returns them oldest first.
// cgroup is a path below the cgroup v2 mount, as CapProcessMemory and ProcessOOMKills return it.
// A journal that records none returns none.
// So does a journal the caller may not read, as outside the adm and systemd-journal groups.
// An error names a journal that could not be read at all.
// On Windows it always returns errors.ErrUnsupported.
func OOMKillsInCgroup(cgroup string) ([]OOMKill, error) {
	return oomKillsInCgroupPlatform(cgroup)
}
