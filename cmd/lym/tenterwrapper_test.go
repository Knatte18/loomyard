// tenterwrapper_test.go checks that lym's package initialisers leave nothing a program the process executes inherits.
// tenter's start executes the confined program from a process of the lym binary.

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// wrapperStateEnv, set in a child copy of this test binary, makes TestMain report the child's wrapperState and exit.
const wrapperStateEnv = "LYM_TEST_WRAPPER_STATE"

// closeOnExecFlag is Linux's O_CLOEXEC, as the octal flags field of /proc/<pid>/fdinfo shows it.
const closeOnExecFlag = 0o2000000

// wrapperState is what a process holds that reaches a program it executes:
// its environment, and each open file descriptor above standard error that an exec leaves open.
type wrapperState struct {
	// Env is the process's environment, as NAME=value entries.
	Env []string `json:"env"`
	// Inherited maps each descriptor an exec leaves open, by number, to the file it names.
	Inherited map[int]string `json:"inherited"`
}

// readWrapperState reads this process's wrapperState from Linux's /proc.
func readWrapperState() (wrapperState, error) {
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return wrapperState{}, err
	}
	state := wrapperState{Env: os.Environ(), Inherited: map[int]string{}}
	for _, entry := range entries {
		fd, err := strconv.Atoi(entry.Name())
		if err != nil || fd <= 2 {
			continue
		}
		info, err := os.ReadFile(filepath.Join("/proc/self/fdinfo", entry.Name()))
		// The descriptor ReadDir read the directory through is closed by now.
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return wrapperState{}, err
		}
		flags, err := fdinfoFlags(string(info))
		if err != nil {
			return wrapperState{}, fmt.Errorf("descriptor %d: %w", fd, err)
		}
		if flags&closeOnExecFlag != 0 {
			continue
		}
		target, err := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
		if err != nil {
			target = err.Error()
		}
		state.Inherited[fd] = target
	}
	return state, nil
}

// fdinfoFlags answers the flags field of info, the content of a /proc/<pid>/fdinfo file.
func fdinfoFlags(info string) (int64, error) {
	for line := range strings.Lines(info) {
		if value, found := strings.CutPrefix(line, "flags:"); found {
			return strconv.ParseInt(strings.TrimSpace(value), 8, 64)
		}
	}
	return 0, errors.New("the fdinfo holds no flags field")
}

// reportWrapperState writes this process's wrapperState to stdout as JSON, and answers the exit status.
// A failed read or write is printed to stderr and answers 1.
func reportWrapperState(stdout, stderr io.Writer) int {
	state, err := readWrapperState()
	if err == nil {
		err = json.NewEncoder(stdout).Encode(state)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// TestTenterWrapper_LymPassesNoFileOrVariableToTheProgram pins that lym's initialisers set no environment variable.
// They also open no file that stays open across an exec.
// `lym tenter run` runs them in each process of the binary before tenter's start executes the confined program.
// Either would reach that program.
// A child copy of this test binary, which links every package lym links, reports its state from TestMain's first line.
// It starts with LYM_LOG_FILE set, so the logger's initialiser opens its file.
// A descriptor this process itself leaves open across an exec reaches every child, and is left out.
func TestTenterWrapper_LymPassesNoFileOrVariableToTheProgram(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the state is read from Linux's /proc")
	}
	passedOn, err := readWrapperState()
	if err != nil {
		t.Fatalf("read this process's state: %v", err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("find this test binary: %v", err)
	}
	dir := t.TempDir()
	env := []string{
		"HOME=" + dir,
		"LYM_LOG_FILE=" + filepath.Join(dir, "lym.log"),
		"LYM_LOG_LEVEL=debug",
		"PATH=" + os.Getenv("PATH"),
		wrapperStateEnv + "=1",
	}
	child := execkit.Command(self)
	child.Env = env
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	if err := child.Run(); err != nil {
		t.Fatalf("run a copy of %s with %s set: %v; stderr: %s", self, wrapperStateEnv, err, stderr.String())
	}
	var got wrapperState
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("read the copy's state %q: %v", stdout.String(), err)
	}
	if gotEnv, wantEnv := slices.Sorted(slices.Values(got.Env)), slices.Sorted(slices.Values(env)); !slices.Equal(gotEnv, wantEnv) {
		t.Errorf("the copy's environment = %q; want the one it started with, %q", gotEnv, wantEnv)
	}
	for fd, target := range got.Inherited {
		if _, passed := passedOn.Inherited[fd]; !passed {
			t.Errorf("the copy holds descriptor %d on %s open across an exec; want none opened by lym's initialisers", fd, target)
		}
	}
}
