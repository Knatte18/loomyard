// provision.go holds the channel that tells a held farm what this hub's runs need.
// It sends the farm this machine's toolchain distribution when the farm lacks it.

package farmcaller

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

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/spawn"
)

// dotnetSDKDirName is the directory of a .NET distribution that holds an SDK per version.
const dotnetSDKDirName = "sdk"

// provisionChannelName names the channel that provisions a farm.
const provisionChannelName = "farm-provision"

// Provision is what this hub's runs need on a farm.
type Provision struct {
	// Toolchain is this machine's toolchain of the hub's first farm language;
	// an empty version leaves the farm's runs the farm's own.
	Toolchain farmwire.Toolchain
	// Root is the distribution of Toolchain on this machine, which a farm that lacks it is sent.
	Root string
	// Packages are the OS packages a tier run of the hub needs.
	Packages []string
	// Extras are this machine's toolchains of the hub's other languages, which its runs need beside Toolchain.
	Extras []ExtraToolchain
}

// ExtraToolchain is this machine's toolchain of a language other than the hub's first, which the hub's runs need.
type ExtraToolchain struct {
	Toolchain farmwire.Toolchain
	// Root is the distribution of Toolchain on this machine, which a farm that lacks it is sent.
	Root string
}

// ExtraToolchains returns the toolchains of the provision's extras, in order.
func (p Provision) ExtraToolchains() []farmwire.Toolchain {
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
// The node-dist toolchain is the official Node.js distribution two levels above the node program on PATH.
// Its version is what `node --version` prints.
// The rustup toolchain is the sysroot `rustc --print sysroot` prints in dir, resolved through its links.
// Its version is rustc's release, a pre-release's commit date after it, `+nextest` and cargo-nextest's version.
func CallerToolchain(ctx context.Context, languages farmlang.Table, language farmwire.Language, dir string) (farmwire.Toolchain, string, error) {
	row, err := hubLanguageOf(languages, language)
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	return row.callerToolchain(ctx, dir)
}

// dotnetRoot returns the root of the .NET distribution that the `dotnet --list-sdks` output listed lists version in.
// A line of it reads `<version> [<sdk directory>]`,
// and the root holds that sdk directory.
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

// probeContextKey keys the mark of a polling probe on a context.
type probeContextKey struct{}

// ProbeContext returns ctx marked as one of a polling probe.
// A toolchain read under it logs each program it starts as a quiet start, so a poll does not fill the log.
func ProbeContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, probeContextKey{}, true)
}

