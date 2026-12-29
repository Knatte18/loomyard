// datadirs.go reads the directories below the user's home that a farm run needs, and sends the contents a farm lacks.

package farmcaller

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"unicode/utf8"

	"github.com/Knatte18/lymnet/farmwire"
)

// DataDirs is what this machine sends of directories below the user's home, as they were when read.
// The zero DataDirs sends nothing.
type DataDirs struct {
	// Dirs lists each directory with the files and links of it that travel.
	Dirs []farmwire.DataDir
	// KeptHome holds the `~/` path of each entry that stays on this machine for its name.
	KeptHome []string
	// home is the directory every source lies below.
	home string
	// sources holds one file of each content, by digest.
	sources map[string]dataSource
}

// dataSource is one file whose content travels.
type dataSource struct {
	// dir is the slash path below the home of the listed directory, and file the slash path below that.
	dir, file string
	size      int64
}

// ReadDataDirs reads each of dirs, clean slash paths below the directory home.
// staysHome reports whether the entry at a slash path below home stays on this machine.
// An error names the directory and what is wrong with it.
// A directory reached through a link is one, as is a link in it that leads out of it or to nothing.
func ReadDataDirs(home string, dirs []string, staysHome func(name string) bool) (DataDirs, error) {
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		return DataDirs{}, fmt.Errorf("find the home directory: %w", err)
	}
	data := DataDirs{home: home, sources: map[string]dataSource{}}
	for _, dir := range dirs {
		files, err := data.readDir(dir, staysHome)
		if err != nil {
			return DataDirs{}, fmt.Errorf("the directory %q cannot be sent: %w", "~/"+dir, err)
		}
		data.Dirs = append(data.Dirs, farmwire.DataDir{Path: dir, Files: files})
	}
	return data, nil
}

// readDir returns the entries of dir that travel, and adds what stays home and the source of each content to d.
func (d *DataDirs) readDir(dir string, staysHome func(name string) bool) ([]farmwire.DataFile, error) {
	listed := filepath.Join(d.home, filepath.FromSlash(dir))
	resolved, err := filepath.EvalSymlinks(listed)
	if err != nil {
		return nil, err
	}
	if resolved != listed {
		return nil, fmt.Errorf("a link on its path leads to %s, so list that directory itself", resolved)
	}
	root, err := d.open(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files := []farmwire.DataFile{}
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if !utf8.ValidString(name) {
			return fmt.Errorf("the name %q in it is not UTF-8", name)
		}
		if below := path.Join(dir, name); staysHome(below) {
			d.KeptHome = append(d.KeptHome, "~/"+below)
			return nil
		}
		file, err := readDataFile(root, name, entry.Type())
		if err != nil {
			return err
		}
		if file.Link == "" {
			d.sources[file.Digest] = dataSource{dir: dir, file: name, size: file.Size}
		}
		files = append(files, file)
		return nil
	})
	return files, err
}

// open opens the directory at the slash path dir below the home, out of which no link leads a read.
func (d DataDirs) open(dir string) (*os.Root, error) {
	home, err := os.OpenRoot(d.home)
	if err != nil {
		return nil, err
	}
	defer home.Close()
	return home.OpenRoot(filepath.FromSlash(dir))
}

// readDataFile returns the entry at the slash path name below root, whose kind is kind.
func readDataFile(root *os.Root, name string, kind fs.FileMode) (farmwire.DataFile, error) {
	local := filepath.FromSlash(name)
	if kind&fs.ModeSymlink != 0 {
		target, err := root.Readlink(local)
		if err != nil {
			return farmwire.DataFile{}, err
		}
		if _, err := root.Stat(local); err != nil {
			return farmwire.DataFile{}, fmt.Errorf("the link %q in it leads to %q, which is no file inside the directory: %w", name, target, err)
		}
		return farmwire.DataFile{Path: name, Link: target}, nil
	}
	if !kind.IsRegular() {
		return farmwire.DataFile{}, fmt.Errorf("%q in it is no regular file, its mode is %s", name, kind)
	}
	content, err := root.Open(local)
	if err != nil {
		return farmwire.DataFile{}, err
	}
	defer content.Close()
	info, err := content.Stat()
	if err != nil {
		return farmwire.DataFile{}, err
	}
	hash := sha256.New()
	size, err := io.Copy(hash, content)
	if err != nil {
		return farmwire.DataFile{}, err
	}
	return farmwire.DataFile{Path: name, Size: size, Digest: hex.EncodeToString(hash.Sum(nil)), Executable: info.Mode()&0o100 != 0}, nil
}

// Names returns the `~/` path of one file of each of digests.
// A digest of no file that was read is an error.
func (d DataDirs) Names(digests []string) ([]string, error) {
	var names []string
	for _, digest := range digests {
		source, read := d.sources[digest]
		if !read {
			return nil, fmt.Errorf("the farm asks for the content %q, which no listed file has", digest)
		}
		names = append(names, "~/"+path.Join(source.dir, source.file))
	}
	return names, nil
}

// Write writes the content of each of digests to w, one after another; each is the digest of a file that was read.
// A file that changed since it was read is an error.
func (d DataDirs) Write(w io.Writer, digests []string) error {
	for _, digest := range digests {
		if err := d.writeContent(w, digest); err != nil {
			source := d.sources[digest]
			return fmt.Errorf("send %q: %w", "~/"+path.Join(source.dir, source.file), err)
		}
	}
	return nil
}

// writeContent writes the content of digest to w.
func (d DataDirs) writeContent(w io.Writer, digest string) error {
	source := d.sources[digest]
	root, err := d.open(source.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	content, err := root.Open(filepath.FromSlash(source.file))
	if err != nil {
		return err
	}
	defer content.Close()
	hash := sha256.New()
	_, err = io.CopyN(io.MultiWriter(w, hash), content, source.size)
	if err == nil && hex.EncodeToString(hash.Sum(nil)) != digest || errors.Is(err, io.EOF) {
		return errors.New("the file changed while the run was sent")
	}
	return err
}
