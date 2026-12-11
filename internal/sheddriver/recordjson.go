// recordjson.go declares the indented-JSON writer and reader the tackler's attempt, envelope and marker records share.

package sheddriver

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/fsx"
)

// writeRecordJSON creates path's directory and writes v there as indented JSON, replacing any earlier file atomically.
// A failed or killed write leaves the earlier file, or none, never a partial one.
func writeRecordJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("sheddriver: encode record %q: %w", path, err)
	}
	if err := fsx.AtomicWriteBytes(path, append(data, '\n')); err != nil {
		return fmt.Errorf("sheddriver: write record %q: %w", path, err)
	}
	return nil
}

// readRecordJSON decodes the JSON file at path into v and reports whether the file was present.
func readRecordJSON(path string, v any) (found bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("sheddriver: read record %q: %w", path, err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return false, fmt.Errorf("sheddriver: parse record %q: %w", path, err)
	}
	return true, nil
}
