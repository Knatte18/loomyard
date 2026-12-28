// Package fsizekit runs one operation of a test in a child of the test binary under a small file size limit,
// so a write that grows a file past the limit fails part-way, as a full disk fails it.
//
// The limit is the process's RLIMIT_FSIZE, which binds every write of the process.
// A test binary whose result go test may cache also appends to an action log, which a write past the limit fails.
// So only a child of the binary, which keeps no such log, takes the limit.
// A test file registers its operations with Register from init, and its test runs one with RunUnderLimit.
// The package's TestMain hands the process to ServeChild before anything else.
// A test that must see more of the child starts the test binary itself, with ChildEnviron's variables added.
// A write past the limit returns EFBIG instead of ending the process.
// Only Linux sets the limit.
// The kit starts no process but that child, whose command it takes from execkit.
package fsizekit

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/execkit"
)

// The environment variables that start the test binary as a child running one operation.
const (
	operationEnv  = "FSIZEKIT_OPERATION"
	limitBytesEnv = "FSIZEKIT_LIMIT_BYTES"
	dirEnv        = "FSIZEKIT_DIR"
)

// operations holds every operation registered in this test binary, by name.
var operations = map[string]func(dir string) error{}

// Register makes operation runnable in a child under name.
// Call it from a test file's init, so the child, which runs no test, holds the operation too.
func Register(name string, operation func(dir string) error) {
	if _, taken := operations[name]; taken {
		panic("fsizekit: operation " + name + " registered twice")
	}
	operations[name] = operation
}

// RunUnderLimit runs the operation registered as name on dir in a child of the test binary.
// The child runs under a file size limit of limitBytes, which binds no write of the test process.
// It returns the text of the error the operation returned, empty for nil.
func RunUnderLimit(tb testing.TB, name string, limitBytes uint64, dir string) string {
	tb.Helper()
	cmd := execkit.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), ChildEnviron(name, limitBytes, dir)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		tb.Fatalf("fsizekit: child running %s under a %d-byte file size limit: %v\n%s", name, limitBytes, err, stderr.String())
	}
	return string(out)
}

// ChildEnviron returns the environment variables that start the test binary as a child running one operation.
// The child runs the operation registered as name on dir, under a file size limit of limitBytes.
func ChildEnviron(name string, limitBytes uint64, dir string) []string {
	return []string{
		operationEnv + "=" + name,
		limitBytesEnv + "=" + strconv.FormatUint(limitBytes, 10),
		dirEnv + "=" + dir,
	}
}

// ServeChild runs the operation the environment names when the process was started as a child.
// It reports whether it was, with the exit code the process ends with.
// A child that ran its operation exits 0, with the text of the error the operation returned on stdout;
// stdout stays empty when the operation returns nil.
func ServeChild() (code int, isChild bool) {
	name := os.Getenv(operationEnv)
	if name == "" {
		return 0, false
	}
	operation, found := operations[name]
	if !found {
		fmt.Fprintf(os.Stderr, "fsizekit: no operation is registered as %q\n", name)
		return 2, true
	}
	limitBytes, err := strconv.ParseUint(os.Getenv(limitBytesEnv), 10, 64)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fsizekit: %s names no byte count: %v\n", limitBytesEnv, err)
		return 2, true
	}
	if err := setFileSizeLimit(limitBytes); err != nil {
		fmt.Fprintf(os.Stderr, "fsizekit: set the file size limit to %d bytes: %v\n", limitBytes, err)
		return 2, true
	}
	if err := operation(os.Getenv(dirEnv)); err != nil {
		fmt.Print(err.Error())
	}
	return 0, true
}
