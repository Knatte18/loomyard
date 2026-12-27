// binary.go resolves the path of the running lym binary for a command that another process runs later.
// It also puts that binary first on the PATH of a shell command.

package selfexec

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/logger"
)

// ErrTestBinary reports the refusal of a resolved path that names the running test binary.
var ErrTestBinary = errors.New("selfexec: the binary is the running go test binary, which no pinned or spawned lym command may run")

// LymBinary returns the path of the running lym binary.
// The path serves a command that another process runs later.
// Under go test it returns ErrTestBinary, since the running binary is then a test binary.
// A test binary handed a lym verb runs its whole suite.
// Each session or process that suite starts may run the same command again, without end.
func LymBinary() (string, error) {
	return ResolveLymBinary(os.Executable)
}

// ResolveLymBinary returns the path executable resolves.
// Under go test it refuses with ErrTestBinary a path equal to the test binary's own,
// and every path when the test binary's own path does not resolve.
// Any other path, such as a test's stand-in, passes.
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

// EnvWithLymFirst returns environ with the directory of the binary that lymBinary resolves first on its PATH,
// so a shell command that names a bare `lym` runs that binary.
// An environ with no PATH, or an empty one, comes back as it was, and so does every environ when no binary resolves.
func EnvWithLymFirst(environ []string, lymBinary func() (string, error)) []string {
	binary, err := ResolveLymBinary(lymBinary)
	if err != nil {
		if !errors.Is(err, ErrTestBinary) {
			logger.Warn("selfexec: could not resolve this binary; a command's bare lym runs the one on PATH", "err", err)
		}
		return environ
	}
	dir := filepath.Dir(binary)
	separator := string(os.PathListSeparator)
	result := slices.Clone(environ)
	for i, entry := range result {
		name, value, _ := strings.Cut(entry, "=")
		if !isPathVariable(name) || value == "" {
			continue
		}
		if first, _, _ := strings.Cut(value, separator); first != dir {
			result[i] = name + "=" + dir + separator + value
		}
	}
	return result
}

// isPathVariable reports whether name is the environment variable that holds the command search path.
func isPathVariable(name string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(name, "PATH")
	}
	return name == "PATH"
}
