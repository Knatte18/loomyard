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

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestStoreToolchainOpensTheDistributionToEveryUserUnderAnyUmask(t *testing.T) {
	tiercheck.Require(t, 0)
	// Not parallel: the umask belongs to the process,
	// and every file the package's tests create takes it.
	// A farm server started over SSH inherits the umask 077 from its start program.
	previous := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(previous) })
	toolchain := farmwire.Toolchain{Language: farmwire.Language("dotnet"), Version: "8.0.100"}
	m := &machine{toolchains: t.TempDir()}
	directory := toolchainDir(m.toolchains, toolchain.Language)
	mustDo(t, os.MkdirAll(directory, 0o755))
	digest, err := farmwire.DistributionDigest(dotnetDistribution(t))
	mustDo(t, err)
	toolchain.Digest = digest
	target := distributionDir(m.toolchains, toolchain)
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
		// An earlier server left its kept copy with closed modes.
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
