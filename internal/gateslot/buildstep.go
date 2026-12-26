// buildstep.go names a gate config's build steps, tells distinct ones apart and finds the builds of its tiers.

package gateslot

import (
	"path/filepath"
	"slices"
	"strings"
)

// ownBuildNamePrefix opens the name of a build step a tier declares itself, before the tier's name.
const ownBuildNamePrefix = buildTierName + " of "

// BuildID tells one build step from another: steps with an equal BuildID are one build, which a call runs once.
type BuildID struct {
	// Command is the shell command the build runs.
	Command string
	// Dir is the cleaned run directory, empty for a step that sets none.
	Dir string
}

// ID returns what tells the step from another.
func (b BuildStep) ID() BuildID {
	id := BuildID{Command: b.Command, Dir: b.Dir}
	if id.Dir != "" {
		id.Dir = filepath.Clean(id.Dir)
	}
	return id
}

// Name returns the step's name in a message: `build` for the hub's own, `build of tier<N>` for one a tier declares.
func (b BuildStep) Name() string {
	if b.Tier == "" {
		return buildTierName
	}
	return ownBuildNamePrefix + b.Tier
}

// KeyName returns the full name of the gate.yaml key that declares the step.
func (b BuildStep) KeyName() string {
	return keyName(b.keyPath())
}

// keyPath returns the path inside gate.yaml of the key that declares the step.
func (b BuildStep) keyPath() string {
	if b.Tier == "" {
		return BuildKey
	}
	return tiersKey + "." + b.Tier + "." + BuildKey
}

// withDefaultDir returns the step with dir as its run directory when it is declared and sets none.
func (b BuildStep) withDefaultDir(dir string) BuildStep {
	if b.Command != "" && b.Dir == "" {
		b.Dir = dir
	}
	return b
}

// BuildOf returns the build step of tier: its own, or the hub's when it declares none.
// The zero BuildStep means there is neither.
func (c Config) BuildOf(tier Tier) BuildStep {
	if tier.Build.Command != "" {
		return tier.Build
	}
	return c.Build
}

// BuildsOf returns the distinct build steps of the declared tiers among numbers, in the order of numbers.
func (c Config) BuildsOf(numbers []int) []BuildStep {
	var builds []BuildStep
	for _, number := range numbers {
		if tier, declared := c.Tiers[tierKey(number)]; declared {
			builds = append(builds, c.BuildOf(tier))
		}
	}
	return DistinctBuilds(builds)
}

// LanguageBuilds returns the distinct build steps that together check a change to files of language, a row's name.
// They are the builds of the tiers of that language.
// The hub's own build comes first for the row gate.scoper names, and stands alone for a language no tier is of.
func (c Config) LanguageBuilds(language string) []BuildStep {
	var numbers []int
	for _, number := range c.TierNumbers() {
		if c.scoperOf(c.Tiers[tierKey(number)]) == language {
			numbers = append(numbers, number)
		}
	}
	builds := c.BuildsOf(numbers)
	if language == c.Scoper || len(numbers) == 0 {
		builds = DistinctBuilds(slices.Insert(builds, 0, c.Build))
	}
	return builds
}

// DistinctBuilds returns the declared steps of builds, each distinct one once, in the order first met.
func DistinctBuilds(builds []BuildStep) []BuildStep {
	var distinct []BuildStep
	for _, build := range builds {
		held := slices.ContainsFunc(distinct, func(other BuildStep) bool { return other.ID() == build.ID() })
		if build.Command != "" && !held {
			distinct = append(distinct, build)
		}
	}
	return distinct
}

// declaredBuilds returns the hub's build step and then each tier's own, in tier order, leaving out what is not declared.
func (c Config) declaredBuilds() []BuildStep {
	builds := []BuildStep{c.Build}
	for _, number := range c.TierNumbers() {
		builds = append(builds, c.Tiers[tierKey(number)].Build)
	}
	return slices.DeleteFunc(builds, func(build BuildStep) bool { return build.Command == "" })
}

// ownBuildTier returns the tier whose own build step name names, and whether name names one.
func ownBuildTier(name string) (string, bool) {
	return strings.CutPrefix(name, ownBuildNamePrefix)
}
