// profile.go reads a Go coverage profile into the compact block sets a verdict compares.

package testcover

import (
	"bufio"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
)

// BlockSet is a set of coverage blocks, each named by its index in its profile's block order, held ascending.
// Indices compare only between profiles of one coverage binary, which list the same blocks in the same order.
type BlockSet []int32

// Contains reports whether the set holds block.
func (s BlockSet) Contains(block int32) bool {
	_, found := slices.BinarySearch(s, block)
	return found
}

// Coverage is what one run's profile shows covered.
// It holds no block the run left uncovered, so a run's memory grows with what it covered, never with the profile.
type Coverage struct {
	// Module holds every covered block of the profile.
	Module BlockSet
	// Package holds the covered blocks in the files of the measured package itself, not in a package nested below it.
	Package BlockSet
}

// ReadCoverage reads a coverage profile and keeps only its covered blocks.
// importPath names the measured package, whose own covered blocks Coverage.Package holds.
// A line that is not a mode line and does not parse as a block is an error naming the line.
func ReadCoverage(r io.Reader, importPath string) (Coverage, error) {
	var coverage Coverage
	var index int32
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}
		file, count, err := parseProfileLine(line)
		if err != nil {
			return Coverage{}, fmt.Errorf("malformed profile line %q: %w", line, err)
		}
		if count != 0 {
			coverage.Module = append(coverage.Module, index)
			if path.Dir(file) == importPath {
				coverage.Package = append(coverage.Package, index)
			}
		}
		index++
	}
	if err := sc.Err(); err != nil {
		return Coverage{}, err
	}
	return coverage, nil
}

// parseProfileLine parses one `file:startLine.startCol,endLine.endCol statements count` line into its file and count.
func parseProfileLine(line string) (file string, count int, err error) {
	fields := strings.Fields(line)
	if len(fields) != 3 {
		return "", 0, fmt.Errorf("want a position, a statement count and a count, got %d fields", len(fields))
	}
	cut := strings.LastIndexByte(fields[0], ':')
	if cut < 0 {
		return "", 0, fmt.Errorf("position %q names no file", fields[0])
	}
	var startLine, startCol, endLine, endCol int
	if _, err := fmt.Sscanf(fields[0][cut+1:], "%d.%d,%d.%d", &startLine, &startCol, &endLine, &endCol); err != nil {
		return "", 0, fmt.Errorf("position %q: %w", fields[0], err)
	}
	if _, err := strconv.Atoi(fields[1]); err != nil {
		return "", 0, err
	}
	if count, err = strconv.Atoi(fields[2]); err != nil {
		return "", 0, err
	}
	return fields[0][:cut], count, nil
}
