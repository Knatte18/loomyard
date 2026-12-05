// toolchainstore_test.go covers how a toolchain distribution's stream is kept.
// It becomes a version's directory in its language's toolchain directory.

package farmserve

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStoreToolchainKeepsADistributionOnlyWithItsProgram(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	goToolchain := farmwire.Toolchain{Language: farmwire.LanguageGo, Version: "go1.99.0"}
	dotnetToolchain := farmwire.Toolchain{Language: farmwire.Language("dotnet"), Version: "8.0.100"}
	tests := []struct {
		name      string
		toolchain farmwire.Toolchain
		// program is the slash path, in a distribution, of the language's toolchain program.
		program string
		// existing are the files, by path, that the version's directory already holds.
		existing map[string]string
		// stream are the files, by path, of the distribution that is sent.
		stream  map[string]string
		wantErr string
		// wantProgram is the content of the kept program; empty means no version directory is kept.
		wantProgram string
		// wantAbsent is a path that the kept version directory does not hold.
		wantAbsent string
	}{
		{"ADirectoryWithoutAGoProgramIsReplaced", goToolchain, "bin/go", map[string]string{"stale": "x"},
			map[string]string{"bin/go": "new"}, "", "new", "stale"},
		{"ADirectoryWithAGoProgramIsKept", goToolchain, "bin/go", map[string]string{"bin/go": "old"},
			map[string]string{"bin/go": "new"}, "", "old", ""},
		{"AGoDistributionWithoutAGoProgramIsRefused", goToolchain, "bin/go", nil,
			map[string]string{"README": "x"}, "the distribution holds no go program at bin/go", "", ""},
		{"ADotnetDistributionWithItsHostProgramAtItsRootIsKept", dotnetToolchain, "dotnet", nil,
			map[string]string{"dotnet": "new", "sdk/8.0.100/dotnet.dll": "x"}, "", "new", ""},
		{"ADotnetDistributionWithoutItsHostProgramIsRefused", dotnetToolchain, "dotnet", nil,
			map[string]string{"sdk/8.0.100/dotnet.dll": "x"}, "the distribution holds no dotnet program at dotnet", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := &machine{toolchains: t.TempDir()}
			directory := toolchainDir(m.toolchains, tt.toolchain.Language)
			target := filepath.Join(directory, tt.toolchain.Version)
			for name, content := range tt.existing {
				mustDo(t, os.MkdirAll(filepath.Dir(filepath.Join(target, name)), 0o755))
				mustDo(t, os.WriteFile(filepath.Join(target, name), []byte(content), 0o755))
			}
			mustDo(t, os.MkdirAll(directory, 0o755))
			staging := filepath.Join(directory, ".incoming-test")
			mustDo(t, os.Mkdir(staging, 0o755))

			err := m.storeToolchain(tt.toolchain, io.NopCloser(distributionStream(t, tt.stream)), staging)

			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("storeToolchain() error = %v; want one naming %q", err, tt.wantErr)
			}
			kept, readErr := os.ReadFile(filepath.Join(target, filepath.FromSlash(tt.program)))
			if tt.wantProgram == "" && readErr == nil || tt.wantProgram != "" && string(kept) != tt.wantProgram {
				t.Errorf("kept %s = %q, %v; want %q", tt.program, kept, readErr, tt.wantProgram)
			}
			if tt.wantAbsent != "" {
				if _, err := os.Stat(filepath.Join(target, tt.wantAbsent)); !os.IsNotExist(err) {
					t.Errorf("Stat(%s) error = %v; want the replaced directory's file gone", tt.wantAbsent, err)
				}
			}
		})
	}
}

func TestStoreToolchainWaitsForAnotherServersKeepOnTheSameParent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	toolchain := farmwire.Toolchain{Language: farmwire.LanguageGo, Version: "go1.99.0"}
	m := &machine{toolchains: t.TempDir()}
	directory := toolchainDir(m.toolchains, toolchain.Language)
	mustDo(t, os.MkdirAll(directory, 0o755))
	staging := filepath.Join(directory, ".incoming-test")
	mustDo(t, os.Mkdir(staging, 0o755))
	other, err := lock.AcquireWriteLock(filepath.Join(m.toolchains, lymdirs.FarmToolchainStoreLockName))
	mustDo(t, err)
	t.Cleanup(func() { _ = other.Release() })

	stream := distributionStream(t, map[string]string{"bin/go": "new"})
	done := make(chan error, 1)
	go func() { done <- m.storeToolchain(toolchain, io.NopCloser(stream), staging) }()

	unpacked := filepath.Join(staging, toolchainDistName, "bin", "go")
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(unpacked); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("storeToolchain() returned %v while another server held the store lock; want it waiting", err)
		case <-time.After(5 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("storeToolchain did not unpack %s within the deadline", unpacked)
		}
	}
	// The unpack ends just before the lock is asked for, so a short grace shows whether the keep waits on it.
	select {
	case err := <-done:
		t.Fatalf("storeToolchain() returned %v while another server held the store lock; want it waiting", err)
	case <-time.After(200 * time.Millisecond):
	}
	target := filepath.Join(directory, toolchain.Version)
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("Stat(%s) error = %v; want the version absent while the store lock is held", target, err)
	}

	mustDo(t, other.Release())

	if err := <-done; err != nil {
		t.Fatalf("storeToolchain() error = %v; want none once the lock is released", err)
	}
	if kept, err := os.ReadFile(filepath.Join(target, "bin", "go")); err != nil || string(kept) != "new" {
		t.Errorf("kept bin/go = %q, %v; want %q", kept, err, "new")
	}
}

// distributionStream returns a tar stream of the regular files in files, by path.
func distributionStream(t *testing.T, files map[string]string) io.Reader {
	t.Helper()
	var stream bytes.Buffer
	archive := tar.NewWriter(&stream)
	for name, content := range files {
		mustDo(t, archive.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(content))}))
		_, err := archive.Write([]byte(content))
		mustDo(t, err)
	}
	mustDo(t, archive.Close())
	return &stream
}
