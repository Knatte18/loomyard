// plugintar.go writes a plugin's tracked files into a tar and unpacks such a tar.

package lymrelease

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// PluginFile is one tracked file of a plugin, as git's index lists it.
type PluginFile struct {
	// Path is relative to the repository root and slash-separated.
	Path string
	// Mode is the git mode.
	Mode string
}

// WritePluginTar writes to w a tar of the files under sourceRel, a slash path in the repository at root.
// Each entry is named relative to sourceRel and takes its permissions or symlink type from the git mode.
// It returns the written files as they are to be hashed.
func WritePluginTar(w io.Writer, root, sourceRel string, files []PluginFile) ([]TreeFile, error) {
	archive := tar.NewWriter(w)
	prefix := strings.TrimSuffix(sourceRel, "/") + "/"
	var written []TreeFile
	for _, file := range files {
		rel, ok := strings.CutPrefix(file.Path, prefix)
		if !ok {
			continue
		}
		sum, err := writeTarEntry(archive, filepath.Join(root, filepath.FromSlash(file.Path)), rel, file.Mode)
		if err != nil {
			return nil, fmt.Errorf("add %s to the plugin tar: %w", file.Path, err)
		}
		written = append(written, TreeFile{Path: rel, Mode: file.Mode, SHA256: sum})
	}
	if err := archive.Close(); err != nil {
		return nil, fmt.Errorf("close the plugin tar: %w", err)
	}
	return written, nil
}

// writeTarEntry adds the file at source to archive under name, and returns the SHA-256 of its content.
func writeTarEntry(archive *tar.Writer, source, name, mode string) (string, error) {
	header := &tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644}
	switch mode {
	case ModeRegular:
	case ModeExecutable:
		header.Mode = 0o755
	case ModeSymlink:
		target, err := os.Readlink(source)
		if err != nil {
			return "", err
		}
		header.Typeflag, header.Linkname = tar.TypeSymlink, target
		return contentSHA256(target), archive.WriteHeader(header)
	default:
		return "", fmt.Errorf("unsupported git mode %s", mode)
	}
	content, err := os.ReadFile(source)
	if err != nil {
		return "", err
	}
	header.Size = int64(len(content))
	if err := archive.WriteHeader(header); err != nil {
		return "", err
	}
	_, err = archive.Write(content)
	return contentSHA256(string(content)), err
}

// ExtractPluginTar unpacks the plugin tar read from r into the existing directory dir.
// It returns the slash paths, relative to dir, of the files and symlinks it created.
// The tar need not be trusted: nothing is written outside dir.
// Each entry must be a regular file, a directory or a symlink, with a plain relative path as its name.
func ExtractPluginTar(r io.Reader, dir string) ([]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open the plugin extraction directory: %w", err)
	}
	defer root.Close()
	archive := tar.NewReader(r)
	var files []string
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read the plugin tar: %w", err)
		}
		name := strings.TrimSuffix(header.Name, "/")
		if err := extractTarEntry(root, archive, header, name); err != nil {
			return nil, fmt.Errorf("unpack plugin tar entry %q: %w", header.Name, err)
		}
		if header.Typeflag != tar.TypeDir {
			files = append(files, name)
		}
	}
}

// extractTarEntry creates, at name under root, the directory, file or symlink that header describes.
// A file takes its bytes from content.
func extractTarEntry(root *os.Root, content io.Reader, header *tar.Header, name string) error {
	// A name with ".." in it could stay inside the root here and still leave a tree the files are later copied into.
	if !fs.ValidPath(name) {
		return errors.New("the name is not a plain relative path")
	}
	switch header.Typeflag {
	case tar.TypeDir:
		return root.MkdirAll(name, 0o755)
	case tar.TypeReg, tar.TypeSymlink:
	default:
		return fmt.Errorf("unsupported entry type %q", header.Typeflag)
	}
	if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
		return err
	}
	if header.Typeflag == tar.TypeSymlink {
		return root.Symlink(header.Linkname, name)
	}
	// The signature covers only the owner's execute bit, so no other bit of the header is taken.
	mode := os.FileMode(0o644)
	if header.Mode&0o100 != 0 {
		mode = 0o755
	}
	out, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	// Set again after creation, since the umask trims the mode given to OpenFile.
	err = out.Chmod(mode)
	if err == nil {
		_, err = io.Copy(out, content)
	}
	return errors.Join(err, out.Close())
}
