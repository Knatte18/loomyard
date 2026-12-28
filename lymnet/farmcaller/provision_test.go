// provision_test.go covers when a farm is sent this machine's toolchain distribution, and the stream it is sent as.

package farmcaller_test

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestSendsToolchain(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	goLanguage, dotnet := farmwire.LanguageGo, farmwire.Language("dotnet")
	held := farmwire.Hello{Toolchains: []farmwire.Toolchain{
		{Language: goLanguage, Version: "go1.26"},
		{Language: goLanguage, Version: "go1.25.4"},
		{Language: dotnet, Version: "10.0.115"},
	}}
	tests := []struct {
		name      string
		toolchain farmwire.Toolchain
		want      bool
	}{
		{"TheFarmHoldsTheGoToolchain", farmwire.Toolchain{Language: goLanguage, Version: "go1.25.4"}, false},
		{"TheFarmHoldsTheDotnetToolchain", farmwire.Toolchain{Language: dotnet, Version: "10.0.115"}, false},
		{"OnlyAnExactVersionCounts", farmwire.Toolchain{Language: goLanguage, Version: "go1.26.0"}, true},
		{"ANewGoVersion", farmwire.Toolchain{Language: goLanguage, Version: "go1.27.1"}, true},
		{"ANewDotnetVersion", farmwire.Toolchain{Language: dotnet, Version: "10.0.116"}, true},
		{"ADotnetVersionTheFarmHoldsForGo", farmwire.Toolchain{Language: goLanguage, Version: "10.0.115"}, true},
		{"AGoVersionTheFarmHoldsForDotnet", farmwire.Toolchain{Language: dotnet, Version: "go1.25.4"}, true},
		{"NoGoVersion", farmwire.Toolchain{Language: goLanguage}, false},
		{"NoDotnetVersion", farmwire.Toolchain{Language: dotnet}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := farmcaller.SendsToolchain(held, tt.toolchain); got != tt.want {
				t.Errorf("SendsToolchain(%+v, %+v) = %v; want %v", held.Toolchains, tt.toolchain, got, tt.want)
			}
		})
	}
}

func TestDotnetRoot(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	listed := "9.0.100 [/usr/lib/dotnet/sdk]\n10.0.115 [/usr/lib/dotnet/sdk]\n"
	tests := []struct {
		name     string
		listed   string
		version  string
		wantRoot string
		wantOK   bool
	}{
		{"TheLastListedVersion", listed, "10.0.115", "/usr/lib/dotnet", true},
		{"AnEarlierListedVersion", listed, "9.0.100", "/usr/lib/dotnet", true},
		{"AVersionNotListed", listed, "8.0.100", "", false},
		{"AVersionThatOnlyPrefixesAListedOne", listed, "10.0.11", "", false},
		{"AnotherSdkDirectory", "10.0.115 [/opt/dotnet/sdk]\n", "10.0.115", "/opt/dotnet", true},
		{"ALineWithNoBrackets", "10.0.115 /usr/lib/dotnet/sdk\n", "10.0.115", "", false},
		{"NoOutput", "", "10.0.115", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, ok := farmcaller.DotnetRoot(tt.listed, tt.version)
			if root != tt.wantRoot || ok != tt.wantOK {
				t.Errorf("DotnetRoot(%q, %q) = %q, %v; want %q, %v", tt.listed, tt.version, root, ok, tt.wantRoot, tt.wantOK)
			}
		})
	}
}

// goToolchain is a Go toolchain of a made-up version.
var goToolchain = farmwire.Toolchain{Language: farmwire.LanguageGo, Version: "go1.99.0"}

// entry is one entry of a tar stream: its name, its type and a regular file's content.
type entry struct {
	name     string
	typeflag byte
	content  string
}

// entriesOf returns the entries of the tar stream stream, in order.
func entriesOf(t *testing.T, stream []byte) []entry {
	t.Helper()
	reader := tar.NewReader(bytes.NewReader(stream))
	var entries []entry
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return entries
		}
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, entry{header.Name, header.Typeflag, string(content)})
	}
}

