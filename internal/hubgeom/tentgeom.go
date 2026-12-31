// tentgeom.go builds what the tents of one hub are told: the engine's geometry and the tent of a worktree's gates.

package hubgeom

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/tentconfig"
	"github.com/Knatte18/loomyard/internal/tentengine"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// TentGeometry builds the tentengine.Geometry of the hub at hubPath.
func TentGeometry(hubPath string) tentengine.Geometry {
	return tentengine.Geometry{
		HubPath:    hubPath,
		ScratchDir: filepath.Join(fabriclayout.HubScratchDir(hubPath), lymdirs.TentDirName),
	}
}

// CheckDoorWorktree returns an error when this process runs outside a tent for an agent whose worktree is not l's.
// A records worktree counts as the worktree it pairs with. The error names its way forward.
func CheckDoorWorktree(l *lymcwd.Location) error {
	own := os.Getenv(agentname.DoorEnv)
	if own == "" {
		return nil
	}
	code, err := fabricengine.CodeLocation(l)
	if err != nil {
		return err
	}
	if code.WorktreePath() != own {
		return fmt.Errorf("a call from inside a tent runs what an agent wrote in its own worktree %s alone, not in %s; "+
			"way forward: call the command in your own worktree and not in a repository inside it", own, code.WorktreePath())
	}
	return nil
}

// GateTent returns the tent for what lym runs of the code in l's worktree, and nil while the hub's gate switch is off.
// A program in it can write l's code and records worktrees, the folder of the tent's Dir and the folders also names.
// It can write what the policy's packs open too, but never the folder that holds Dir.
// It gets the hub's environment variables, no pack that serves an agent and no command that runs outside a tent.
// The switch and the variables are read at the call, and the policy at each start.
// A call from inside a tent gets an error for any worktree but its agent's own.
func GateTent(l *lymcwd.Location, also ...string) (*tentrun.Tent, error) {
	if err := CheckDoorWorktree(l); err != nil {
		return nil, err
	}
	dirs := fabricengine.ConfigDirs(l)
	switches, err := tentconfig.LoadConfig(dirs)
	if err != nil || !switches.Gates {
		return nil, err
	}
	env, err := envconfig.LoadConfig(dirs)
	if err != nil {
		return nil, err
	}
	geometry, records := TentGeometry(l.HubPath), fabricengine.RecordsWorktree(l)
	// lym removes old entries of this folder from outside the tent, so no program in one may replace it with a link.
	dir := fabriclayout.TentFilesDir(l.HubPath, filepath.Base(l.WorktreePath()))
	writable := slices.Concat([]string{l.WorktreePath(), records, dir}, also)
	return &tentrun.Tent{
		Command: func(ctx context.Context, program []string) ([]string, error) {
			without, err := tentengine.PacksNoGateGets(geometry, shuttleengines.TenterPacks())
			if err != nil {
				return nil, err
			}
			return tentengine.Command(ctx, geometry, tentengine.Start{Program: program, Writable: writable, WithoutPacks: without})
		},
		Env: env.Entries(),
		Dir: dir,
	}, nil
}
