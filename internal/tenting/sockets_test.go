//go:build !windows

// sockets_test.go covers the socket check of a start, run outside tenter through lym's probe verb.

package tenting_test

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestConfinement_CheckSockets pins what a socket check reports reached, and that it leaves no socket behind.
// The probe connects to the canary it made, in a directory it creates private, and to each socket listed and told.
// It binds in each directory it can write; a directory it cannot write, a missing one and a plain file are not reached.
// A directory whose path leaves no room for the bound socket's name makes the check an error, not a pass.
func TestConfinement_CheckSockets(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root binds in every directory the check reads as closed, so the check needs a non-root user")
	}
	lym := lymbin.Build(t)
	base := t.TempDir()
	canaryDir := filepath.Join(base, "c")
	listedDir := filepath.Join(base, "l")
	toldDir := filepath.Join(base, "t")
	closedDir := filepath.Join(base, "r")
	missingDir := filepath.Join(base, "m")
	for _, dir := range []string{listedDir, toldDir, closedDir} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatalf("create %s: %v", dir, err)
		}
	}
	listedSocket := filepath.Join(listedDir, "s")
	toldSocket := filepath.Join(toldDir, "s")
	for _, path := range []string{listedSocket, toldSocket} {
		listener, err := net.Listen("unix", path)
		if err != nil {
			t.Fatalf("listen on %s: %v", path, err)
		}
		t.Cleanup(func() { _ = listener.Close() })
	}
	plainFile := filepath.Join(listedDir, "f")
	if err := os.WriteFile(plainFile, nil, 0o644); err != nil {
		t.Fatalf("write %s: %v", plainFile, err)
	}
	permkit.Chmod(t, closedDir, 0o555)

	got, err := tenting.Confinement{}.CheckSockets(lym, base, tenting.SocketProbe{
		Canaries: []string{canaryDir},
		Listed:   []string{listedDir},
		Connect:  []string{toldSocket},
		Bind:     []string{listedDir, closedDir, missingDir},
	})
	if err != nil {
		t.Fatalf("CheckSockets() error = %v", err)
	}

	if want := []string{canaryDir, listedSocket, toldSocket, listedDir}; !slices.Equal(got, want) {
		t.Errorf("CheckSockets() = %q; want %q", got, want)
	}
	if info, err := os.Stat(canaryDir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("Stat(%s) = %v, %v; want a directory of mode 0700", canaryDir, info, err)
	}
	for dir, want := range map[string][]string{canaryDir: nil, listedDir: {"f", "s"}, closedDir: nil} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		if !slices.Equal(names, want) {
			t.Errorf("%s holds %q after the check; want %q", dir, names, want)
		}
	}

	overlongDir := filepath.Join(base, strings.Repeat("o", 110))
	if err := os.Mkdir(overlongDir, 0o755); err != nil {
		t.Fatalf("create %s: %v", overlongDir, err)
	}
	_, err = tenting.Confinement{}.CheckSockets(lym, base, tenting.SocketProbe{Bind: []string{overlongDir}})
	if !errors.Is(err, tenting.ErrRefused) || !strings.Contains(err.Error(), overlongDir) {
		t.Errorf("CheckSockets(bind in an over-long path) error = %v; want a refusal naming %s", err, overlongDir)
	}
}
