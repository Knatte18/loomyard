// toolfloors.go checks the version lines of the farm machine's git and tmux against the floors the server was handed.

package farmserve

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	gitVersionLine  = regexp.MustCompile(`^git version (\d+(?:\.\d+)*)`)
	tmuxVersionLine = regexp.MustCompile(`^tmux (\d+\.\d+)[a-z]?$`)
)

// ToolFloors are the oldest git and tmux a farm takes runs on, each a dotted version number.
// An empty floor refuses no version of its tool.
type ToolFloors struct {
	Git  string
	Tmux string
}

// checkGit returns why the line `git --version` printed fails the git floor.
// It returns nil for a version at or above the floor, and for a line that does not parse.
func (f ToolFloors) checkGit(line string) error {
	return checkToolFloor(gitPackage, gitVersionLine, f.Git, line)
}

// checkTmux returns why the line `tmux -V` printed fails the tmux floor.
// It returns nil for a version at or above the floor, and for a line that does not parse.
func (f ToolFloors) checkTmux(line string) error {
	return checkToolFloor(tmuxPackage, tmuxVersionLine, f.Tmux, line)
}

// checkToolFloor returns why the version that pattern reads from line is below floor, and nil when it is not.
func checkToolFloor(tool string, pattern *regexp.Regexp, floor, line string) error {
	match := pattern.FindStringSubmatch(strings.TrimSpace(line))
	if floor == "" || match == nil || !olderVersion(match[1], floor) {
		return nil
	}
	return fmt.Errorf("%s %s is below lym's minimum %s: install %s %s or newer", tool, match[1], floor, tool, floor)
}

// olderVersion reports whether the dotted numeric version is below floor, a missing component counting as 0.
func olderVersion(version, floor string) bool {
	have, want := strings.Split(version, "."), strings.Split(floor, ".")
	component := func(parts []string, i int) int {
		if i >= len(parts) {
			return 0
		}
		// Both versions hold digits and dots alone, so every component parses.
		number, _ := strconv.Atoi(parts[i])
		return number
	}
	for i := range max(len(have), len(want)) {
		if h, w := component(have, i), component(want, i); h != w {
			return h < w
		}
	}
	return false
}
