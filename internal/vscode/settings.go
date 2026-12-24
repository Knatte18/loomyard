// settings.go reads a folder's .vscode/settings.json.

package vscode

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ReadSettings returns the bytes of <dir>/.vscode/settings.json.
// A missing file returns nil, nil.
func ReadSettings(dir string) ([]byte, error) {
	path := filepath.Join(dir, ".vscode", "settings.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return data, nil
}
