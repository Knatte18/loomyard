// beneath_linux_test.go covers the symlink-free opens and dials over a temp directory.

package beneath_test

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/beneath"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestOpenAndDialFollowNoLink(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{filepath.Join(root, "dir"), outside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	outsideFile := filepath.Join(outside, "secret")
	writeFile(t, outsideFile, "outside")
	writeFile(t, filepath.Join(root, "dir", "file"), "inside")
	symlink(t, outsideFile, filepath.Join(root, "leaf-link"))
	symlink(t, outside, filepath.Join(root, "dir-link"))

	listener, err := net.Listen("unix", filepath.Join(root, "dir", "s"))
	if err != nil {
		t.Skipf("cannot bind a unix socket under %s: %v", root, err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	symlink(t, filepath.Join(root, "dir", "s"), filepath.Join(root, "socket-link"))

	t.Run("RegularFileOpens", func(t *testing.T) {
		t.Parallel()
		file, err := beneath.Open(root, "dir/file", os.O_RDONLY, 0)
		if err != nil {
			t.Fatalf("Open(dir/file) error = %v; want nil", err)
		}
		defer file.Close()
		buf := make([]byte, 16)
		n, _ := file.Read(buf)
		if got := string(buf[:n]); got != "inside" {
			t.Errorf("Open(dir/file) read %q; want %q", got, "inside")
		}
	})

	for _, rel := range []string{"leaf-link", "dir-link/secret", "../outside/secret"} {
		t.Run("Refuses_"+rel, func(t *testing.T) {
			t.Parallel()
			file, err := beneath.Open(root, rel, os.O_RDWR, 0)
			if err == nil {
				file.Close()
				t.Fatalf("Open(%q) error = nil; want a refusal", rel)
			}
			if got := readFile(t, outsideFile); got != "outside" {
				t.Errorf("the outside file holds %q after Open(%q); want it unchanged", got, rel)
			}
		})
	}

	t.Run("SocketDials", func(t *testing.T) {
		t.Parallel()
		conn, err := beneath.Dial(root, "dir/s")
		if err != nil {
			t.Fatalf("Dial(dir/s) error = %v; want nil", err)
		}
		conn.Close()
	})

	t.Run("SocketLinkRefused", func(t *testing.T) {
		t.Parallel()
		conn, err := beneath.Dial(root, "socket-link")
		if err == nil {
			conn.Close()
			t.Fatal("Dial(socket-link) error = nil; want a refusal")
		}
	})
}

// writeFile writes content to the file at path.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// readFile returns the content of the file at path.
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// symlink creates link as a symbolic link to target.
func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}
