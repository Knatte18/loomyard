// installed.go reads Claude Code's record of installed plugins and names a plugin's cache directory.

package lymrelease

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// InstalledPluginsPath is Claude Code's installed-plugins record, relative to the home directory.
// It is only ever read.
const InstalledPluginsPath = ".claude/plugins/installed_plugins.json"

// The entries Claude Code itself writes at the top of a plugin's cache directory, which are no part of the plugin.
const (
	// inUseDir holds one marker for each session that has the plugin loaded.
	inUseDir = ".in_use"
	// orphanedMarker marks a cached version that no install uses any more.
	orphanedMarker = ".orphaned_at"
)

// PluginCacheDir returns the Claude Code cache directory of the plugin ref under the home directory home.
func PluginCacheDir(home string, ref PluginRef) string {
	return filepath.Join(home, ".claude", "plugins", "cache", ref.Marketplace, ref.Name, ref.Version)
}

// PluginInstalled reports whether Claude Code's record under home names the plugin ref at its version.
// A missing record names nothing.
// It returns an error when the record cannot be read or decoded.
func PluginInstalled(home string, ref PluginRef) (bool, error) {
	data, err := os.ReadFile(filepath.Join(home, InstalledPluginsPath))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the installed-plugins record: %w", err)
	}
	type install struct {
		Version string `json:"version"`
	}
	var record struct {
		Plugins map[string][]install `json:"plugins"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return false, fmt.Errorf("decode the installed-plugins record: %w", err)
	}
	installs := record.Plugins[ref.Name+"@"+ref.Marketplace]
	return slices.ContainsFunc(installs, func(i install) bool { return i.Version == ref.Version }), nil
}
