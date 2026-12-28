// recordjson.go declares the writer and reader of indented-JSON record files.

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

// readRecordJSON decodes the JSON file at path as a T and reports whether the file was present.
func readRecordJSON[T any](path string) (record T, found bool, err error) {
	var none T
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return none, false, nil
	}
	if err != nil {
		return none, false, fmt.Errorf("sheddriver: read record %q: %w", path, err)
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return none, false, fmt.Errorf("sheddriver: parse record %q: %w", path, err)
	}
	return record, true, nil
}
