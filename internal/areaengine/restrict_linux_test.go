//go:build linux && (amd64 || arm64)

// restrict_linux_test.go covers the restriction sequence in a child process, which it leaves restricted.

package areaengine_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeInheritedChild names the child body that restricts itself and writes through the descriptor it inherited.
const writeInheritedChild = "write-inherited"

// inheritedFD is the descriptor the child inherits, the first above standard error.
const inheritedFD = 3

// narrowChild names the child body that restricts itself to a hub, narrows to one worktree and reads in two.
const narrowChild = "narrow"

// The variables that tell the narrowing child its hub root and its own and sibling worktrees.
const (
	narrowHubEnv     = "AREAENGINE_NARROW_HUB"
	narrowOwnEnv     = "AREAENGINE_NARROW_OWN"
	narrowSiblingEnv = "AREAENGINE_NARROW_SIBLING"
)

// narrowedFileName is the file each worktree of the narrowing child holds.
const narrowedFileName = "f"

func init() {
	childBodies[writeInheritedChild] = writeThroughInheritedDescriptor
	childBodies[narrowChild] = readAfterNarrowing
}

// readAfterNarrowing restricts the process to a domain granting the whole hub and narrows it to its own worktree.
// It then reads the file of its own worktree and of the sibling.
// It prints, for each read, `ok` or the name of the errno the read got.
func readAfterNarrowing() int {
	hub := os.Getenv(narrowHubEnv)
	// An area grants read of /proc, which Narrow lists its open descriptors through.
	hubRules := []areaengine.Rule{
		{Path: hub, Access: areaengine.HandledAccess &^ areaengine.AccessResolveUnix, Source: areaengine.SourceDerived, Dir: true},
		{
			Path: areaengine.HostProcRoot, Access: unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR,
			Source: areaengine.SourceDerived, Dir: true,
		},
	}
	rules, err := areaengine.SessionRuleset(hubRules, areaengine.SessionPlaces{HubRoot: hub, Worktree: os.Getenv(narrowOwnEnv)})
	if err == nil {
		err = areaengine.Restrict(hubRules)
	}
	if err == nil {
		err = areaengine.Narrow(rules)
	}
	if err != nil {
		fmt.Println(err)
		return 1
	}
	for _, worktree := range []string{os.Getenv(narrowOwnEnv), os.Getenv(narrowSiblingEnv)} {
		_, err := os.ReadFile(filepath.Join(worktree, narrowedFileName))
		var errno syscall.Errno
		switch {
		case err == nil:
			fmt.Println("ok")
		case errors.As(err, &errno):
			fmt.Println(unix.ErrnoName(errno))
		default:
			fmt.Println(err)
		}
	}
	return 0
}

// narrowKeepsOnlyTheSessionsFolders runs the narrowing child and checks the reads it reports.
func narrowKeepsOnlyTheSessionsFolders(t *testing.T) {
	hub := t.TempDir()
	own, sibling := filepath.Join(hub, "own"), filepath.Join(hub, "sibling")
	for _, worktree := range []string{own, sibling} {
		if err := os.Mkdir(worktree, 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(worktree, narrowedFileName), "held")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self)
	child.Env = append(os.Environ(), childEnv+"="+narrowChild, narrowHubEnv+"="+hub, narrowOwnEnv+"="+own, narrowSiblingEnv+"="+sibling)
	output, err := child.Output()
	if err != nil {
		t.Fatalf("the child: %v: %s", err, output)
	}
	if got := strings.Fields(string(output)); len(got) != 2 || got[0] != "ok" || got[1] != "EACCES" {
		t.Errorf("the reads of the own and the sibling worktree after Narrow answered %q; want [ok EACCES]", got)
	}
}

// writeThroughInheritedDescriptor restricts the process with no rule granted and writes through inheritedFD.
// It prints `ok` or the name of the errno the write got.
func writeThroughInheritedDescriptor() int {
	if err := areaengine.Restrict(nil); err != nil {
		fmt.Println(err)
		return 1
	}
	_, err := unix.Write(inheritedFD, []byte("written inside the area"))
	var errno syscall.Errno
	switch {
	case err == nil:
		fmt.Println("ok")
	case errors.As(err, &errno):
		fmt.Println(unix.ErrnoName(errno))
	default:
		fmt.Println(err)
	}
	return 0
}

// TestRestriction covers a child process restricted to an area's domain:
// a descriptor it inherited is closed, and a narrowed session reads only its own folders.
func TestRestriction(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if abi, err := areaengine.LandlockABI(); areaengine.CheckKernel(abi, err) != nil {
		t.Skipf("the restriction needs Landlock ABI 9, and this kernel answers ABI %d (%v)", abi, err)
	}
	t.Run("RestrictLeavesNoInheritedDescriptorWritable", func(t *testing.T) {
		t.Parallel()
		restrictLeavesNoInheritedDescriptorWritable(t)
	})
	t.Run("NarrowKeepsOnlyTheSessionsFolders", func(t *testing.T) {
		t.Parallel()
		narrowKeepsOnlyTheSessionsFolders(t)
	})
}

// restrictLeavesNoInheritedDescriptorWritable runs the child that writes through its inherited descriptor.
func restrictLeavesNoInheritedDescriptorWritable(t *testing.T) {
	held, err := os.OpenFile(filepath.Join(t.TempDir(), "held"), os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self)
	child.Env = append(os.Environ(), childEnv+"="+writeInheritedChild)
	// The descriptor is opened before the restriction and handed on without close-on-exec, as a starting shell's would be.
	child.ExtraFiles = []*os.File{held}
	output, err := child.Output()
	if err != nil {
		t.Fatalf("the child: %v: %s", err, output)
	}
	if got := strings.TrimSpace(string(output)); got != "EBADF" {
		t.Errorf("a write through the inherited descriptor after Restrict answered %q; want EBADF", got)
	}
}
