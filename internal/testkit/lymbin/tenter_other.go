//go:build !linux

// tenter_other.go skips a test that needs a tenter, which runs on Linux only.

package lymbin

import "testing"

// InstallTenter skips the test: tenter runs on Linux only.
func InstallTenter(t *testing.T) string {
	t.Helper()
	t.Skip("tenter runs on Linux only")
	return ""
}

// ApproveTenter skips the test: tenter runs on Linux only.
func ApproveTenter(t *testing.T, tenter, configDir string) {
	t.Helper()
	t.Skip("tenter runs on Linux only")
}
