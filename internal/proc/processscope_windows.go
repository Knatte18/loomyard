// processscope_windows.go stands in for the scope cap of a running process, which Windows has no systemd for.

package proc

import (
	"errors"
	"fmt"
)

// capProcessMemoryPlatform always fails: Windows has no user manager to start a scope.
func capProcessMemoryPlatform(int, string, int64) (string, error) {
	return "", fmt.Errorf("%w: %w", ErrMemoryCap, errors.ErrUnsupported)
}

// capScopePlatform always fails: Windows has no user manager to start a scope.
func capScopePlatform(int, string, int64, uint64, bool) (string, error) {
	return "", fmt.Errorf("%w: %w", ErrMemoryCap, errors.ErrUnsupported)
}

// startScopePlatform always fails: Windows has no user manager to start a scope.
func startScopePlatform(int, string) (string, error) {
	return "", errors.ErrUnsupported
}

// stopScopePlatform always fails: Windows has no user manager to stop a unit.
func stopScopePlatform(string) error {
	return errors.ErrUnsupported
}

// unitsWithPrefixPlatform always fails: Windows has no user manager to list units.
func unitsWithPrefixPlatform(string) ([]string, error) {
	return nil, errors.ErrUnsupported
}

// processOOMKillsPlatform always fails: Windows has no cgroup to read.
func processOOMKillsPlatform(int) (string, int, error) {
	return "", 0, errors.ErrUnsupported
}

// oomKillsInCgroupPlatform always fails: Windows has no kernel journal to read.
func oomKillsInCgroupPlatform(string) ([]OOMKill, error) {
	return nil, errors.ErrUnsupported
}
