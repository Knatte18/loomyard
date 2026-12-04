// beneath.go opens a file under a hub that agents write, following no symbolic link.

package slackengine

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Knatte18/loomyard/internal/areaengine"
)

// OpenRegularBeneath opens the regular file at path, which lies under root, for reading.
// A symbolic link at root, at path or between them fails the open, and so does a file that is not regular.
// An absent file is an error matching fs.ErrNotExist.
// It fails everywhere but Linux.
func OpenRegularBeneath(root, path string) (*os.File, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return nil, fmt.Errorf("slack: name %s under %s: %w", path, root, err)
	}
	// A pipe planted at the path would otherwise hold the open until a writer comes.
	file, err := areaengine.OpenBeneath(root, rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, fmt.Errorf("slack: %s is no regular file; way forward: remove it", path)
	}
	return file, nil
}
