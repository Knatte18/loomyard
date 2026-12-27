// beamlevel.go declares the levels a beam stands at, each one setting of auto and of the operator's away.

package stopclass

import (
	"fmt"
	"slices"
)

// BeamLevel says who drives a beam: the operator, the orch with the operator at hand, or the orch alone.
// Its value is the name people, the board and a decision record give the level.
type BeamLevel string

// The levels of a beam.
const (
	// BeamManual has auto off: the operator chooses.
	BeamManual BeamLevel = "manual"
	// BeamAuto has auto on while the operator is present: important stops are taken with them.
	BeamAuto BeamLevel = "auto"
	// BeamFullAuto has auto on while the operator is away: the orch asks nothing.
	BeamFullAuto BeamLevel = "full auto"
)

// BeamLevels returns every level of a beam, from the least to the most automatic.
func BeamLevels() []BeamLevel {
	return []BeamLevel{BeamManual, BeamAuto, BeamFullAuto}
}

// ParseBeamLevel returns the level of a beam that text names.
func ParseBeamLevel(text string) (BeamLevel, error) {
	level := BeamLevel(text)
	if !slices.Contains(BeamLevels(), level) {
		return "", fmt.Errorf("%q is no level of a beam; way forward: give %q, %q or %q", text, BeamManual, BeamAuto, BeamFullAuto)
	}
	return level, nil
}

// BeamLevelOf returns the level of a worktree whose auto reads as reading, with the operator away from its orch or not.
func BeamLevelOf(reading Reading, away bool) BeamLevel {
	switch {
	case !RunsModule(reading):
		return BeamManual
	case away:
		return BeamFullAuto
	}
	return BeamAuto
}

// Autonomy returns the autonomy level a beam at l has, which is off for a value that names no level.
func (l BeamLevel) Autonomy() Level {
	if l == BeamAuto || l == BeamFullAuto {
		return LevelOn
	}
	return LevelOff
}

// MatchesAuto reports whether reading has auto on or off as a beam at l does.
func (l BeamLevel) MatchesAuto(reading Reading) bool {
	return RunsModule(reading) == (l.Autonomy() == LevelOn)
}

// Away reports whether a beam set to l has the operator away.
func (l BeamLevel) Away() bool {
	return l == BeamFullAuto
}
