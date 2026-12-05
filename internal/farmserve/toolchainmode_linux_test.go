// toolchainmode_linux_test.go covers the modes of a kept toolchain distribution under a server's restrictive umask.

package farmserve

import (
	"archive/tar"
	"bytes"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestStoreToolchainOpensTheDistributionToEveryUserUnderAnyUmask keeps a .NET distribution under the umask 077.
// A farm server started over SSH inherits that umask from its start program.
// It then sends the distribution again over a kept copy whose modes are closed, as an earlier server left it.
// It does not run in parallel: the umask belongs to the process, and every file the package's tests create takes it.
func TestStoreToolchainOpensTheDistributionToEveryUserUnderAnyUmask(t *testing.T) {
	tiergate.Require(t, 0)
	previous := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(previous) })
	toolchain := farmwire.Toolchain{Language: farmwire.Language("dotnet"), Version: "8.0.100"}
	m := &machine{toolchains: t.TempDir()}
	directory := toolchainDir(m.toolchains, toolchain.Language)
	mustDo(t, os.MkdirAll(directory, 0o755))
	target := filepath.Join(directory, toolchain.Version)
	wanted := map[string]fs.FileMode{
		"dotnet":                 0o755,
		"sdk":                    fs.ModeDir | 0o755,
		"sdk/8.0.100":            fs.ModeDir | 0o755,
		"sdk/8.0.100/dotnet.dll": 0o644,
	}

	for _, send := range []struct {
		name string
		// before changes the kept distribution ahead of the send.
		before func(t *testing.T)
	}{
		{"ANewVersion", func(*testing.T) {}},
		{"AVersionKeptWithClosedModes", func(t *testing.T) {
			for name, mode := range wanted {
				mustDo(t, os.Chmod(filepath.Join(target, filepath.FromSlash(name)), mode.Perm()&^0o077))
			}
		}},
	} {
		send.before(t)
		staging := filepath.Join(directory, ".incoming-"+send.name)
		mustDo(t, os.Mkdir(staging, 0o755))

		if err := m.storeToolchain(toolchain, io.NopCloser(dotnetDistribution(t)), staging); err != nil {
			t.Fatalf("%s: storeToolchain() error = %v", send.name, err)
		}

		for name, want := range wanted {
			info, err := os.Lstat(filepath.Join(target, filepath.FromSlash(name)))
			if err != nil {
				t.Errorf("%s: Lstat(%s) error = %v", send.name, name, err)
				continue
			}
			if got := info.Mode(); got != want {
				t.Errorf("%s: mode of %s = %v; want %v", send.name, name, got, want)
			}
		}
	}
}

// dotnetDistribution returns the tar stream of a .NET distribution: its host program and one SDK file.
func dotnetDistribution(t *testing.T) io.Reader {
	t.Helper()
	var stream bytes.Buffer
	archive := tar.NewWriter(&stream)
	for _, file := range []struct {
		name string
		mode int64
	}{{"dotnet", 0o755}, {"sdk/8.0.100/dotnet.dll", 0o644}} {
		mustDo(t, archive.WriteHeader(&tar.Header{Name: file.name, Typeflag: tar.TypeReg, Mode: file.mode, Size: 1}))
		_, err := archive.Write([]byte("x"))
		mustDo(t, err)
	}
	mustDo(t, archive.Close())
	return &stream
}
