// provision.go tells a held farm what this hub's runs need.
// It sends the farm this machine's toolchain distribution when the farm lacks it.

package farmlisten

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
)

// dotnetSDKDirName is the directory of a .NET distribution that holds an SDK per version.
const dotnetSDKDirName = "sdk"

// Provision is what this hub's runs need on a farm.
type Provision struct {
	// Toolchain is this machine's toolchain of the hub's language; an empty version leaves the farm's runs the farm's own.
	Toolchain farmwire.Toolchain
	// Root is the distribution of Toolchain on this machine, which a farm that lacks it is sent.
	Root string
	// Packages are the OS packages a tier run of the hub needs.
	Packages []string
	// Extras are this machine's toolchains of other languages, which the hub's runs need on PATH beside Toolchain.
	Extras []ExtraToolchain
}

// ExtraToolchain is this machine's toolchain of a language other than the hub's, which the hub's runs need on PATH.
type ExtraToolchain struct {
	Toolchain farmwire.Toolchain
	// Root is the distribution of Toolchain on this machine, which a farm that lacks it is sent.
	Root string
}

// extraToolchains returns the toolchains of the provision's extras, in order.
func (p Provision) extraToolchains() []farmwire.Toolchain {
	toolchains := make([]farmwire.Toolchain, len(p.Extras))
	for i, extra := range p.Extras {
		toolchains[i] = extra.Toolchain
	}
	return toolchains
}

// CallerToolchain returns this machine's toolchain of language as it resolves in the directory dir.
// language is a farm language of languages.
// It also returns the root of the toolchain's distribution.
// An empty dir is the directory of this process.
// The go-env toolchain is the one `go env GOVERSION GOROOT` names under `GOTOOLCHAIN=local`:
// the go on PATH, whatever release a go.mod in dir names.
// The dotnet-sdk toolchain is the SDK `dotnet --version` names, which honours the global.json of dir.
// Its root is the directory that holds the sdk directory `dotnet --list-sdks` lists.
// The uv-python toolchain is a uv-managed CPython install below the directory `uv python dir` prints.
// It is the install the interpreter `uv python find` prints in dir resolves into.
// Its version is the interpreter's, `+uv` and uv's, such as 3.12.7+uv0.13.9.
// An interpreter outside that directory, such as a system Python, fails the read.
// The node-dist toolchain is the official Node.js distribution two levels above the node program on PATH.
// Its version is what `node --version` prints.
// A system node, a version manager's shim or a root not laid out as the official tarball fails the read.
// The rustup toolchain is the sysroot `rustc --print sysroot` prints in dir, resolved through its links.
// Its version is rustc's release, a pre-release's commit date after it, `+nextest` and cargo-nextest's version.
// A sysroot of /usr or /usr/local, or one not laid out as rustup's, fails the read.
func CallerToolchain(ctx context.Context, languages langtable.Table, language farmwire.Language, dir string) (farmwire.Toolchain, string, error) {
	row, err := hubLanguageOf(languages, language)
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	return row.callerToolchain(ctx, dir)
}

// dotnetRoot returns the root of the .NET distribution that the `dotnet --list-sdks` output listed lists version in.
// A line of it reads `<version> [<sdk directory>]`, and the root holds that sdk directory.
func dotnetRoot(listed, version string) (string, bool) {
	for line := range strings.Lines(listed) {
		named, dir, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || named != version {
			continue
		}
		dir, ok = strings.CutPrefix(strings.TrimSpace(dir), "[")
		if !ok {
			continue
		}
		if dir, ok = strings.CutSuffix(dir, "]"); ok {
			return filepath.Dir(dir), true
		}
	}
	return "", false
}

// probeContextKey keys the mark ProbeContext sets on a context.
type probeContextKey struct{}

// ProbeContext returns ctx marked as one of a polling probe.
// A toolchain read under it logs each program it starts at Debug, where any other read logs at Info.
func ProbeContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, probeContextKey{}, true)
}

// runToolchain runs the toolchain program with args in the directory dir and returns its standard output.
// An empty dir is the directory of this process.
// env is the program's environment; nil means this process's.
// Once ctx ends, it returns within a few seconds of the program's kill, even while a child of the program lives on.
func runToolchain(ctx context.Context, dir string, env []string, program string, args ...string) (string, error) {
	logProgram := logger.Info
	if ctx.Value(probeContextKey{}) != nil {
		logProgram = logger.Debug
	}
	logProgram("farmlisten: spawn toolchain program", "program", program, "args", strings.Join(args, " "))
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, env, toolchainWaitDelay
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		// The program itself succeeded and its output is whole; only a child of it still held the pipes.
		err = nil
	}
	logProgram("farmlisten: toolchain program ended", "program", program, "err", err)
	if err != nil {
		return "", fmt.Errorf("farmlisten: run `%s %s`: %w", program, strings.Join(args, " "), err)
	}
	return string(out), nil
}

// sendsToolchain reports whether a farm whose Hello is hello is sent the distribution of toolchain.
func sendsToolchain(hello farmwire.Hello, toolchain farmwire.Toolchain) bool {
	return toolchain.Version != "" && !slices.Contains(hello.Toolchains, toolchain)
}

