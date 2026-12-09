// operator.go holds the operator layer: the operator's own entries, read from the per-user lym config directory.
// The directory lies outside every repository, so the entries reach every hub on the machine.

package heddleengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// operatorLockName is the lock file a write of the operator layer's file holds, beside that file.
const operatorLockName = "heddle.lock"

// OperatorDir returns the per-user lym config directory, which holds the operator layer's heddle.json.
// It is `$XDG_CONFIG_HOME/lym` or `~/.config/lym` off Windows, and `%LOCALAPPDATA%\lym` on Windows.
// It returns the empty string and no error when no variable it reads is set, which leaves the operator layer empty.
func OperatorDir() (string, error) {
	dir, ok, err := standalonestate.AbsoluteUserConfigDir()
	if err != nil || !ok {
		return "", err
	}
	return dir, nil
}

// LoadOperator reads the operator layer's heddle.json from dir, an absent file holding no entry.
// It takes no lock; the caller does.
func LoadOperator(dir string) (Store, error) {
	path := filepath.Join(dir, FileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Store{}, nil
	}
	if err != nil {
		return Store{}, fmt.Errorf("read the operator's %s: %w", path, err)
	}
	store, err := decodeBytes(data)
	if err != nil {
		return Store{}, fmt.Errorf("the operator's %s does not decode: %w; way forward: fix the file, or remove it to empty the operator layer", path, err)
	}
	return store, nil
}

// SaveOperator writes s as the operator layer's heddle.json in dir, atomically, creating dir when it is missing.
// It takes no lock; the caller holds OperatorLockPath's.
func SaveOperator(dir string, s Store) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	return saveFile(dir, FileName, s)
}

// OperatorLockPath returns the lock a write of the operator layer's file in dir holds, beside the file.
func OperatorLockPath(dir string) string {
	return filepath.Join(dir, operatorLockName)
}
