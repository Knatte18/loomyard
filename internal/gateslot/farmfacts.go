// farmfacts.go builds the farm's language facts from the language table's farm blocks.
// It also names the farm languages a hub's runs need and the variables a farm run sets.

package gateslot

import (
	"slices"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// FarmRunEnvNames returns the names of the variables a farm sets on the processes of a run it executes.
func FarmRunEnvNames() []string {
	return []string{farmwire.RunEnv, farmwire.JUnitFileEnv, farmwire.ResultsConfigEnv}
}

// TierFarmLanguages returns, each once, the farm language of each of the hub's language rows, in the rows' order.
// A row whose runs the farm does not take has none.
func (c Config) TierFarmLanguages() []farmwire.Language {
	var languages []farmwire.Language
	for _, name := range c.HubLanguages() {
		row, _ := c.Languages.Lookup(name)
		language := farmwire.Language(row.Gate.FarmLanguage)
		if language != "" && !slices.Contains(languages, language) {
			languages = append(languages, language)
		}
	}
	return languages
}

// FarmLanguages returns, each once, the languages whose toolchains the hub's farm runs need:
// those of its rows first, then the further ones gate.farm.toolchains names.
func (c Config) FarmLanguages() []farmwire.Language {
	languages := c.TierFarmLanguages()
	for _, name := range c.Farm.Toolchains {
		if language := farmwire.Language(name); !slices.Contains(languages, language) {
			languages = append(languages, language)
		}
	}
	return languages
}

// OfferPackages returns, each once, the OS packages a machine needs to run the hub's work.
// Those are gate.farm.packages and the system packages of each language the hub's farm runs need.
func (c Config) OfferPackages() []string {
	var packages []string
	add := func(names []string) {
		for _, name := range names {
			if !slices.Contains(packages, name) {
				packages = append(packages, name)
			}
		}
	}
	add(c.Farm.Packages)
	for _, language := range c.FarmLanguages() {
		if farm, ok := c.Languages.FarmOf(string(language)); ok {
			add(farm.SystemPackages)
		}
	}
	return packages
}

// FarmFacts returns the facts of each language of table that owns a farm block, in table order.
func FarmFacts(table langtable.Table) farmlang.Table {
	var facts farmlang.Table
	for _, name := range table.FarmLanguages() {
		farm, _ := table.FarmOf(name)
		facts = append(facts, farmlang.Facts{
			Name:           name,
			Toolchain:      farmlang.ToolchainKind(farm.Toolchain.String()),
			Programs:       farm.Programs,
			VersionPattern: farm.VersionPattern,
			ProgramPath:    farm.ProgramPath,
			RunSettings:    farm.RunSettings,
			GoFlags:        farm.GoFlags,
			Prebuilds:      farm.Prebuilds,
			SystemPackages: farm.SystemPackages,
			Dependencies:   farmlang.DependencyKind(farm.Dependencies.String()),
		})
	}
	return facts
}
