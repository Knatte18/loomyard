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

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestStoreToolchainKeepsADistributionOnlyWithItsProgram(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	goToolchain := farmwire.Toolchain{Language: farmwire.LanguageGo, Version: "go1.99.0"}
	dotnetToolchain := farmwire.Toolchain{Language: farmwire.Language("dotnet"), Version: "8.0.100"}
	tests := []struct {
		name      string
		toolchain farmwire.Toolchain
		// program is the slash path, in a distribution, of the language's toolchain program.
		program string
		// existing are the files, by path, already held:
		// in the sent distribution's directory, or in the version's own when they hold the program.
		existing map[string]string
		// stream are the files, by path, of the distribution that is sent.
		stream  map[string]string
		wantErr string
		// wantProgram is the content of the program a run of the caller uses; empty means the distribution is not kept.
		wantProgram string
		// wantAbsent is a path that the kept directory does not hold.
		wantAbsent string
	}{
		{"ADirectoryWithoutAGoProgramIsReplaced", goToolchain, "bin/go", map[string]string{"stale": "x"},
			map[string]string{"bin/go": "new"}, "", "new", "stale"},
		{"TheSentGoIsUsedWhereAnotherOfItsVersionIsHeld", goToolchain, "bin/go", map[string]string{"bin/go": "old"},
			map[string]string{"bin/go": "new"}, "", "new", ""},
		{"AGoDistributionWithoutAGoProgramIsRefused", goToolchain, "bin/go", nil,
			map[string]string{"README": "x"}, "the distribution holds no go program at bin/go", "", ""},
		{"ADotnetDistributionWithItsHostProgramAtItsRootIsKept", dotnetToolchain, "dotnet", nil,
			map[string]string{"dotnet": "new", "sdk/8.0.100/dotnet.dll": "x"}, "", "new", ""},
		{"ADotnetDistributionWithoutItsHostProgramIsRefused", dotnetToolchain, "dotnet", nil,
			map[string]string{"sdk/8.0.100/dotnet.dll": "x"}, "the distribution holds no dotnet program at dotnet", "", ""},
		{"ADistributionOfAnotherDigestThanTheCallerNamedIsRefused",
			farmwire.Toolchain{Language: farmwire.LanguageGo, Version: "go1.99.0", Digest: strings.Repeat("0", 64)}, "bin/go", nil,
			map[string]string{"bin/go": "new"}, "and the caller named 000", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := &machine{toolchains: t.TempDir()}
			directory := toolchainDir(m.toolchains, tt.toolchain.Language)
			sent, err := io.ReadAll(distributionStream(t, tt.stream))
			mustDo(t, err)
			toolchain := tt.toolchain
			if toolchain.Digest == "" {
				toolchain.Digest, err = farmwire.DistributionDigest(bytes.NewReader(sent))
				mustDo(t, err)
			}
			target := distributionDir(m.toolchains, toolchain)
			existingDir := target
			if _, whole := tt.existing[tt.program]; whole {
				existingDir = distributionDir(m.toolchains, toolchain.VersionOnly())
			}
			for name, content := range tt.existing {
				mustDo(t, os.MkdirAll(filepath.Dir(filepath.Join(existingDir, name)), 0o755))
				mustDo(t, os.WriteFile(filepath.Join(existingDir, name), []byte(content), 0o755))
			}
			mustDo(t, os.MkdirAll(directory, 0o755))
			staging := filepath.Join(directory, ".incoming-test")
			mustDo(t, os.Mkdir(staging, 0o755))

			err = m.storeToolchain(toolchain, io.NopCloser(bytes.NewReader(sent)), staging)

			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("storeToolchain() error = %v; want one naming %q", err, tt.wantErr)
			}
			_, program, _ := findToolchain(m.toolchains, toolchain)
			kept, readErr := os.ReadFile(program)
			if tt.wantProgram == "" && readErr == nil || tt.wantProgram != "" && string(kept) != tt.wantProgram {
				t.Errorf("kept %s = %q, %v; want %q", tt.program, kept, readErr, tt.wantProgram)
			}
			if earlier, whole := tt.existing[tt.program]; whole {
				held, err := os.ReadFile(filepath.Join(existingDir, filepath.FromSlash(tt.program)))
				if err != nil || string(held) != earlier {
					t.Errorf("the other distribution's %s = %q, %v; want %q left for its own callers", tt.program, held, err, earlier)
				}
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
	tiercheck.Require(t, 0)
	t.Parallel()
	toolchain := farmwire.Toolchain{Language: farmwire.LanguageGo, Version: "go1.99.0"}
	m := &machine{toolchains: t.TempDir()}
	directory := toolchainDir(m.toolchains, toolchain.Language)
	mustDo(t, os.MkdirAll(directory, 0o755))
	staging := filepath.Join(directory, ".incoming-test")
	mustDo(t, os.Mkdir(staging, 0o755))
	other, err := filelock.Acquire(filepath.Join(m.toolchains, netdirs.FarmToolchainStoreLockName))
	mustDo(t, err)
	t.Cleanup(func() { _ = other.Release() })

	stream := distributionStream(t, map[string]string{"bin/go": "new"})
	digest, err := farmwire.DistributionDigest(distributionStream(t, map[string]string{"bin/go": "new"}))
	mustDo(t, err)
	toolchain.Digest = digest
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
	target := distributionDir(m.toolchains, toolchain)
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
