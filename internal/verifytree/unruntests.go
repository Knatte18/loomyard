// unruntests.go keeps the record of the changed tests that a passing verify call left unrun and no later one ran.

package verifytree

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
)

// unrunTestsName is the record's file in the verify directory.
const unrunTestsName = "unrun-tests.txt"

// RecordUnrunTests records in the verify directory dir what the log at logPath of a passing verify call names as unrun.
// Those are the lines naming the tests the change adds or edits that the call did not run, one tier and package each.
// Each call replaces the record, so it speaks for this pass alone.
// A log that names none removes it, and so does an empty logPath, a pass that ran no command.
func RecordUnrunTests(dir, logPath string) error {
	var lines []string
	if logPath != "" {
		log, err := os.ReadFile(logPath)
		if err != nil {
			return fmt.Errorf("verifytree: read the verify log for its unrun tests: %w", err)
		}
		lines = gateslot.UnrunTestLines(string(log))
	}
	return writeUnrunTests(dir, lines)
}

// DropRunTests takes the tests that the log at logPath of a passing verify call shows as passed off the record in dir.
// It adds no test to the record, and an empty logPath or a missing record changes nothing.
// worktreeRoot is the worktree the record's package directories are relative to.
func DropRunTests(worktreeRoot, dir, logPath string) error {
	record, err := ReadUnrunTests(dir)
	if err != nil || record == "" || logPath == "" {
		return err
	}
	log, err := os.ReadFile(logPath)
	if err != nil {
		return fmt.Errorf("verifytree: read the verify log for the tests it ran: %w", err)
	}
	return writeUnrunTests(dir, gateslot.WithoutPassedTests(strings.Split(record, "\n"), string(log), importPathIn(worktreeRoot)))
}

// importPathIn returns a reader of the Go import path of the package in a directory of the worktree at worktreeRoot.
// The directory is slash-separated and relative to the worktree, and one in no module has the path "".
func importPathIn(worktreeRoot string) func(dir string) string {
	return func(dir string) string {
		for module := dir; ; module = path.Dir(module) {
			if name := impactset.ModulePath(filepath.Join(worktreeRoot, filepath.FromSlash(module))); name != "" {
				within := dir
				if module != "." {
					within = strings.TrimPrefix(dir, module)
				}
				return path.Join(name, within)
			}
			if module == "." {
				return ""
			}
		}
	}
}

// writeUnrunTests makes lines the record in the verify directory dir, and removes the record when there are none.
func writeUnrunTests(dir string, lines []string) error {
	path := filepath.Join(dir, unrunTestsName)
	if len(lines) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("verifytree: remove the unrun-tests record: %w", err)
		}
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("verifytree: create verify directory: %w", err)
	}
	if err := fsx.AtomicWriteInExistingDir(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		return fmt.Errorf("verifytree: write the unrun-tests record: %w", err)
	}
	return nil
}

// ReadUnrunTests returns the unrun-tests record in the verify directory dir, its lines joined by newlines.
// It returns "" when there is no record.
func ReadUnrunTests(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, unrunTestsName))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("verifytree: read the unrun-tests record: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}
