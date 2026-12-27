// buildstep.go names a gate config's build steps, tells distinct ones apart and finds the builds of its tiers.

package gateslot

import (
	"path/filepath"
	"slices"
	"strings"
)

// ownedBuildNamePrefix opens the name of a build step, before the tier or the language that declares it.
const ownedBuildNamePrefix = buildTierName + " of "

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

// Name returns the step's name in a message: `build of tier<N>` for one a tier declares, `build of <language>` else.
// A step that says neither is `build`.
func (b BuildStep) Name() string {
	switch {
	case b.Tier != "":
		return ownedBuildNamePrefix + b.Tier
	case b.Language != "":
		return ownedBuildNamePrefix + b.Language
	}
	return buildTierName
}

// KeyName returns the full name of the gate.yaml key that declares the step.
func (b BuildStep) KeyName() string {
	return keyName(b.keyPath())
}

// keyPath returns the path inside gate.yaml of the key that declares the step.
func (b BuildStep) keyPath() string {
	if b.Tier != "" {
		return tiersKey + "." + b.Tier + "." + BuildKey
	}
	return languageBuildPath(b.Language)
}

// withDefaultDir returns the step with dir as its run directory when it is declared and sets none.
func (b BuildStep) withDefaultDir(dir string) BuildStep {
	if b.Command != "" && b.Dir == "" {
		b.Dir = dir
	}
	return b
}

// BuildOf returns the build step of tier: its own, or its language's when it declares none.
// The zero BuildStep means there is neither.
func (c Config) BuildOf(tier Tier) BuildStep {
	if tier.Build.Command != "" {
		return tier.Build
	}
	return c.languageBuild(c.scoperOf(tier))
}

// languageBuild returns the build step the hub declares for the row named language, the zero BuildStep for none.
func (c Config) languageBuild(language string) BuildStep {
	if language == c.Scoper {
		return c.Build
	}
	return c.LanguageEntries[language].Build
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
// They are the language's own build and then the builds of its tiers.
// A language the hub does not list has none.
func (c Config) LanguageBuilds(language string) []BuildStep {
	builds := []BuildStep{c.languageBuild(language)}
	for _, number := range c.TierNumbers() {
		if tier := c.Tiers[tierKey(number)]; c.scoperOf(tier) == language {
			builds = append(builds, c.BuildOf(tier))
		}
	}
	return DistinctBuilds(builds)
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

// declaredBuilds returns each language's build step and then each tier's own, leaving out what is not declared.
// The languages come in the order of HubLanguages, and the tiers in number order.
func (c Config) declaredBuilds() []BuildStep {
	var builds []BuildStep
	for _, language := range c.HubLanguages() {
		builds = append(builds, c.languageBuild(language))
	}
	for _, number := range c.TierNumbers() {
		builds = append(builds, c.Tiers[tierKey(number)].Build)
	}
	return slices.DeleteFunc(builds, func(build BuildStep) bool { return build.Command == "" })
}

// buildNamed returns a step that holds only what declares the step named name, and whether name is one Name returns.
func buildNamed(name string) (BuildStep, bool) {
	if name == buildTierName {
		return BuildStep{}, true
	}
	owner, owned := strings.CutPrefix(name, ownedBuildNamePrefix)
	if !owned {
		return BuildStep{}, false
	}
	if tierKeyPattern.MatchString(owner) {
		return BuildStep{Tier: owner}, true
	}
	return BuildStep{Language: owner}, true
}