// mustDo fails the test on err.
func mustDo(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestWriteToolchainRoot(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	t.Run("EveryLinkIsResolved", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		root := filepath.Join(dir, "go")
		mustDo(t, os.MkdirAll(filepath.Join(root, "bin"), 0o755))
		mustDo(t, os.WriteFile(filepath.Join(root, "bin", "go"), []byte("binary"), 0o755))
		mustDo(t, os.MkdirAll(filepath.Join(dir, "share", "src"), 0o755))
		mustDo(t, os.WriteFile(filepath.Join(dir, "share", "src", "a.go"), []byte("package a"), 0o644))
		// As in a distribution package, src is a relative link to a directory outside the root.
		mustDo(t, os.Symlink("../share/src", filepath.Join(root, "src")))
		mustDo(t, os.Symlink("go", filepath.Join(root, "bin", "gofmt")))

		var stream bytes.Buffer
		mustDo(t, farmcaller.WriteToolchainRoot(&stream, netkit.ShippedFarmLanguages(), goToolchain, root))

		want := []entry{
			{"bin/", tar.TypeDir, ""},
			{"bin/go", tar.TypeReg, "binary"},
			{"bin/gofmt", tar.TypeReg, "binary"},
			{"src/", tar.TypeDir, ""},
			{"src/a.go", tar.TypeReg, "package a"},
		}
		if got := entriesOf(t, stream.Bytes()); !slices.Equal(got, want) {
			t.Errorf("WriteToolchainRoot() entries = %+v; want %+v", got, want)
		}
	})

	t.Run("ADotnetDistributionKeepsItsOwnSdkAndWorkloadsAndNoStateOfTheUser", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), ".dotnet")
		write := func(files ...string) {
			for _, name := range files {
				file := filepath.Join(root, filepath.FromSlash(name))
				mustDo(t, os.MkdirAll(filepath.Dir(file), 0o755))
				mustDo(t, os.WriteFile(file, []byte(name), 0o644))
			}
		}
		installed := []string{
			"LICENSE.txt", "ThirdPartyNotices.txt", "dnx", "dotnet", "host/fxr/10.0.15/libhostfxr.so",
			"library-packs/a.nupkg", "metadata/workloads/10.0.100/InstalledWorkloads/wasm-tools",
			"packs/Microsoft.NETCore.App.Ref/10.0.15/a.dll", "sdk/10.0.115/dotnet.dll",
			"sdk-manifests/10.0.100/a/WorkloadManifest.json", "shared/Microsoft.NETCore.App/10.0.15/b.dll",
			"template-packs/b.nupkg", "templates/10.0.15/c.nupkg", "tool-packs/c/c.dll",
		}
		write(installed...)
		write("sdk/9.0.100/dotnet.dll", "corefx/cryptography/x509stores/my/key.pfx", "10.0.115.dotnetFirstUseSentinel")
		toolchain := farmwire.Toolchain{Language: "dotnet", Version: "10.0.115"}
		before, err := farmcaller.WithDigest(netkit.ShippedFarmLanguages(), toolchain, root)
		mustDo(t, err)
		// What a dotnet command writes between the read for the digest and the read for the send.
		write("10.0.115.toolpath.sentinel", "TelemetryStorageService/a.trn", "tools/.store/a", "sdk-advertising/10.0.100/a", "later/a")

		var stream bytes.Buffer
		mustDo(t, farmcaller.WriteToolchainRoot(&stream, netkit.ShippedFarmLanguages(), toolchain, root))

		var want []entry
		for _, name := range installed {
			want = append(want, entry{name, tar.TypeReg, name})
			for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
				want = append(want, entry{dir + "/", tar.TypeDir, ""})
			}
		}
		byName := func(a, b entry) int { return strings.Compare(a.name, b.name) }
		slices.SortFunc(want, byName)
		want = slices.Compact(want)
		got := entriesOf(t, stream.Bytes())
		slices.SortFunc(got, byName)
		if !slices.Equal(got, want) {
			t.Errorf("WriteToolchainRoot() entries = %+v; want %+v", got, want)
		}
		if digest, err := farmwire.DistributionDigest(&stream); err != nil || digest != before.Digest {
			t.Errorf("digest of the stream sent = %q, %v; want the %q named before the user's state changed", digest, err, before.Digest)
		}
	})

	t.Run("ALinkBackToAnEnclosingDirectoryIsRefused", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "go")
		mustDo(t, os.MkdirAll(filepath.Join(root, "misc"), 0o755))
		mustDo(t, os.Symlink("..", filepath.Join(root, "misc", "loop")))

		err := farmcaller.WriteToolchainRoot(io.Discard, netkit.ShippedFarmLanguages(), goToolchain, root)

		if err == nil || !strings.Contains(err.Error(), "leads back to") {
			t.Errorf("WriteToolchainRoot() error = %v; want a refusal of the loop", err)
		}
	})

	t.Run("ANodeDistributionKeepsNodeAndNpmAloneAndWritesNpmsPrograms", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "node-v20.11.1-linux-x64")
		writeNodeDist(t, root, true)

		var stream bytes.Buffer
		mustDo(t, farmcaller.WriteToolchainRoot(&stream, netkit.NodeFarmLanguage(), farmwire.Toolchain{Language: "typescript", Version: "v20.11.1"}, root))

		want := []entry{
			{"bin/", tar.TypeDir, ""},
			{"bin/node", tar.TypeReg, "node binary"},
			{"lib/", tar.TypeDir, ""},
			{"lib/node_modules/", tar.TypeDir, ""},
			{"lib/node_modules/npm/", tar.TypeDir, ""},
			{"lib/node_modules/npm/bin/", tar.TypeDir, ""},
			{"lib/node_modules/npm/bin/npm-cli.js", tar.TypeReg, "npm cli"},
			{"lib/node_modules/npm/bin/npx-cli.js", tar.TypeReg, "npx cli"},
			{"lib/node_modules/npm/package.json", tar.TypeReg, "{}"},
			{"bin/npm", tar.TypeReg, "#!/bin/sh\nbin=\"${0%/*}\"\nexec \"$bin/node\" \"$bin/../lib/node_modules/npm/bin/npm-cli.js\" \"$@\"\n"},
			{"bin/npx", tar.TypeReg, "#!/bin/sh\nbin=\"${0%/*}\"\nexec \"$bin/node\" \"$bin/../lib/node_modules/npm/bin/npx-cli.js\" \"$@\"\n"},
		}
		if got := entriesOf(t, stream.Bytes()); !slices.Equal(got, want) {
			t.Errorf("WriteToolchainRoot() entries = %+v; want %+v", got, want)
		}
	})
}

