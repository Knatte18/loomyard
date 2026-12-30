// renametooling.go builds the rename tooling of the run at a location, and the read of its gate tent.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/tentrun"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// gateTentOf returns a read of the tent the gate commands at location run in.
func gateTentOf(location *lymcwd.Location) func() (*tentrun.Tent, error) {
	return func() (*tentrun.Tent, error) { return hubgeom.GateTent(location) }
}

// renameTooling returns the rename tools and checks of language.
// Its runner runs each check where the commands of a gate at location run.
func renameTooling(location *lymcwd.Location, language languageconfig.Language) weaverengine.RenameTooling {
	return weaverengine.RenameTooling{
		Tools:  language.RenameTools,
		Checks: language.RenameChecks,
		Run:    languageconfig.RenameCheckRunnerWithEnv(gateTentOf(location), hubgeom.EnvEntries(location)),
	}
}
