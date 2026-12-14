// tentfile.go reads the files a confined session can write, and refuses a linked git file.
// The host follows no symlink such a session may have planted.

package fabricengine

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fsx"
)

// ReadTentFile returns the content of the file name below dir, a directory the host resolved itself.
// It refuses a symlink and anything but a regular file; a missing file is fs.ErrNotExist.
func ReadTentFile(dir, name string) ([]byte, error) {
	file, err := fsx.OpenBelow(dir, name, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: read %s: %w", file.Name(), err)
	}
	return data, nil
}

// refuseLinkedGitFiles returns a refusal when a symlink stands among the git files rels below gitDir.
// Each rel is slash-separated; every element of it is checked, and every entry below a rel that is a directory.
// An absent path holds no link.
// A link planted after the check is not seen.
func refuseLinkedGitFiles(gitDir string, rels ...string) error {
	var links []string
	for _, rel := range rels {
		found, err := linksAlong(gitDir, rel)
		if err != nil {
			return fmt.Errorf("fabricengine: look for links at %s below %s: %w", rel, gitDir, err)
		}
		links = append(links, found...)
	}
	slices.Sort(links)
	if refusal := fabriccore.HostLinkedGitFileRefusal(slices.Compact(links)); refusal != "" {
		return errors.New(refusal)
	}
	return nil
}

// linksAlong returns the symlinks on the path rel below gitDir, and below it when it is a directory.
func linksAlong(gitDir, rel string) ([]string, error) {
	path := gitDir
	var info fs.FileInfo
	for _, element := range strings.Split(rel, "/") {
		path = filepath.Join(path, element)
		var err error
		info, err = os.Lstat(path)
		// ENOTDIR means a plain file stands where a directory of the path would, so nothing lies below it.
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return []string{path}, nil
		}
	}
	if !info.IsDir() {
		return nil, nil
	}
	var links []string
	err := filepath.WalkDir(path, func(entry string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			links = append(links, entry)
		}
		return nil
	})
	return links, err
}