// TestWriteToolchainRoot_APythonInstallCarriesTheUVOnPath is not parallel: it sets PATH, which the send reads uv from.
func TestWriteToolchainRoot_APythonInstallCarriesTheUVOnPath(t *testing.T) {
	tiercheck.Require(t, 0)
	dir := t.TempDir()
	bin := filepath.Join(dir, "path")
	mustDo(t, os.MkdirAll(bin, 0o755))
	mustDo(t, os.WriteFile(filepath.Join(bin, "uv"), []byte("uv binary"), 0o755))
	t.Setenv("PATH", bin)
	root := filepath.Join(dir, "cpython-3.12.7-linux-x86_64-gnu")
	mustDo(t, os.MkdirAll(filepath.Join(root, "bin"), 0o755))
	mustDo(t, os.WriteFile(filepath.Join(root, "bin", "python3"), []byte("interpreter"), 0o755))

	var stream bytes.Buffer
	python := farmwire.Toolchain{Language: "python", Version: "3.12.7+uv0.13.9"}
	mustDo(t, farmcaller.WriteToolchainRoot(&stream, netkit.ShippedFarmLanguages(), python, root))

	want := []entry{
		{"bin/", tar.TypeDir, ""},
		{"bin/python3", tar.TypeReg, "interpreter"},
		{"bin/uv", tar.TypeReg, "uv binary"},
	}
	if got := entriesOf(t, stream.Bytes()); !slices.Equal(got, want) {
		t.Errorf("WriteToolchainRoot() entries = %+v; want %+v", got, want)
	}
}

