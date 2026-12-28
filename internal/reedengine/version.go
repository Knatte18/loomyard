// version.go defines the minimum version of psmux, the Windows tmux port, its pure `-V` parser, and the comparator.

package reedengine

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// minTmuxVersionWindows is the oldest psmux reed runs on.
var minTmuxVersionWindows = [3]int{3, 3, 3}

// tmuxVersionLinePatternWindows extracts major.minor.patch from psmux's -V output.
var tmuxVersionLinePatternWindows = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// parseTmuxVersionWindows parses psmux's -V output into [major, minor, patch].
func parseTmuxVersionWindows(out string) ([3]int, error) {
	trimmed := strings.TrimSpace(out)
	m := tmuxVersionLinePatternWindows.FindStringSubmatch(trimmed)
	if m == nil {
		return [3]int{}, fmt.Errorf("parse tmux version: unrecognized output %q", trimmed)
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return [3]int{}, fmt.Errorf("parse tmux version: %w", err)
	}
	minor, err := strconv.Atoi(m[2])
	if err != nil {
		return [3]int{}, fmt.Errorf("parse tmux version: %w", err)
	}
	patch, err := strconv.Atoi(m[3])
	if err != nil {
		return [3]int{}, fmt.Errorf("parse tmux version: %w", err)
	}
	return [3]int{major, minor, patch}, nil
}

// versionAtLeast reports whether got >= min under lexicographic comparison.
func versionAtLeast(got, min [3]int) bool {
	for i := range got {
		if got[i] != min[i] {
			return got[i] > min[i]
		}
	}
	return true
}
