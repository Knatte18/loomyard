// farm.go wires lym into the gate farm server's modes, `lym farm <mode>`, which run ahead of the cobra root.

package main

import (
	"os"

	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/toolfloor"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerengine"
)

// runFarm runs the farm mode that args names, whose first element is the mode word, and ends the process.
// None of the cobra root's wiring runs for the modes.
// Their git runs without tenter's freeze verb, whatever tenter start the machine has registered.
func runFarm(args []string) {
	// A farm runs git only on its own copies, which no tenter start can write,
	// and the freeze verb cannot run inside a runner's namespaces.
	gitexec.SkipFreeze()
	// The watch view is drawn by lym's status pane, which the farm server does not know.
	if len(args) == 1 && args[0] == peerengine.FarmWatchMode {
		os.Exit(farmWatchCommand())
	}
	os.Exit(farmserve.RunMode(farmHost(), args))
}

// farmHost returns what lym hands the farm server's modes.
func farmHost() farmserve.Host {
	return farmserve.Host{
		Jobs:       gateJobs{},
		Languages:  gateslot.FarmFacts(langtable.Shipped()),
		Floors:     farmserve.ToolFloors{Git: toolfloor.GitFloor, Tmux: toolfloor.TmuxFloor},
		Production: buildinfo.IsProduction(),
		HubFacts:   hubFactsReader{},
		Mail:       creelcli.PeerMail{},
		Lym:        selfexec.LymBinary,
		Machine:    machinename.Name,
		Peers:      netstate.PeerDirs,
		TempDir:    lymtemp.Dir,
	}
}
