//go:build !windows

// probe_test.go covers the write and read probes of a check start, run outside tenter by the zero Confinement,
// and the error of a check start its time limit ends.

package tenting_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestConfinement_CheckProbesWrites pins which paths a check reports writable, and that the probe changes none of them.
// A directory counts when a file can be made in it, a regular file when it opens for appending,
// and a missing path when a file can be made in its nearest existing directory.
// A link counts as its target, and also when it lies in a writable directory.
// A path the user owns counts when a mode change would open it.
// A directory also counts when a file beneath it opens, as it is or after a mode change.
func TestConfinement_CheckProbesWrites(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root writes every path the probe reads as read-only, so the probe needs a non-root user")
	}
	base := t.TempDir()
	openDir := filepath.Join(base, "open")
	closedDir := filepath.Join(base, "closed")
	for _, dir := range []string{openDir, closedDir} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatalf("create %s: %v", dir, err)
		}
	}
	openFile := filepath.Join(openDir, "settings.json")
	closedFile := filepath.Join(closedDir, "config")
	for _, file := range []string{openFile, closedFile} {
		if err := os.WriteFile(file, []byte("kept"), 0o644); err != nil {
			t.Fatalf("write %s: %v", file, err)
		}
	}
	permkit.Chmod(t, closedFile, 0o444)
	permkit.Chmod(t, closedDir, 0o555)
	unsearchableDir := filepath.Join(base, "unsearchable")
	if err := os.Mkdir(unsearchableDir, 0o755); err != nil {
		t.Fatalf("create %s: %v", unsearchableDir, err)
	}
	permkit.Chmod(t, unsearchableDir, 0o400)
	missingUnderOpen := filepath.Join(openDir, "config.worktree")
	missingUnderClosed := filepath.Join(closedDir, "gate", "prebuilt")
	// The user owns neither of these, so no mode change opens them.
	foreignDir, foreignFile := "/etc", "/etc/hosts"
	linkToOpen := filepath.Join(openDir, "link-open")
	linkToForeign := filepath.Join(openDir, "link-foreign")
	linkDir := filepath.Join(openDir, "link-dir")
	for link, target := range map[string]string{linkToOpen: "absent", linkToForeign: "/etc/tenter-probe-absent", linkDir: foreignDir} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatalf("link %s: %v", link, err)
		}
	}
	// Only the link in the writable openDir opens this path: the user writes nothing at its target.
	underLinkDir := filepath.Join(linkDir, "hosts")
	guarded := []string{closedDir, openFile, closedFile, missingUnderClosed, openDir, missingUnderOpen, foreignDir, foreignFile, linkToOpen, linkToForeign, underLinkDir, unsearchableDir}
	want := []string{closedDir, openFile, closedFile, missingUnderClosed, openDir, missingUnderOpen, linkToOpen, linkToForeign, underLinkDir, unsearchableDir}
	// A relative path starts at the check's directory.
	guarded = append(guarded, "open/settings.json")
	want = append(want, "open/settings.json")
	keptFiles := []string{openFile, closedFile}
	keptModes := map[string]os.FileMode{closedFile: 0o444, closedDir: 0o555, unsearchableDir: 0o400}
	if runtime.GOOS == "linux" {
		// The probe's file cannot be made in a deep directory:
		// its path leaves too little room under Linux's PATH_MAX for the file's name.
		// A mode change cannot help, so only the shorter-named file beneath it opens it.
		// It hangs off base resolved, so no link on the way opens it instead.
		resolved, err := filepath.EvalSymlinks(base)
		if err != nil {
			t.Fatalf("resolve %s: %v", base, err)
		}
		makeDeepDir := func(letter string) (string, string) {
			dir := resolved
			for len(dir) < 4060 {
				dir = filepath.Join(dir, strings.Repeat(letter, min(200, 4070-len(dir)-1)))
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("create %s: %v", dir, err)
			}
			file := filepath.Join(dir, "a")
			if err := os.WriteFile(file, []byte("kept"), 0o644); err != nil {
				t.Fatalf("write %s: %v", file, err)
			}
			return dir, file
		}
		deepDir, deepFile := makeDeepDir("d")
		// The file beneath this one opens only after a mode change.
		deepReadOnlyDir, deepReadOnlyFile := makeDeepDir("e")
		permkit.Chmod(t, deepReadOnlyFile, 0o444)
		guarded = append(guarded, deepDir, deepReadOnlyDir)
		want = append(want, deepDir, deepReadOnlyDir)
		keptFiles = append(keptFiles, deepFile, deepReadOnlyFile)
		keptModes[deepReadOnlyFile] = 0o444

		// This link lies in /proc, which takes no new file and no mode change, so only its target opens it.
		handle, err := os.Open(openDir)
		if err != nil {
			t.Fatalf("open %s: %v", openDir, err)
		}
		t.Cleanup(func() { _ = handle.Close() })
		linkInProc := fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), handle.Fd())
		guarded = append(guarded, linkInProc)
		want = append(want, linkInProc)
	}

	got, err := tenting.Confinement{}.Check(base, guarded, nil)
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}

	if !slices.Equal(got.Writable, want) {
		t.Errorf("Check().Writable = %q; want %q", got.Writable, want)
	}
	for dir, want := range map[string][]string{
		openDir:   {"link-dir", "link-foreign", "link-open", "settings.json"},
		closedDir: {"config"},
	} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		if !slices.Equal(names, want) {
			t.Errorf("%s holds %q after the probe; want %q", dir, names, want)
		}
	}
	for path, want := range keptModes {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("Stat(%s) after the probe = %v, %v; want mode %v kept", path, info, err, want)
		}
	}
	for _, file := range keptFiles {
		if data, err := os.ReadFile(file); err != nil || string(data) != "kept" {
			t.Errorf("%s = %q, %v after the probe; want %q", file, data, err, "kept")
		}
	}
}

