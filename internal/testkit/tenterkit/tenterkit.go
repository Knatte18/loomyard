// Package tenterkit writes the files a tenter start leaves in its registration directory under a runtime directory.
// A test that hands a process that runtime directory makes the process see a start as registered,
// so its git children run under tenter's freeze verb.
package tenterkit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// RegisterStaleStart writes the registration of a start over tree into tenter's registration directory under runtimeDir.
// The start's socket and cgroup do not exist and its file is unlocked, so it reads as a start that died unsettled.
// It fails tb when the registration directory exists already or a file cannot be written.
func RegisterStaleStart(tb testing.TB, runtimeDir, tree string) {
	tb.Helper()
	dir := filepath.Join(runtimeDir, "tenter")
	if err := os.Mkdir(dir, 0o700); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lock"), nil, 0o600); err != nil {
		tb.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{
		"Trees":  []string{tree},
		"Writes": []string{},
		"Cgroup": filepath.Join(runtimeDir, "tenter-gone"),
		"Socket": filepath.Join(runtimeDir, "tenter-gone.sock"),
	})
	if err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tenter-gone.json"), body, 0o600); err != nil {
		tb.Fatal(err)
	}
}