// provision sends held's farm the Provision of this hub's runs, whose Hello was hello.
// A farm that is pushed a release, or whose build differs from this hub's lym, is sent no Provision,
// and the leases that wait on it are refused with the cause it names.
// A farm of another protocol version is sent nothing, since every run on it is refused.
// When the farm lacks the toolchain, this machine's distribution of it follows, ended by an end frame.
// The distribution of each extra toolchain the farm lacks follows in turn, each ended by its own end frame.
// A failure is logged.
// A failure within a distribution closes the connection and sends no end frame.
// A stream cut at an entry boundary would read to the farm as a whole one.
func (h *hub) provision(held *heldFarm, hello farmwire.Hello) {
	if h.update(held, hello) {
		// A lease relayed before the cause was recorded waits on a farm that grants nothing without a Provision.
		h.mu.Lock()
		defer h.mu.Unlock()
		refusal := causeRefusal(held.farm)
		if refusal == "" {
			return
		}
		for _, relay := range held.relays {
			select {
			case relay.answer <- farmwire.LeaseAnswer{RunID: relay.id, Machine: held.farm.Machine, Refusal: refusal}:
			default:
			}
		}
		return
	}
	if hello.Protocol != farmwire.ProtocolVersion {
		return
	}
	want := h.opts.Provision
	request := farmwire.Provision{
		Toolchain: want.Toolchain, SendsToolchain: sendsToolchain(hello, want.Toolchain), Packages: want.Packages,
		ExtraToolchains: want.extraToolchains(),
	}
	var sent []ExtraToolchain
	if request.SendsToolchain {
		sent = append(sent, ExtraToolchain{Toolchain: want.Toolchain, Root: want.Root})
	}
	for _, extra := range want.Extras {
		if sendsToolchain(hello, extra.Toolchain) {
			request.SendsExtraToolchains = append(request.SendsExtraToolchains, extra.Toolchain)
			sent = append(sent, extra)
		}
	}
	body, err := json.Marshal(request)
	if err != nil {
		panic(err)
	}
	if err := held.conn.Send(farmwire.Frame{Type: farmwire.FrameProvision, Body: body}); err != nil {
		logger.Debug("farmlisten: a farm's provision request was not sent", "machine", held.farm.Machine, "err", err)
		return
	}
	for _, distribution := range sent {
		logger.Info("farmlisten: sending a farm this machine's toolchain distribution", "machine", held.farm.Machine,
			"language", distribution.Toolchain.Language, "version", distribution.Toolchain.Version, "root", distribution.Root)
		if err := writeToolchainRoot(farmwire.NewToolchainWriter(held.conn), h.opts.Languages, distribution.Toolchain, distribution.Root); err != nil {
			logger.Warn("farmlisten: a farm got no whole toolchain distribution, and its connection is closed",
				"machine", held.farm.Machine, "err", err)
			held.conn.Close()
			return
		}
		if err := held.conn.Send(farmwire.Frame{Type: farmwire.FrameToolchainEnd}); err != nil {
			logger.Debug("farmlisten: the end of a toolchain distribution was not sent", "machine", held.farm.Machine, "err", err)
			return
		}
	}
}

// writeToolchainRoot writes the distribution of toolchain at root to w as a tar stream of regular files and directories.
// A .NET distribution travels with the SDK of toolchain's version alone of its sdk directory's SDKs.
// A uv-managed CPython travels with the uv on this machine's PATH in its bin directory, after the install's own entries.
// A Node.js distribution travels with node and npm's package alone.
// Its bin/npm and bin/npx travel as scripts that run npm's own files with that node.
// A rustup toolchain travels without share and lib/rustlib/src.
// The cargo-nextest on this machine's PATH travels in its bin directory.
// Every symbolic link is resolved: its target's content travels under the link's own name.
// It refuses a link that leads back to a directory it is within, whose stream would never end.
// It refuses a toolchain of a language that languages gives no farm block.
func writeToolchainRoot(w io.Writer, languages langtable.Table, toolchain farmwire.Toolchain, root string) error {
	row, err := hubLanguageOf(languages, toolchain.Language)
	if err != nil {
		return err
	}
	carried, err := row.toolchain.carriedFiles(row.farm.Programs)
	if err != nil {
		return err
	}
	written := row.toolchain.writtenPrograms()
	archive := tar.NewWriter(w)
	kindKeeps := row.toolchain.keepsDistributionEntry(toolchain)
	keep := func(name string) bool {
		_, isWritten := written[name]
		return !isWritten && kindKeeps(name)
	}
	if err := writeTree(archive, root, "", nil, keep); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(carried)) {
		// An install that holds the file already sends its own, and a stream names each entry once.
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(name))); err == nil {
			continue
		}
		info, err := os.Stat(carried[name])
		if err != nil {
			return fmt.Errorf("farmlisten: read %s: %w", carried[name], err)
		}
		if err := writeEntry(archive, carried[name], name, info, nil, keep); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(written)) {
		header := &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o755, Size: int64(len(written[name]))}
		if err := archive.WriteHeader(header); err != nil {
			return err
		}
		if _, err := io.WriteString(archive, written[name]); err != nil {
			return fmt.Errorf("farmlisten: send %s: %w", name, err)
		}
	}
	return archive.Close()
}

// writeTree writes the entries of dir to archive under the stream path name, resolving every link.
// ancestors are the resolved directories dir lies within.
// An entry whose stream path keep refuses is left out, with everything below it.
func writeTree(archive *tar.Writer, dir, name string, ancestors []string, keep func(string) bool) error {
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
		if !keep(target) {
			continue
		}
		// Stat follows a link, so a link's target is what travels.
		info, err := os.Stat(source)
		if err != nil {
			return fmt.Errorf("farmlisten: read %s: %w", source, err)
		}
		if err := writeEntry(archive, source, target, info, ancestors, keep); err != nil {
			return err
		}
	}
	return nil
}

// writeEntry writes the file or directory at source, whose resolved info is info, to archive as target.
func writeEntry(archive *tar.Writer, source, target string, info os.FileInfo, ancestors []string, keep func(string) bool) error {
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
		return writeTree(archive, source, target, ancestors, keep)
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
