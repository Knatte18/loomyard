// stops.go holds what the guards over a command stopped,
// and the lines and refusals that name a memory cap or a scope that failed.

package gaterun

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/gateslot"
)

// Stops is what the guards over a tier's commands stopped.
type Stops struct {
	// ProcessCap is the process cap's line once it killed the run's processes, empty otherwise.
	ProcessCap string
	// GuardKills holds the memory guard's kill of each test binary it killed.
	GuardKills []GuardKill
	// MemoryCap is the line of a kill at the memory cap of a command's scope, empty otherwise.
	MemoryCap string
}

// MemoryLines returns the memory guard's lines followed by the memory cap line, when there is one.
func (s Stops) MemoryLines() []string {
	var lines []string
	for _, kill := range s.GuardKills {
		lines = append(lines, kill.Line)
	}
	if s.MemoryCap != "" {
		lines = append(lines, s.MemoryCap)
	}
	return lines
}

// SlicePressureOnly reports whether the guards' only stops of the run were the memory guard's slice-pressure kills.
func (s Stops) SlicePressureOnly() bool {
	if len(s.GuardKills) == 0 || s.MemoryCap != "" || s.ProcessCap != "" {
		return false
	}
	for _, kill := range s.GuardKills {
		if !kill.Killed.SlicePressure {
			return false
		}
	}
	return true
}

// Stopped reports whether any guard stopped part of the run.
func (s Stops) Stopped() bool {
	return s.ProcessCap != "" || len(s.MemoryLines()) > 0
}

// TierMemoryCapLine returns the line for a tier run once the kernel killed a process of it at its memory cap.
func TierMemoryCapLine(tier string, memoryMB int) string {
	capKey := tierKeyName(tier, TierMemoryMBLeaf)
	return fmt.Sprintf("gate test: %s held more than its %s of %d MB, its builds and test binaries together, "+
		"so the kernel killed the largest of them and the run fails; "+
		"way forward: find the package whose tests hold memory without bound and fix it, then re-run the same command, "+
		"or raise %s with \"lym config gate\" from the prime%s", tier, capKey, memoryMB, capKey, gateslot.RoleClause)
}

// CarriedCapKillLine returns the line of a shell, named by what, that had a process killed at the session's memory cap.
// ownCapKey is the config key that gives the shell a cap of its own, "" for a shell that has no such key.
// sessionCapKey is the config key that caps the session's memory.
func CarriedCapKillLine(what, ownCapKey, sessionCapKey string) string {
	ownCap := ""
	if ownCapKey != "" {
		ownCap = fmt.Sprintf(", or set %s with \"lym config gate\" from the prime", ownCapKey)
	}
	return fmt.Sprintf("gate test: %s had a process killed by the kernel at the memory cap of the session the verb runs in, "+
		"which its scope carries; way forward: find what holds memory without bound and fix it, then re-run the same command%s, "+
		"or raise that session's cap and re-run from a session started under it, for an agent pane one launched after an edit of %s%s",
		what, ownCap, sessionCapKey, gateslot.RoleClause)
}

// TierMemoryCapRefusal returns the refusal of a tier whose command did not run under its memory cap of memoryMB.
// err wraps proc.ErrMemoryCap and says why: a scope that never ran the command, or a cap that could not be set.
func TierMemoryCapRefusal(tier string, memoryMB int, dir string, err error) string {
	capKey := tierKeyName(tier, TierMemoryMBLeaf)
	return fmt.Sprintf("gate test: the command of %s in %s did not run under its %s of %d MB: %v; "+
		"way forward: run from a session that reaches the systemd user manager, which must hand the memory controller to its scopes, "+
		"or remove %s with \"lym config gate\" from the prime, then re-run the same command%s", tier, dir, capKey, memoryMB, err, capKey, gateslot.RoleClause)
}

// ScopeStartRefusal returns the refusal of a shell, named by what, that did not start in dir in its low-CPU-weight scope.
// Such a scope keeps any memory cap of the session that started the run, so a shell it failed is not run outside it.
func ScopeStartRefusal(what, dir string, err error) string {
	return fmt.Sprintf("gate test: %s in %s did not start in a scope of its own: %v; "+
		"way forward: run from a session that reaches the systemd user manager, which must hand the memory controller to its scopes, "+
		"then re-run the same command", what, dir, err)
}
