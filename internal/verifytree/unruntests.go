// unruntests.go keeps the record of the changed tests the latest passing verify call named as left unrun.

package verifytree

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// unrunTestsName is the record's file in the verify directory.
const unrunTestsName = "unrun-tests.txt"

// WriteUnrunTests records lines in the verify directory dir.
// The lines name the tests a passing verify call left unrun that the change adds or edits, one tier and package each.
// Each call replaces the record, and one with no lines removes it, so the record speaks for the latest pass alone.
func WriteUnrunTests(dir string, lines []string) error {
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
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		return fmt.Errorf("verifytree: write the unrun-tests record: %w", err)
	}
	return nil
}

// ReadUnrunTests returns the record WriteUnrunTests keeps in dir, its lines joined by newlines.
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
