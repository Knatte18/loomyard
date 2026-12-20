// ramroot.go sizes the farm's RAM root from the farm machine's memory, its run slots and the size the operator set.

package peerengine

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Knatte18/lymnet/internal/records"
)

const (
	// FarmRAMRootLeastMB is the least size of the farm's RAM root in MB, whatever memory the machine has.
	FarmRAMRootLeastMB = 16 << 10
	// slotMemoryMB is the memory in MB the test processes of one run slot are taken to need.
	slotMemoryMB = 2 << 10
	// machineReserveMB is the memory in MB kept for the farm machine's own processes beside the runs and the RAM root.
	machineReserveMB = 4 << 10
	// windowsReserveMB is the memory in MB of a WSL farm machine's Windows host kept for Windows beside WSL.
	windowsReserveMB = 8 << 10
	// ramRootSizeToleranceMB is the largest difference in MB that counts as none between a mounted root and a sized one.
	// The memory WSL reports can shift by a few MB between kernel builds, which moves the size with it.
	ramRootSizeToleranceMB = 256
	// threadsPerSlot is how many hardware threads one run slot takes.
	threadsPerSlot = 8
)

// DefaultSlots returns the run slots that suit a machine with threads hardware threads:
// two per 16 threads, and at least one.
// It is the count an operator weighs the sum of a machine's approved caps against.
func DefaultSlots(threads int) int {
	return max(1, threads/threadsPerSlot)
}

// RAMRootSlots returns the run slots the RAM root leaves memory for:
// the sum of the approved peers' caps, or two per 16 threads, and at least one, while the record approves no peer.
func RAMRootSlots(record Record, threads int) int {
	if pool := record.Pool(); pool > 0 {
		return pool
	}
	return DefaultSlots(threads)
}

// RAMRootMB returns the size in MB of the RAM root of a machine with memoryMB of memory and slots run slots.
// It is overrideMB, the size the operator set, when that is above 0.
// Otherwise it is the memory the slots' test processes and the machine's own processes leave.
// It is never below the least RAM root size.
func RAMRootMB(memoryMB int64, slots int, overrideMB int64) int64 {
	size := memoryMB - runsMemoryMB(slots)
	if overrideMB > 0 {
		size = overrideMB
	}
	return max(FarmRAMRootLeastMB, size)
}

// MemoryNeedMB returns the memory in MB a machine needs for a RAM root of rootMB beside slots run slots.
func MemoryNeedMB(rootMB int64, slots int) int64 {
	return rootMB + runsMemoryMB(slots)
}

// runsMemoryMB returns the memory in MB the test processes of slots run slots and the machine's own processes take.
func runsMemoryMB(slots int) int64 {
	return int64(slots)*slotMemoryMB + machineReserveMB
}

// MachineMemoryMB returns the machine's memory in MB.
// It reads the MemTotal line of meminfo, a file in the form of /proc/meminfo.
func MachineMemoryMB(meminfo string) (int64, error) {
	content, err := os.ReadFile(meminfo)
	if err != nil {
		return 0, fmt.Errorf("read the machine's memory: %w", err)
	}
	for line := range strings.Lines(string(content)) {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[0] != "MemTotal:" || fields[2] != "kB" {
			continue
		}
		kilobytes, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("read the machine's memory: MemTotal %q in %s is no number", fields[1], meminfo)
		}
		return kilobytes >> 10, nil
	}
	return 0, fmt.Errorf("read the machine's memory: %s holds no MemTotal line in kB", meminfo)
}

// RAMRootSize is the size of a machine's RAM root and what it is sized from.
type RAMRootSize struct {
	// MB is the size of the RAM root in MB.
	MB int64
	// MemoryMB is the machine's memory in MB.
	MemoryMB int64
	// Slots are the run slots the size leaves memory for.
	Slots int
	// OverrideMB is the size the operator set, 0 while the size follows the machine's memory.
	OverrideMB int64
}

// SizeRAMRoot returns the size of this machine's RAM root as record, the machine's memory and threads call for.
// threads is the machine's hardware thread count, which sizes the slots while the record approves no peer.
func SizeRAMRoot(dirs Dirs, record Record, threads int) (RAMRootSize, error) {
	memory, err := MachineMemoryMB(dirs.MemInfo)
	if err != nil {
		return RAMRootSize{}, err
	}
	slots := RAMRootSlots(record, threads)
	return RAMRootSize{
		MB: RAMRootMB(memory, slots, record.RAMRootMB), MemoryMB: memory, Slots: slots, OverrideMB: record.RAMRootMB,
	}, nil
}

// SetRAMRoot records sizeMB as the size of this machine's RAM root, or 0 to size it from the machine's memory again.
// It returns the written record, taken under the record's lock.
func SetRAMRoot(dirs Dirs, sizeMB int64) (Record, error) {
	var result Record
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := dropFreedParks(dirs, current)
		next.RAMRootMB = max(sizeMB, 0)
		result = next
		return next, nil
	})
	if err != nil {
		return Record{}, err
	}
	return result, nil
}
