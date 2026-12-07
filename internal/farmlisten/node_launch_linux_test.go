// node_launch_linux_test.go runs the npm and npx programs a node-dist distribution travels with, once unpacked.

package farmlisten_test

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNodeDistNpmProgramsRunNpmsFilesWithTheNodeBesideThem(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	dir := t.TempDir()
	root := filepath.Join(dir, "node-v20.11.1-linux-x64")
	writeNodeDist(t, root, true)
	table, err := langtable.Parse([]byte(nodeTable))
	mustDo(t, err)
	var stream bytes.Buffer
	mustDo(t, farmlisten.WriteToolchainRoot(&stream, table, farmwire.Toolchain{Language: "node", Version: "v20.11.1"}, root))
	unpacked := filepath.Join(dir, "unpacked")
	unpackToolchainStream(t, stream.Bytes(), unpacked)
	bin := filepath.Join(unpacked, "bin")
	// This node prints the arguments it runs with, one per line.
	mustDo(t, os.WriteFile(filepath.Join(bin, "node"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0o755))

	tests := []struct {
		program string
		want    string
	}{
		{"npm", bin + "/../lib/node_modules/npm/bin/npm-cli.js\nci\na b\n"},
		{"npx", bin + "/../lib/node_modules/npm/bin/npx-cli.js\nci\na b\n"},
	}
	for _, tt := range tests {
		t.Run(tt.program, func(t *testing.T) {
			t.Parallel()
			command := exec.Command(filepath.Join(bin, tt.program), "ci", "a b")
			command.Env = []string{}

			out, err := command.Output()

			if err != nil || string(out) != tt.want {
				t.Errorf("bin/%s ci 'a b' = %q, %v; want %q", tt.program, out, err, tt.want)
			}
		})
	}
}

// unpackToolchainStream writes the directories and regular files of the tar stream stream below dir.
// Each file takes its header's mode.
func unpackToolchainStream(t *testing.T, stream []byte, dir string) {
	t.Helper()
	reader := tar.NewReader(bytes.NewReader(stream))
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return
		}
		mustDo(t, err)
		target := filepath.Join(dir, filepath.FromSlash(header.Name))
		switch header.Typeflag {
		case tar.TypeDir:
			mustDo(t, os.MkdirAll(target, 0o755))
		case tar.TypeReg:
			content, err := io.ReadAll(reader)
			mustDo(t, err)
			mustDo(t, os.MkdirAll(filepath.Dir(target), 0o755))
			mustDo(t, os.WriteFile(target, content, header.FileInfo().Mode().Perm()))
		default:
			t.Fatalf("stream entry %s has type %q; want a directory or regular file", header.Name, header.Typeflag)
		}
	}
}
