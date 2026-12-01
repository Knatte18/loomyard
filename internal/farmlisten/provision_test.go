// provision_test.go covers when a farm is sent this machine's Go distribution, and the stream it is sent as.

package farmlisten_test

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSendsGo(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	held := farmwire.Hello{GoVersions: []string{"go1.26", "go1.25.4"}}
	tests := []struct {
		name    string
		version string
		want    bool
	}{
		{"TheFarmHoldsTheVersion", "go1.25.4", false},
		{"OnlyAnExactVersionCounts", "go1.26.0", true},
		{"ANewVersion", "go1.27.1", true},
		{"NoCallerVersion", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := farmlisten.SendsGo(held, tt.version); got != tt.want {
				t.Errorf("SendsGo(%q, %q) = %v; want %v", held.GoVersions, tt.version, got, tt.want)
			}
		})
	}
}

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

func TestWriteGoRoot(t *testing.T) {
	tiergate.Require(t, 0)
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
		mustDo(t, farmlisten.WriteGoRoot(&stream, root))

		want := []entry{
			{"bin/", tar.TypeDir, ""},
			{"bin/go", tar.TypeReg, "binary"},
			{"bin/gofmt", tar.TypeReg, "binary"},
			{"src/", tar.TypeDir, ""},
			{"src/a.go", tar.TypeReg, "package a"},
		}
		if got := entriesOf(t, stream.Bytes()); !slices.Equal(got, want) {
			t.Errorf("WriteGoRoot() entries = %+v; want %+v", got, want)
		}
	})

	t.Run("ALinkBackToAnEnclosingDirectoryIsRefused", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "go")
		mustDo(t, os.MkdirAll(filepath.Join(root, "misc"), 0o755))
		mustDo(t, os.Symlink("..", filepath.Join(root, "misc", "loop")))

		err := farmlisten.WriteGoRoot(io.Discard, root)

		if err == nil || !strings.Contains(err.Error(), "leads back to") {
			t.Errorf("WriteGoRoot() error = %v; want a refusal of the loop", err)
		}
	})
}

func TestAFailedGoSendClosesTheConnectionWithNoEndFrame(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := filepath.Join(t.TempDir(), "go")
	mustDo(t, os.MkdirAll(filepath.Join(root, "bin"), 0o755))
	mustDo(t, os.WriteFile(filepath.Join(root, "bin", "go"), []byte("binary"), 0o755))
	// The link sorts after bin/go, so the stream is cut after a whole entry, which reads as a complete archive.
	mustDo(t, os.MkdirAll(filepath.Join(root, "misc"), 0o755))
	mustDo(t, os.Symlink("../nowhere", filepath.Join(root, "misc", "dangling")))
	opts, _ := startOnFreePort(t, farmlisten.NewPaths(t.TempDir()), func(opts *farmlisten.Options) {
		opts.Candidates = func() []string { return []string{"10.0.0.1:7"} }
		opts.Provision = farmlisten.Provision{GoVersion: "go1.99.0", GoRoot: root}
	})
	conn, _ := connectFarm(t, opts.Addr, "septim", 1)

	for {
		frame, err := conn.Receive()
		if err != nil {
			return
		}
		if frame.Type == farmwire.FrameGoEnd {
			t.Fatal("the farm read an end frame after a Go distribution that was cut short; want the connection closed")
		}
	}
}
