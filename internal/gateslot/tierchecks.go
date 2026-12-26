// tierchecks.go checks the tiers of a gate config against each other, the hub's build step and the language table.

package gateslot

import (
	"fmt"
	"maps"
)

// checkTiersTogether refuses a config whose tiers do not fit each other, its build step or its language table.
// A tier's scoper must name a row of the table.
// A tier may cover only declared tiers that run the same language's tests as it does;
// a covered tier the config does not declare passes here.
// A tier that sets shared_build needs a build step, its own or the hub's.
// Build steps with one command and dir must agree on env and timeout_min.
func checkTiersTogether(cfg Config) error {
	for _, number := range cfg.TierNumbers() {
		key := tierKey(number)
		tier := cfg.Tiers[key]
		refuse := func(field, format string, args ...any) error {
			return fmt.Errorf("config key %q: %s", tierKeyName(key)+"."+field, fmt.Sprintf(format, args...))
		}
		if _, known := cfg.Languages.Lookup(cfg.scoperOf(tier)); !known {
			return refuse(ScoperKey, "%q; want %s, or no scoper for the hub's own", tier.Scoper, englishList(cfg.Languages.Names()))
		}
		for _, covered := range tier.Covers {
			lower, declared := cfg.Tiers[tierKey(covered)]
			if own, other := cfg.TestedLanguage(tier), cfg.TestedLanguage(lower); declared && own != other {
				return refuse("covers", "%d, but %s is a %s tier and %s a %s one; want tiers of one language, since a run of one language's tests stands in for no other's",
					covered, tierKey(covered), other, key, own)
			}
		}
		if tier.SharedBuild && cfg.BuildOf(tier).Command == "" {
			return refuse("shared_build", "true, but the hub declares no build step; want a build step or shared_build false")
		}
	}
	return checkBuildsAgree(cfg.declaredBuilds())
}

// checkBuildsAgree refuses two of builds that share a command and dir but not their env or timeout_min.
// A call runs such a command once, so it could heed only one of them.
// It compares the dirs as builds holds them, so a build with no dir differs from one that writes the default dir out.
func checkBuildsAgree(builds []BuildStep) error {
	first := map[BuildID]BuildStep{}
	for _, build := range builds {
		earlier, held := first[build.ID()]
		if !held {
			first[build.ID()] = build
			continue
		}
		if !maps.Equal(earlier.Env, build.Env) || earlier.TimeoutMin != build.TimeoutMin {
			return fmt.Errorf("config key %q: the command and dir of %s, but env or %s differs; want both alike, since a call runs one command once per dir",
				build.KeyName(), earlier.KeyName(), earlier.KeyName()+".timeout_min")
		}
	}
	return nil
}
