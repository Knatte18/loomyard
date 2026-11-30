// binary.go resolves the path of the running lym binary for a command that another process runs later,
// and the path of the farm server binary installed beside it.

package selfexec

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// FarmBinaryName is the file name of the farm server program, without a platform's executable suffix.
const FarmBinaryName = "lymfarm"

// FarmBinary returns the path of the farm server binary installed beside the running lym binary.
// It does not check that the file exists.
// Under go test it returns ErrTestBinary.
func FarmBinary() (string, error) {
	return ResolveFarmBinary(os.Executable)
}

// ResolveFarmBinary returns the farm server binary's path beside the lym binary that executable resolves.
// On Windows the file name ends in `.exe`.
// It does not check that the file exists.
// It returns ErrTestBinary when executable names the running test binary, and a resolve error as it is.
func ResolveFarmBinary(executable func() (string, error)) (string, error) {
	lym, err := ResolveLymBinary(executable)
	if err != nil {
		return "", err
	}
	name := FarmBinaryName
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(lym), name), nil
}

// ErrTestBinary refuses a resolved path that names the running test binary.
var ErrTestBinary = errors.New("selfexec: the binary is the running go test binary, which no pinned or spawned lym command may run")

// LymBinary returns the path of the running lym binary.
// It serves a command that a pane, a tmux job, a binding or a detached process runs later.
// Under go test it returns ErrTestBinary, since the running binary is then a test binary.
// A test binary handed a lym verb runs its whole suite.
// Each tmux session or process that suite starts may run the same command again, without end.
func LymBinary() (string, error) {
	return ResolveLymBinary(os.Executable)
}

// ResolveLymBinary returns the path executable resolves.
// It refuses the path with ErrTestBinary when it names the running test binary.
// Under go test, a path equal to the test binary's own is refused.
// So is every path when the test binary's own path does not resolve.
// A resolve error is returned as it is.
// It lets a caller with an injectable path lookup keep the refusal, while a test's stand-in path passes.
func ResolveLymBinary(executable func() (string, error)) (string, error) {
	path, err := executable()
	if err != nil || !testing.Testing() {
		return path, err
	}
	self, err := os.Executable()
	if err != nil || path == self {
		return "", ErrTestBinary
	}
	return path, nil
}