// runToolchain runs the toolchain program with args in the directory dir and returns its standard output.
// An empty dir is the directory of this process.
// env is the program's environment;
// nil means this process's.
// Once ctx ends, it returns within a few seconds of the program's kill, even while a child of the program lives on.
func runToolchain(ctx context.Context, dir string, env []string, program string, args ...string) (string, error) {
	cmd := spawn.Command(ctx, program, args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, env, toolchainWaitDelay
	output := spawn.Output
	if ctx.Value(probeContextKey{}) != nil {
		output = spawn.OutputQuiet
	}
	out, err := output(cmd, "toolchain program "+program+" "+strings.Join(args, " "))
	if errors.Is(err, exec.ErrWaitDelay) {
		// The program itself succeeded and its output is whole;
		// only a child of it still held the pipes.
		err = nil
	}
	if err != nil {
		return "", fmt.Errorf("farmlisten: run `%s %s`: %w", program, strings.Join(args, " "), err)
	}
	return string(out), nil
}

// sendsToolchain reports whether a farm whose Hello is hello is sent the distribution of toolchain.
func sendsToolchain(hello farmwire.Hello, toolchain farmwire.Toolchain) bool {
	return toolchain.Version != "" && hello.Serves(toolchain.Language) && !slices.Contains(hello.Toolchains, toolchain)
}

// ProvisionChannel returns the channel that sends each farm it opens on the provision of this hub's runs.
// languages say how each toolchain distribution travels.
func ProvisionChannel(provision Provision, languages farmlang.Table) farmlisten.Channel {
	return farmlisten.Channel{
		Name: provisionChannelName,
		Open: func(link *farmlisten.HeldLink, hello farmwire.Hello) {
			sendProvision(link, hello, provision, languages)
		},
	}
}

// WithDigest returns toolchain with the digest of its distribution at root on this machine.
// languages say what of root travels to a farm, which is what the digest covers.
func WithDigest(languages farmlang.Table, toolchain farmwire.Toolchain, root string) (farmwire.Toolchain, error) {
	stream, writer := io.Pipe()
	go func() { writer.CloseWithError(writeToolchainRoot(writer, languages, toolchain, root)) }()
	digest, err := farmwire.DistributionDigest(stream)
	// A writer still at work after a failed read must not block for good.
	stream.CloseWithError(err)
	toolchain.Digest = digest
	return toolchain, err
}

// unreadToolchain is a toolchain whose distribution on this machine cannot be read, and why.
type unreadToolchain struct {
	toolchain farmwire.Toolchain
	cause     error
}

// withDigests returns the provision with the digest of each toolchain a farm whose Hello is hello may be sent.
// A toolchain whose distribution cannot be read is returned in unread.
// Such an extra one is left out of the provision, and such a Toolchain keeps its language alone.
func (p Provision) withDigests(hello farmwire.Hello, languages farmlang.Table) (result Provision, unread []unreadToolchain) {
	digested := func(toolchain farmwire.Toolchain, root string) (farmwire.Toolchain, error) {
		if toolchain.Version == "" || !hello.Serves(toolchain.Language) {
			return toolchain, nil
		}
		return WithDigest(languages, toolchain, root)
	}
	first, err := digested(p.Toolchain, p.Root)
	if err != nil {
		unread = append(unread, unreadToolchain{toolchain: p.Toolchain, cause: err})
		first = farmwire.Toolchain{Language: p.Toolchain.Language}
	}
	p.Toolchain = first
	extras := make([]ExtraToolchain, 0, len(p.Extras))
	for _, extra := range p.Extras {
		toolchain, err := digested(extra.Toolchain, extra.Root)
		if err != nil {
			unread = append(unread, unreadToolchain{toolchain: extra.Toolchain, cause: err})
			continue
		}
		extras = append(extras, ExtraToolchain{Toolchain: toolchain, Root: extra.Root})
	}
	p.Extras = extras
	return p, unread
}

// sendProvision sends the farm of link, whose Hello was hello, the provision want.
// Each toolchain is named with the digest of its distribution on this machine.
// So a farm that holds another distribution of the same version lacks it.
// When the farm lacks the toolchain, this machine's distribution of it follows, ended by an end frame.
// The distribution of each extra toolchain the farm lacks follows in turn, each ended by its own end frame.
// A toolchain of a language the farm does not run is not sent, and such an extra one is not named either.
// A failure is logged.
// A toolchain whose distribution cannot be read is neither named by its version nor sent, and link withholds it.
// A distribution that cannot be sent whole closes the connection, with no end frame sent:
// a stream cut at an entry boundary would read to the farm as a whole one.
func sendProvision(link *farmlisten.HeldLink, hello farmwire.Hello, want Provision, languages farmlang.Table) {
	want, unread := want.withDigests(hello, languages)
	for _, withheld := range unread {
		netlog.Warn("farmlisten: this machine's toolchain distribution cannot be read, and the farm runs nothing of its language",
			"machine", link.Machine(), "language", withheld.toolchain.Language, "err", withheld.cause)
		link.Withhold(withheld.toolchain)
	}
	request := farmwire.Provision{
		Toolchain: want.Toolchain, SendsToolchain: sendsToolchain(hello, want.Toolchain), Packages: want.Packages,
		ExtraToolchains: slices.DeleteFunc(want.ExtraToolchains(), func(toolchain farmwire.Toolchain) bool {
			return !hello.Serves(toolchain.Language)
		}),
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
	if err := link.Conn().Send(farmwire.Frame{Type: farmwire.FrameProvision, Body: body}); err != nil {
		netlog.Debug("farmlisten: a farm's provision request was not sent", "machine", link.Machine(), "err", err)
		return
	}
	for _, distribution := range sent {
		netlog.Info("farmlisten: sending a farm this machine's toolchain distribution", "machine", link.Machine(),
			"language", distribution.Toolchain.Language, "version", distribution.Toolchain.Version, "root", distribution.Root)
		if err := writeToolchainRoot(farmwire.NewToolchainWriter(link.Conn()), languages, distribution.Toolchain, distribution.Root); err != nil {
			netlog.Warn("farmlisten: a farm got no whole toolchain distribution, and its connection is closed",
				"machine", link.Machine(), "err", err)
			link.Conn().Close()
			return
		}
		if err := link.Conn().Send(farmwire.Frame{Type: farmwire.FrameToolchainEnd}); err != nil {
			netlog.Debug("farmlisten: the end of a toolchain distribution was not sent", "machine", link.Machine(), "err", err)
			return
		}
	}
}

// writeToolchainRoot writes the distribution of toolchain at root to w as a tar stream of regular files and directories.
// A .NET distribution travels with what a .NET install consists of alone, its installed workloads included.
// Of its sdk directory's SDKs, only the one of toolchain's version travels.
// A uv-managed CPython travels with the uv on this machine's PATH in its bin directory, after the install's own entries.
// A Node.js distribution travels with node and npm's package alone.
// Its bin/npm and bin/npx travel as scripts that run npm's own files with that node.
// A rustup toolchain travels without share and lib/rustlib/src.
// The cargo-nextest on this machine's PATH travels in its bin directory.
// Every symbolic link is resolved: its target's content travels under the link's own name.
func writeToolchainRoot(w io.Writer, languages farmlang.Table, toolchain farmwire.Toolchain, root string) error {
	row, err := hubLanguageOf(languages, toolchain.Language)
	if err != nil {
		return err
	}
	carried, err := row.toolchain.carriedFiles(row.facts.Programs)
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
		// An install that holds the file already sends its own,
		// and a stream names each entry once.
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