func TestUVInstallOf(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	mustDo(t, err)
	installs := filepath.Join(dir, "uv", "python")
	install := filepath.Join(installs, "cpython-3.12.7-linux-x86_64-gnu")
	interpreter := filepath.Join(install, "bin", "python3.12")
	mustDo(t, os.MkdirAll(filepath.Dir(interpreter), 0o755))
	mustDo(t, os.WriteFile(interpreter, []byte("interpreter"), 0o755))
	venvPython := filepath.Join(dir, "worktree", ".venv", "bin", "python")
	mustDo(t, os.MkdirAll(filepath.Dir(venvPython), 0o755))
	mustDo(t, os.Symlink(interpreter, venvPython))
	system := filepath.Join(dir, "usr", "bin", "python3")
	mustDo(t, os.MkdirAll(filepath.Dir(system), 0o755))
	mustDo(t, os.WriteFile(system, []byte("interpreter"), 0o755))

	root, resolved, err := farmcaller.UVInstallOf(installs, venvPython)
	if err != nil || root != install || resolved != interpreter {
		t.Errorf("UVInstallOf(a .venv interpreter) = %q, %q, %v; want %q, %q", root, resolved, err, install, interpreter)
	}
	if _, _, err := farmcaller.UVInstallOf(installs, system); err == nil || !strings.Contains(err.Error(), "no uv-managed CPython") {
		t.Errorf("UVInstallOf(a system interpreter) error = %v; want one naming no uv-managed CPython", err)
	}
	version, err := farmcaller.UVPythonVersion("Python 3.12.7\n", "uv 0.13.9 (x86_64-unknown-linux-gnu)\n")
	if err != nil || version != "3.12.7+uv0.13.9" {
		t.Errorf("UVPythonVersion() = %q, %v; want 3.12.7+uv0.13.9", version, err)
	}
}

func TestAFailedToolchainSendClosesTheConnectionWithNoEndFrame(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	root := filepath.Join(t.TempDir(), "go")
	mustDo(t, os.MkdirAll(filepath.Join(root, "bin"), 0o755))
	mustDo(t, os.WriteFile(filepath.Join(root, "bin", "go"), nil, 0o755))
	// Far more than a socket buffers, so the send waits inside bin/go until the farm reads on.
	mustDo(t, os.Truncate(filepath.Join(root, "bin", "go"), 16<<20))
	// misc sorts after bin, so the stream is cut after a whole entry, which reads as a complete archive.
	mustDo(t, os.MkdirAll(filepath.Join(root, "misc"), 0o755))
	opts, _ := farmkit.Listen(t, farmkit.ShortPaths(t), func(opts *farmlisten.Options) {
		opts.Toolchain = goToolchain
		opts.Channels = []farmlisten.Channel{farmcaller.ProvisionChannel(
			farmcaller.Provision{Toolchain: goToolchain, Root: root}, netkit.ShippedFarmLanguages())}
	})
	conn := farmkit.GreetAs(t, opts.Paths.Farms, farmwire.Hello{
		BuildID: "build-1", Protocol: farmwire.ProtocolVersion, Slots: 1, Machine: "septim", PeerName: "septim",
	})

	requested := false
	for {
		frame, err := farmkit.Receive(t, conn)
		if err != nil {
			break
		}
		switch frame.Type {
		case farmwire.FrameProvision:
			// The distribution was read whole for its digest, and can no longer be read whole for the send.
			requested = true
			mustDo(t, os.Symlink("../nowhere", filepath.Join(root, "misc", "dangling")))
		case farmwire.FrameToolchainEnd:
			t.Fatal("the farm read an end frame after a toolchain distribution that was cut short; want the connection closed")
		}
	}
	if !requested {
		t.Error("the connection closed before the farm read the provision request; want it closed during the send")
	}
}
