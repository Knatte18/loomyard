// farm.go wires lym into the gate farm server's modes, `lym farm <mode>`, which run ahead of the cobra root.

package main

import (
	"os"

	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/toolfloor"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerengine"
)

// runFarm runs the farm mode that args names and ends the process.
// The first element of args is the mode word.
// None of the cobra root's wiring runs for the modes.
func runFarm(args []string) {
	// The watch view is drawn by lym's status pane, which the farm server does not know.
	window := len(args) == 2 && args[1] == peerengine.FarmWindowFlag
	if (len(args) == 1 || window) && args[0] == peerengine.FarmWatchMode {
		os.Exit(farmWatchCommand(window))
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
		// Rounded up, so that a farm with nearly no memory left never reads as one with no limit.
		MemoryRoomMB: func() int64 { return gaterun.WholeMB(gaterun.MemoryRoom(0)) },
	}
}
