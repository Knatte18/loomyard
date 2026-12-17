// farmfacts.go builds the farm's language facts from the language table's farm blocks.
// It also names the variables a farm run sets.

package gateslot

import (
	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// FarmRunEnvNames returns the names of the variables a farm sets on the processes of a run it executes.
func FarmRunEnvNames() []string {
	return []string{farmwire.RunEnv, farmwire.JUnitFileEnv, farmwire.ResultsConfigEnv}
}

// FarmFacts returns the facts of each language of table that owns a farm block, in table order.
// It is how the farm code learns of a language without reading the language table itself.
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
