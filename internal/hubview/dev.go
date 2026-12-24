// dev.go holds what a dev-mode server reads from its directory anew on each request:
// the templates, the static files and the layouts, and the digest that tells an open page to reload itself.

package hubview

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/viewconfig"
)

const (
	// devVersionRoute answers the digest of the dev directory's files.
	devVersionRoute = "/dev/version"
	// devLayoutsFile is the file of the dev directory whose layouts serve every hub.
	devLayoutsFile = "view.yaml"
	// devPostRefusal answers every write a dev-mode server turns down.
	devPostRefusal = "the hub view runs in dev mode, which takes no action; " +
		"run lym view open without --dev for a server that does"
)

// devFiles is the directory a dev-mode server reads in place of the files built into it.
// It holds templates/, static/ and view.yaml.
// No read follows a link that leaves the directory or names an absolute path,
// so a writer of the directory gets no other file of the machine served to its scripts.
// A nil devFiles stands for no dev mode.
type devFiles struct {
	dir string
}

// parse returns embedded when d is nil.
// Otherwise it parses the directory's file of the template name anew.
// It also parses the directory's file of every other template file embedded holds, where the directory has one.
func (d *devFiles) parse(name string, embedded *template.Template) (*template.Template, error) {
	if d == nil {
		return embedded, nil
	}
	root, err := os.OpenRoot(d.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files := root.FS()
	// The named file comes first, since a parsed set executes its first file.
	parsed := []string{path.Join("templates", name)}
	for _, other := range embedded.Templates() {
		if other.Name() == name || path.Ext(other.Name()) != ".html" {
			continue
		}
		file := path.Join("templates", other.Name())
		if _, err := fs.Stat(files, file); err == nil {
			parsed = append(parsed, file)
		}
	}
	return template.ParseFS(files, parsed...)
}

// layoutsPath returns the path of the directory's layouts file.
func (d *devFiles) layoutsPath() string {
	return filepath.Join(d.dir, devLayoutsFile)
}

// readFile returns the content of the directory's file at the slash-separated name.
func (d *devFiles) readFile(name string) ([]byte, error) {
	root, err := os.OpenRoot(d.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return fs.ReadFile(root.FS(), name)
}

// layouts returns the directory's layouts.
func (d *devFiles) layouts() (viewconfig.Config, error) {
	var cfg viewconfig.Config
	content, err := d.readFile(devLayoutsFile)
	if err != nil {
		return cfg, err
	}
	err = yaml.Unmarshal(content, &cfg)
	return cfg, err
}

// version returns a digest of the names, sizes and modification times of the directory's files.
func (d *devFiles) version() (string, error) {
	root, err := os.OpenRoot(d.dir)
	if err != nil {
		return "", fmt.Errorf("read the dev directory: %w", err)
	}
	defer root.Close()
	digest := sha256.New()
	err = fs.WalkDir(root.FS(), ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(digest, "%q %d %d\n", file, info.Size(), info.ModTime().UnixNano())
		return err
	})
	if err != nil {
		return "", fmt.Errorf("read the dev directory: %w", err)
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// serveDevVersion answers the digest of the dev directory's files.
func (s *Server) serveDevVersion(w http.ResponseWriter, r *http.Request) {
	version, err := s.dev.version()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	// A failed write means the client went away, which the server cannot act on.
	_, _ = io.WriteString(w, version)
}
