// notebook.go reads a notebook's JSON, reports whether its code cells hold outputs, and clears them.

package notebooklint

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Keys and values of the nbformat JSON this package reads and writes.
const (
	cellsKey          = "cells"
	cellTypeKey       = "cell_type"
	codeCellType      = "code"
	outputsKey        = "outputs"
	executionCountKey = "execution_count"
	nbformatKey       = "nbformat"
)

// minimumNbformat is the oldest nbformat major version whose cells sit at the top level of the notebook.
const minimumNbformat = 4

// nbformatIndent is the indent nbformat writes a notebook with, so a stripped notebook diffs only where it changed.
const nbformatIndent = " "

// parseNotebook decodes content as one notebook's top-level JSON object, keeping each number's text.
// Only whitespace may follow the object.
func parseNotebook(content []byte) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	var notebook map[string]any
	if err := decoder.Decode(&notebook); err != nil {
		return nil, fmt.Errorf("not a notebook's JSON: %w", err)
	}
	end := decoder.InputOffset()
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		line := 1 + bytes.Count(content[:end], []byte("\n"))
		return nil, fmt.Errorf("not a notebook's JSON: other text follows the notebook, which ends on line %d", line)
	}
	// An nbformat 3 notebook keeps its cells under worksheets, which this package does not read.
	if version, ok := notebook[nbformatKey].(json.Number); ok {
		if major, err := version.Int64(); err == nil && major < minimumNbformat {
			return nil, fmt.Errorf("nbformat %d notebook; upgrade it to nbformat %d before committing it", major, minimumNbformat)
		}
	}
	return notebook, nil
}

// codeCells returns the code cells of notebook, in order.
func codeCells(notebook map[string]any) []map[string]any {
	cells, _ := notebook[cellsKey].([]any)
	var code []map[string]any
	for _, cell := range cells {
		if fields, ok := cell.(map[string]any); ok && fields[cellTypeKey] == codeCellType {
			code = append(code, fields)
		}
	}
	return code
}

// cellHoldsOutputs reports whether a code cell holds an output or an execution count.
func cellHoldsOutputs(cell map[string]any) bool {
	outputs, _ := cell[outputsKey].([]any)
	return len(outputs) > 0 || cell[executionCountKey] != nil
}

// holdsOutputs reports whether any code cell of the notebook content holds an output or an execution count.
func holdsOutputs(content []byte) (bool, error) {
	notebook, err := parseNotebook(content)
	if err != nil {
		return false, err
	}
	for _, cell := range codeCells(notebook) {
		if cellHoldsOutputs(cell) {
			return true, nil
		}
	}
	return false, nil
}

// stripOutputs returns the notebook content with every code cell's outputs emptied and its execution count null.
// It reports whether anything was cleared;
// a notebook that held nothing comes back as content itself, byte for byte.
func stripOutputs(content []byte) ([]byte, bool, error) {
	notebook, err := parseNotebook(content)
	if err != nil {
		return nil, false, err
	}
	stripped := false
	for _, cell := range codeCells(notebook) {
		if cellHoldsOutputs(cell) {
			cell[outputsKey] = []any{}
			cell[executionCountKey] = nil
			stripped = true
		}
	}
	if !stripped {
		return content, false, nil
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", nbformatIndent)
	if err := encoder.Encode(notebook); err != nil {
		return nil, false, fmt.Errorf("write the stripped notebook: %w", err)
	}
	return out.Bytes(), true, nil
}
