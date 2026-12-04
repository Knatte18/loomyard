// openbeneath_linux_test.go covers the symlink-free opens over a temp directory.

package areaengine_test

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestOpenBeneath is not parallel: its chdir subtest changes the process-global working directory.
func TestOpenBeneath(t *testing.T) {
	tiergate.Require(t, 0)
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
		file, err := areaengine.OpenBeneath(root, "dir/file", os.O_RDONLY, 0)
		if err != nil {
			t.Fatalf("OpenBeneath(dir/file) error = %v; want nil", err)
		}
		defer file.Close()
		buf := make([]byte, 16)
		n, _ := file.Read(buf)
		if got := string(buf[:n]); got != "inside" {
			t.Errorf("OpenBeneath(dir/file) read %q; want %q", got, "inside")
		}
	})

	for _, rel := range []string{"leaf-link", "dir-link/secret", "../outside/secret"} {
		t.Run("Refuses_"+rel, func(t *testing.T) {
			file, err := areaengine.OpenBeneath(root, rel, os.O_RDWR, 0)
			if err == nil {
				file.Close()
				t.Fatalf("OpenBeneath(%q) error = nil; want a refusal", rel)
			}
			if got := readFile(t, outsideFile); got != "outside" {
				t.Errorf("the outside file holds %q after OpenBeneath(%q); want it unchanged", got, rel)
			}
		})
	}

	t.Run("SocketDials", func(t *testing.T) {
		conn, err := areaengine.DialBeneath(root, "dir/s")
		if err != nil {
			t.Fatalf("DialBeneath(dir/s) error = %v; want nil", err)
		}
		conn.Close()
	})

	t.Run("SocketLinkRefused", func(t *testing.T) {
		conn, err := areaengine.DialBeneath(root, "socket-link")
		if err == nil {
			conn.Close()
			t.Fatal("DialBeneath(socket-link) error = nil; want a refusal")
		}
	})

	t.Run("ChdirRefusesALinkedDirectory", func(t *testing.T) {
		before, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chdir(before); err != nil {
				t.Errorf("restore the working directory: %v", err)
			}
		})
		err = areaengine.ChdirBeneath(root, "dir-link")
		if err == nil {
			t.Fatal("ChdirBeneath(dir-link) error = nil; want a refusal")
		}
		after, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		if after != before {
			t.Errorf("working directory = %q after the refused ChdirBeneath; want %q", after, before)
		}
	})

	t.Run("ChdirEntersARealDirectory", func(t *testing.T) {
		before, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chdir(before); err != nil {
				t.Errorf("restore the working directory: %v", err)
			}
		})
		if err := areaengine.ChdirBeneath(root, "dir"); err != nil {
			t.Fatalf("ChdirBeneath(dir) error = %v; want nil", err)
		}
		want, err := filepath.EvalSymlinks(filepath.Join(root, "dir"))
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := os.Getwd(); got != want {
			t.Errorf("working directory = %q; want %q", got, want)
		}
	})
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}
