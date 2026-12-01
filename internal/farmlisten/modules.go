// modules.go gathers the modules a farm lacks from this machine's Go module cache.
// It writes them as the stream that opens a run's data.

package farmlisten

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
)

// goSumName is the file of a Go module that names the module versions its builds may need.
const goSumName = "go.sum"

// goModSuffix ends the version of a go.sum line that names a module version's go.mod alone.
const goModSuffix = "/go.mod"

// WorktreeModules returns the module versions the go.sum at the root of the worktree at root names.
// Each version appears once, in the file's order.
// A version whose every line names its go.mod alone is GoModOnly.
// A worktree with no go.sum names none.
func WorktreeModules(root string) ([]farmwire.Module, error) {
	data, err := os.ReadFile(filepath.Join(root, goSumName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("farmlisten: read the worktree's go.sum: %w", err)
	}
	var modules []farmwire.Module
	at := map[[2]string]int{}
	for line := range strings.Lines(string(data)) {
		// A go.sum line is a module path, a version and a hash; any other line names nothing.
		fields := strings.Fields(line)
		if len(fields) != 3 {
			continue
		}
		version, goModOnly := strings.CutSuffix(fields[1], goModSuffix)
		key := [2]string{fields[0], version}
		if index, seen := at[key]; seen {
			modules[index].GoModOnly = modules[index].GoModOnly && goModOnly
			continue
		}
		at[key] = len(modules)
		modules = append(modules, farmwire.Module{Path: fields[0], Version: version, GoModOnly: goModOnly})
	}
	return modules, nil
}

// ModuleSource is this machine's go command and the worktree it runs in.
// A farm that lacks some of a run's modules is sent them from this machine's module cache.
type ModuleSource struct {
	// Go is the go command; empty means the go on PATH.
	Go string
	// Dir is the worktree the go command runs in.
	Dir string
	// Env is the go command's environment; nil means this process's.
	Env []string
}

// ModuleArchive is the tar stream of the module cache files a farm lacks, whose length is known before it is written.
type ModuleArchive struct {
	// downloads is the download directory of the module cache the files are read from.
	downloads string
	// files are the slash paths of the files under downloads.
	files []string
	size  int64
}

// Archive returns the stream of the files of missing that travel and that this machine's module cache holds.
// A module whose needed files the cache lacks is first downloaded with `go mod download`.
// It returns an error naming the modules whose needed files the cache still lacks, or the go command that failed.
func (s ModuleSource) Archive(ctx context.Context, missing []farmwire.Module) (*ModuleArchive, error) {
	if len(missing) == 0 {
		return &ModuleArchive{}, nil
	}
	cache, err := s.run(ctx, "env", "GOMODCACHE")
	if err != nil {
		return nil, err
	}
	downloads := filepath.Join(strings.TrimSpace(cache), filepath.FromSlash(farmwire.ModuleDownloadDir))
	if lacking := lackingModules(downloads, missing); len(lacking) > 0 {
		args := []string{"mod", "download"}
		for _, module := range lacking {
			args = append(args, module.Path+"@"+module.Version)
		}
		if _, err := s.run(ctx, args...); err != nil {
			return nil, err
		}
		if lacking := lackingModules(downloads, missing); len(lacking) > 0 {
			return nil, fmt.Errorf("farmlisten: this machine's module cache %s lacks %s, which `go mod download` did not fetch",
				downloads, moduleNames(lacking))
		}
	}
	archive := &ModuleArchive{downloads: downloads}
	for _, module := range missing {
		for _, suffix := range farmwire.ModuleFileSuffixes() {
			name, _ := module.CacheFile(suffix)
			if isRegularFile(filepath.Join(downloads, filepath.FromSlash(name))) {
				archive.files = append(archive.files, name)
			}
		}
	}
	measured := &countingWriter{writer: io.Discard}
	if err := archive.write(measured); err != nil {
		return nil, err
	}
	archive.size = measured.written
	return archive, nil
}

// run runs the go command with args in the worktree and returns its standard output.
// A command that fails returns an error carrying its standard error.
func (s ModuleSource) run(ctx context.Context, args ...string) (string, error) {
	program := s.Go
	if program == "" {
		program = "go"
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir, cmd.Env = s.Dir, s.Env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	logger.Info("farmlisten: spawn go", "args", strings.Join(args, " "))
	out, err := cmd.Output()
	logger.Info("farmlisten: go ended", "args", strings.Join(args, " "), "err", err)
	if err != nil {
		return "", fmt.Errorf("farmlisten: run `go %s`: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// Size returns the length of the stream Write writes.
func (a *ModuleArchive) Size() int64 {
	return a.size
}

// Write writes the stream to w; an archive of no file writes nothing.
// It fails when a file changed since the archive was made, since the stream would no longer have its length.
func (a *ModuleArchive) Write(w io.Writer) error {
	if len(a.files) == 0 {
		return nil
	}
	counted := &countingWriter{writer: w}
	if err := a.write(counted); err != nil {
		return err
	}
	if counted.written != a.size {
		return fmt.Errorf("farmlisten: the module stream took %d bytes, not the %d it was measured at", counted.written, a.size)
	}
	return nil
}

// write writes the files to w as a tar stream of regular files, each under its slash path.
// Every header holds the same fields on every call, so the stream's length depends on the files alone.
func (a *ModuleArchive) write(w io.Writer) error {
	archive := tar.NewWriter(w)
	for _, name := range a.files {
		if err := writeModuleFile(archive, filepath.Join(a.downloads, filepath.FromSlash(name)), name); err != nil {
			return err
		}
	}
	return archive.Close()
}

// writeModuleFile writes the file at source to archive as name.
func writeModuleFile(archive *tar.Writer, source, name string) error {
	file, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("farmlisten: open %s: %w", source, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("farmlisten: read %s: %w", source, err)
	}
	header := &tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: info.Size(), ModTime: time.Unix(0, 0)}
	if err := archive.WriteHeader(header); err != nil {
		return err
	}
	if _, err := io.Copy(archive, file); err != nil {
		return fmt.Errorf("farmlisten: send %s: %w", source, err)
	}
	return nil
}

// lackingModules returns the modules of wanted whose needed files the download directory downloads lacks.
// A module whose path or version names no file there lacks them.
func lackingModules(downloads string, wanted []farmwire.Module) []farmwire.Module {
	var lacking []farmwire.Module
	for _, module := range wanted {
		for _, suffix := range module.NeededSuffixes() {
			name, ok := module.CacheFile(suffix)
			if !ok || !isRegularFile(filepath.Join(downloads, filepath.FromSlash(name))) {
				lacking = append(lacking, module)
				break
			}
		}
	}
	return lacking
}

// moduleNames returns the modules as `path@version`, joined by commas.
func moduleNames(modules []farmwire.Module) string {
	names := make([]string, len(modules))
	for i, module := range modules {
		names[i] = module.Path + "@" + module.Version
	}
	return strings.Join(names, ", ")
}

// isRegularFile reports whether path names a regular file, following a link.
func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// countingWriter counts what it writes to writer.
type countingWriter struct {
	writer  io.Writer
	written int64
}

// Write implements io.Writer.
func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.writer.Write(p)
	c.written += int64(n)
	return n, err
}
