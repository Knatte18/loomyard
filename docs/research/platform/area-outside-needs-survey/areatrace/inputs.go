// inputs.go reads the three inputs of a raw directory: the step list, the named-path list and the trace file list.

package areatrace

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// stepBeforeFirst names the step of a trace line that precedes every listed step.
const stepBeforeFirst = "before-first-step"

// step is one listed step of the study with the time it starts.
type step struct {
	name  string
	start float64
}

// stepList holds the steps in time order.
type stepList []step

// nameAt returns the name of the last step that starts at or before t.
func (s stepList) nameAt(t float64) string {
	after := sort.Search(len(s), func(i int) bool { return s[i].start > t })
	if after == 0 {
		return stepBeforeFirst
	}
	return s[after-1].name
}

// readTSVLines returns the non-empty lines of a file, each split at its tabs.
func readTSVLines(filePath string) ([][]string, error) {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", filePath, err)
	}
	var rows [][]string
	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line != "" {
			rows = append(rows, strings.Split(line, "\t"))
		}
	}
	return rows, nil
}

// readSteps reads steps.tsv: name, start, end, outcome and note, tab separated, start as Unix seconds.
func readSteps(filePath string) (stepList, error) {
	rows, err := readTSVLines(filePath)
	if err != nil {
		return nil, err
	}
	steps := make(stepList, 0, len(rows))
	for _, row := range rows {
		if len(row) < 2 {
			return nil, fmt.Errorf("%s: step line %q needs a name and a start time", filePath, strings.Join(row, "\t"))
		}
		start, err := strconv.ParseFloat(row[1], 64)
		if err != nil {
			return nil, fmt.Errorf("%s: step %q has no numeric start time: %w", filePath, row[0], err)
		}
		steps = append(steps, step{name: row[0], start: start})
	}
	return steps, nil
}

// readNamedPaths reads paths.tsv: NAME and an absolute path, tab separated.
func readNamedPaths(filePath string) (namedPaths, error) {
	rows, err := readTSVLines(filePath)
	if err != nil {
		return namedPaths{}, err
	}
	var named namedPaths
	for _, row := range rows {
		if len(row) < 2 {
			return namedPaths{}, fmt.Errorf("%s: path line %q needs a name and a path", filePath, strings.Join(row, "\t"))
		}
		named.entries = append(named.entries, namedPath{name: row[0], dir: path.Clean(row[1])})
	}
	sort.SliceStable(named.entries, func(i, j int) bool {
		return len(named.entries[i].dir) > len(named.entries[j].dir)
	})
	return named, nil
}

// listTraceFiles returns every regular file of dir as a trace file, named <prefix>.<tid>, in name order.
func listTraceFiles(dir string) ([]traceFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list trace directory: %w", err)
	}
	var files []traceFile
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		thread, err := parseThreadKey(entry.Name())
		if err != nil {
			return nil, err
		}
		files = append(files, traceFile{path: filepath.Join(dir, entry.Name()), thread: thread})
	}
	return files, nil
}
