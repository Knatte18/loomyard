// tierchecks.go checks the tiers of a gate config against each other, their build steps and the hub's languages.

package gateslot

import (
	"fmt"
	"maps"
)

// checkTiersTogether refuses a config whose tiers do not fit each other, their build steps or the hub's languages.
// A tier's scoper must name a language the hub lists, and only a tier of a hub of one language may name none.
// A tier may cover only declared tiers that run the same language's tests as it does;
// a covered tier the config does not declare passes here.
// A tier that sets shared_build needs a build step, its own or its language's.
// Build steps with one command and dir must agree on env and timeout_min.
func checkTiersTogether(cfg Config) error {
	for _, number := range cfg.TierNumbers() {
		key := tierKey(number)
		tier := cfg.Tiers[key]
		refuse := func(field, format string, args ...any) error {
			return fmt.Errorf("config key %q: %s", tierKeyName(key)+"."+field, fmt.Sprintf(format, args...))
		}
		language := cfg.scoperOf(tier)
		_, known := cfg.Languages.Lookup(language)
		switch {
		case language == "":
			return refuse(ScoperKey, "missing; want %s, since %s lists several languages",
				englishList(sortedKeys(cfg.LanguageEntries)), keyName(LanguagesKey))
		case !known:
			return refuse(ScoperKey, "%q; want a language %s lists, which may be %s",
				language, keyName(LanguagesKey), englishList(cfg.Languages.Names()))
		case !cfg.lists(language):
			return refuse(ScoperKey, "%q, which %s does not list; want a language it lists, or %s set to {} beside each other language the hub has",
				language, keyName(LanguagesKey), keyName(LanguagesKey+"."+language))
		}
		for _, covered := range tier.Covers {
			lower, declared := cfg.Tiers[tierKey(covered)]
			if own, other := cfg.TestedLanguage(tier), cfg.TestedLanguage(lower); declared && own != other {
				return refuse("covers", "%d, but %s is a %s tier and %s a %s one; want tiers of one language, since a run of one language's tests stands in for no other's",
					covered, tierKey(covered), other, key, own)
			}
		}
		if tier.SharedBuild && cfg.BuildOf(tier).Command == "" {
			return refuse("shared_build", "true, but neither the tier nor its language declares a build step; want %s, %s or shared_build false",
				BuildStep{Tier: key}.KeyName(), LanguageBuildKeyName(language))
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
