// provision.go tells a held farm what this hub's runs need, and sends it this machine's Go distribution when it lacks it.

package farmlisten

import (
	"archive/tar"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
)

// Provision is what this hub's runs need on a farm.
type Provision struct {
	// GoVersion is this machine's `go env GOVERSION`; empty leaves the farm's runs the farm's own go.
	GoVersion string
	// GoRoot is this machine's `go env GOROOT`, the distribution a farm that lacks GoVersion is sent.
	GoRoot string
	// Packages are the OS packages a tier run of the hub needs.
	Packages []string
}

// CallerGo returns this machine's `go env GOVERSION` and `go env GOROOT`.
func CallerGo(ctx context.Context) (version, root string, err error) {
	logger.Info("farmlisten: spawn go env")
	out, err := exec.CommandContext(ctx, "go", "env", "GOVERSION", "GOROOT").Output()
	logger.Info("farmlisten: go env ended", "err", err)
	if err != nil {
		return "", "", fmt.Errorf("farmlisten: run `go env`: %w", err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		return "", "", fmt.Errorf("farmlisten: `go env GOVERSION GOROOT` printed %q, not two lines", out)
	}
	return strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1]), nil
}

// sendsGo reports whether a farm whose Hello is hello is sent the Go distribution of version.
func sendsGo(hello farmwire.Hello, version string) bool {
	return version != "" && !slices.Contains(hello.GoVersions, version)
}

// provision sends held's farm the Provision of this hub's runs, whose Hello was hello.
// A farm of another build is sent this hub's farm server binary instead.
// A farm of another protocol version is sent nothing, since every run on it is refused.
// When the farm lacks the Go version, this machine's Go distribution follows, ended by an end frame.
// A failure is logged.
// A failure within the distribution closes the connection and sends no end frame.
// A stream cut at an entry boundary would read to the farm as a whole one.
func (h *hub) provision(held *heldFarm, hello farmwire.Hello) {
	if h.update(held, hello) || hello.Protocol != farmwire.ProtocolVersion {
		return
	}
	want := h.opts.Provision
	request := farmwire.Provision{
		GoVersion: want.GoVersion, SendsGo: sendsGo(hello, want.GoVersion), Packages: want.Packages,
	}
	body, err := json.Marshal(request)
	if err != nil {
		panic(err)
	}
	if err := held.conn.Send(farmwire.Frame{Type: farmwire.FrameProvision, Body: body}); err != nil {
		logger.Debug("farmlisten: a farm's provision request was not sent", "machine", held.farm.Machine, "err", err)
		return
	}
	if !request.SendsGo {
		return
	}
	logger.Info("farmlisten: sending a farm this machine's Go distribution",
		"machine", held.farm.Machine, "version", want.GoVersion, "root", want.GoRoot)
	if err := writeGoRoot(farmwire.NewGoWriter(held.conn), want.GoRoot); err != nil {
		logger.Warn("farmlisten: a farm got no whole Go distribution, and its connection is closed",
			"machine", held.farm.Machine, "err", err)
		held.conn.Close()
		return
	}
	if err := held.conn.Send(farmwire.Frame{Type: farmwire.FrameGoEnd}); err != nil {
		logger.Debug("farmlisten: the end of a Go distribution was not sent", "machine", held.farm.Machine, "err", err)
	}
}

// writeGoRoot writes the Go distribution at root to w as a tar stream of regular files and directories.
// Every symbolic link is resolved: its target's content travels under the link's own name.
// It refuses a link that leads back to a directory it is within, whose stream would never end.
func writeGoRoot(w io.Writer, root string) error {
	archive := tar.NewWriter(w)
	if err := writeTree(archive, root, "", nil); err != nil {
		return err
	}
	return archive.Close()
}

// writeTree writes the entries of dir to archive under the stream path name, resolving every link.
// ancestors are the resolved directories dir lies within.
func writeTree(archive *tar.Writer, dir, name string, ancestors []string) error {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("farmlisten: resolve %s: %w", dir, err)
	}
	if slices.Contains(ancestors, resolved) {
		return fmt.Errorf("farmlisten: %s leads back to %s, a directory it lies within", dir, resolved)
	}
	ancestors = append(ancestors, resolved)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("farmlisten: read %s: %w", dir, err)
	}
	for _, entry := range entries {
		source := filepath.Join(dir, entry.Name())
		target := path.Join(name, entry.Name())
		// Stat follows a link, so a link's target is what travels.
		info, err := os.Stat(source)
		if err != nil {
			return fmt.Errorf("farmlisten: read %s: %w", source, err)
		}
		if err := writeEntry(archive, source, target, info, ancestors); err != nil {
			return err
		}
	}
	return nil
}

// writeEntry writes the file or directory at source, whose resolved info is info, to archive as target.
func writeEntry(archive *tar.Writer, source, target string, info os.FileInfo, ancestors []string) error {
	header, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return fmt.Errorf("farmlisten: describe %s: %w", source, err)
	}
	header.Name = target
	switch {
	case info.IsDir():
		header.Name += "/"
		if err := archive.WriteHeader(header); err != nil {
			return err
		}
		return writeTree(archive, source, target, ancestors)
	case info.Mode().IsRegular():
		if err := archive.WriteHeader(header); err != nil {
			return err
		}
		file, err := os.Open(source)
		if err != nil {
			return fmt.Errorf("farmlisten: open %s: %w", source, err)
		}
		defer file.Close()
		if _, err := io.Copy(archive, file); err != nil {
			return fmt.Errorf("farmlisten: send %s: %w", source, err)
		}
		return nil
	}
	return fmt.Errorf("farmlisten: %s is no regular file or directory", source)
}
