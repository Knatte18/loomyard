// toolfloor.go declares the minimum git and tmux versions lym runs on, and checks a tool's version line against them.

package toolfloor

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	// GitFloor is the oldest git lym runs on.
	GitFloor = "2.43.0"
	// TmuxFloor is the oldest tmux lym runs on.
	TmuxFloor = "3.4"
	// TmuxAllowSetTitle is the tmux release that added the `allow-set-title` pane option, which lym uses where it exists.
	TmuxAllowSetTitle = "3.5"
)

var (
	gitVersionLine  = regexp.MustCompile(`^git version (\d+(?:\.\d+)*)`)
	tmuxVersionLine = regexp.MustCompile(`^tmux (\d+\.\d+)[a-z]?$`)
)

// FloorError reports a tool whose version is below lym's floor.
// It is its own type so no caller reads it as an answer git gave.
type FloorError struct {
	// Tool is the tool's name, "git" or "tmux".
	Tool string
	// Found is the dotted version the tool reported.
	Found string
	// Floor is the oldest version lym runs on.
	Floor string
}

// Error names the tool, the version found, the floor and the way forward.
func (e *FloorError) Error() string {
	return fmt.Sprintf("%s %s is below lym's minimum %s: install %s %s or newer", e.Tool, e.Found, e.Floor, e.Tool, e.Floor)
}

// CheckGit checks the output of `git --version` against GitFloor.
// A parsed version at or above the floor returns (true, nil) and one below it (true, *FloorError);
// a line that does not parse returns (false, nil), and is to be admitted with a warning.
func CheckGit(versionLine string) (parsed bool, err error) {
	return check("git", gitVersionLine, GitFloor, versionLine)
}

// CheckTmux checks the output of `tmux -V` against TmuxFloor.
// A parsed version at or above the floor returns (true, nil), and one below it returns (true, *FloorError);
// a line that does not parse returns (false, nil).
// A trailing release letter, as in `tmux 3.4a`, is ignored.
func CheckTmux(versionLine string) (parsed bool, err error) {
	return check("tmux", tmuxVersionLine, TmuxFloor, versionLine)
}

// TmuxHasAllowSetTitle reports whether the output of `tmux -V` names a release at or above TmuxAllowSetTitle.
// parsed is false for a line that does not parse, and has is then false too,
// so the caller decides how to treat an unknown version.
func TmuxHasAllowSetTitle(versionLine string) (parsed, has bool) {
	match := tmuxVersionLine.FindStringSubmatch(strings.TrimSpace(versionLine))
	if match == nil {
		return false, false
	}
	return true, compareVersions(match[1], TmuxAllowSetTitle) >= 0
}

// check reports whether pattern reads a version from versionLine, trimmed of surrounding space,
// and returns a *FloorError naming tool when that version is below floor.
// The first group of pattern must capture digits and dots only.
func check(tool string, pattern *regexp.Regexp, floor, versionLine string) (bool, error) {
	match := pattern.FindStringSubmatch(strings.TrimSpace(versionLine))
	if match == nil {
		return false, nil
	}
	found := match[1]
	if compareVersions(found, floor) < 0 {
		return true, &FloorError{Tool: tool, Found: found, Floor: floor}
	}
	return true, nil
}

// compareVersions returns a negative number, zero or a positive number
// as version a is older than, equal to or newer than version b.
// A missing component counts as 0.
// Both arguments must hold digits and dots only.
func compareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(as), len(bs)); i++ {
		if c := componentAt(as, i) - componentAt(bs, i); c != 0 {
			return c
		}
	}
	return 0
}

// componentAt returns the number at index i of parts, or 0 when parts is not that long.
func componentAt(parts []string, i int) int {
	if i >= len(parts) {
		return 0
	}
	n, _ := strconv.Atoi(parts[i])
	return n
}