// TestConfinement_CheckProbesReads pins which paths a check reports readable, beside the writable ones of the same start.
// A directory counts when it can be listed and a file when it opens for reading, and a missing path never counts.
// Each file and directory beneath a directory probed for reading is probed too.
// A link to a directory is probed beneath at its target, each path named under the link.
func TestConfinement_CheckProbesReads(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root reads every path the probe reads as unreadable, so the probe needs a non-root user")
	}
	base := t.TempDir()
	openDir := filepath.Join(base, "open")
	closedDir := filepath.Join(base, "closed")
	for _, dir := range []string{openDir, closedDir} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatalf("create %s: %v", dir, err)
		}
	}
	openFile := filepath.Join(openDir, "token")
	sealedFile := filepath.Join(openDir, "sealed")
	for _, file := range []string{openFile, sealedFile} {
		if err := os.WriteFile(file, []byte("kept"), 0o600); err != nil {
			t.Fatalf("write %s: %v", file, err)
		}
	}
	permkit.Chmod(t, sealedFile, 0o000)
	permkit.Chmod(t, closedDir, 0o000)
	missing := filepath.Join(base, "absent")
	linkToOpen := filepath.Join(base, "link-open")
	if err := os.Symlink(openDir, linkToOpen); err != nil {
		t.Fatalf("link %s: %v", linkToOpen, err)
	}

	got, err := tenting.Confinement{}.Check(base, []string{openDir}, []string{openDir, closedDir, missing, linkToOpen})
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}

	if want := []string{openDir, openFile, linkToOpen, filepath.Join(linkToOpen, "token")}; !slices.Equal(got.Readable, want) {
		t.Errorf("Check().Readable = %q; want %q", got.Readable, want)
	}
	if want := []string{openDir}; !slices.Equal(got.Writable, want) {
		t.Errorf("Check().Writable = %q; want %q", got.Writable, want)
	}
}

// TestConfinement_CheckLineEndedByItsLimit pins the error of a check start its time limit kills.
// It says the check timed out and names the limit, and it is neither a refusal nor a start that could not run.
func TestConfinement_CheckLineEndedByItsLimit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	confinement := tenting.WithCheckLimit(tenting.Confinement{}, 200*time.Millisecond)

	_, err := confinement.CheckLine(t.TempDir(), "exec sleep 60")

	if !errors.Is(err, tenting.ErrCheckTimedOut) || errors.Is(err, tenting.ErrRefused) {
		t.Fatalf("CheckLine(exec sleep 60) error = %v; want one matching ErrCheckTimedOut and not ErrRefused", err)
	}
	if want := "limit of 200ms"; !strings.Contains(err.Error(), want) {
		t.Errorf("CheckLine(exec sleep 60) error = %q; want it to name %q", err, want)
	}
}
