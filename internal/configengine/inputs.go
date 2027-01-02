// inputs.go digests what a load of a module's configuration reads, so a caller can keep a loaded value until it changes.

package configengine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/envsource"
)

// InputDigest returns a digest of everything a load of spec's module under dirs reads.
// That is dirs themselves, which of their directories are initialized and every layer's content.
// It is also the .env file and the process environment.
// Two equal digests in one process mean that a load gives the same result.
func InputDigest(dirs Dirs, spec Spec) (string, error) {
	hash := sha256.New()
	add := func(label, content string) {
		fmt.Fprintf(hash, "%s %d\n%s\n", label, len(content), content)
	}
	addFile := func(path string, data []byte, err error) error {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			add("absent", path)
		case err != nil:
			return fmt.Errorf("read %s: %w", path, err)
		default:
			add(path, string(data))
		}
		return nil
	}

	add("dirs", fmt.Sprintf("%q %q %q %q %q %v", dirs.Anchor, dirs.Board, dirs.Records, dirs.NoBoard, dirs.NoHub, dirs.Prime))
	for _, dir := range []string{dirs.Board, dirs.Anchor} {
		if dir == "" {
			continue
		}
		_, err := FindBaseDir(dir)
		if err != nil && !errors.Is(err, ErrNotInitialized) {
			return "", err
		}
		add("initialized", fmt.Sprint(err == nil))
	}
	for _, layer := range []Layer{LayerDefault, LayerWorktree, LayerMachine, LayerLocal} {
		path, applies := LayerFile(dirs, spec, layer)
		if !applies {
			continue
		}
		data, err := readLayer(dirs, spec.Name, layer, path)
		if err := addFile(path, data, err); err != nil {
			return "", err
		}
	}
	dotEnv := envsource.DotEnv(dirs.baseDir())
	data, err := os.ReadFile(dotEnv)
	if err := addFile(dotEnv, data, err); err != nil {
		return "", err
	}
	for _, pair := range os.Environ() {
		add("env", pair)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
