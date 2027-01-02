// clone.go implements the fabric clone subcommand and the wiring a new clone needs once its hub exists.
// The wiring lives here because fabricengine must not import configsync, which would close an import cycle.

package fabriccli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/configsync"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// CloneAndWireFromLocalBares clones a hub named shortname under container from two local bare repositories and wires it.
// It returns the hub's path and its prime's cwd; the clone is left intact on error, as CloneAndWire leaves it.
func CloneAndWireFromLocalBares(container, codeBare, recordsBare, shortname string) (hubPath, primeCwd string, err error) {
	res, err := CloneAndWire(container, fabriclayout.CloneOptions{
		WarpURL:   codeBare,
		WeftURL:   recordsBare,
		Shortname: shortname,
	})
	return res.HubPath, res.PrimeCwd, err
}

// CloneAndWireFromLocalOrigin clones a one-repository hub named shortname under container from one local bare repository.
// It wires the hub as CloneAndWire does.
// The clone seeds the hub's records and board into origin under its records namespace.
// It returns the hub's path and its prime's cwd; the clone is left intact on error, as CloneAndWire leaves it.
func CloneAndWireFromLocalOrigin(container, origin, shortname string) (hubPath, primeCwd string, err error) {
	res, err := CloneAndWire(container, fabriclayout.CloneOptions{
		WeftURL:    origin,
		Shortname:  shortname,
		SingleRepo: true,
	})
	return res.HubPath, res.PrimeCwd, err
}

// CloneAndWire clones a hub and wires it, so that a successful clone needs no reconcile.
// It materializes the hub-wide config, then commits it on weft:main and pushes it.
// On a new hub no config reinterpretation is applied to the values it lays down.
// A two-repository clone's and a join's board is pushed as any board is pushed.
// A `--single-repo` clone's board is seeded.
// It wires the warp junctions and reconciles the per-worktree configs.
// It commits the resulting per-worktree module configs on the weft primary branch, with no push.
// The anchor marker is already committed on the prime's weft branch when the wiring starts.
// The warning of a failed render into the prime goes in SeamWarning,
// or in the error when the hub reconcile that follows fails.
//
// A dev build that joins a hub that is not its sandbox reconciles no config there.
//
// A failure before the board push removes a seeded hub.
// On error, the clone is left intact, and the operator completes the wiring with `lym fabric reconcile`.
// The result's Mutations records every change the call made.
func CloneAndWire(cwd string, opts fabriclayout.CloneOptions) (res fabricengine.CloneResult, err error) {
	res, err = fabricengine.CloneHub(cwd, opts)
	if err != nil {
		return res, err
	}

	rec := fabricengine.NewMutations(res.HubPath)
	rec.Extend(res.Mutated())
	defer func() { res.Mutations = rec.Snapshot() }()

	// A new hub has no settings a dev build could change, and no verb runs in it without its first config.
	leaveConfig := hubreconcile.BoardHoldsConfig(res.BoardDir) && sandboxhub.DevBuildLeaves(res.HubPath)
	// The whole-repo commit below carries every file this call wrote.
	if !leaveConfig {
		if err := writeCloneHubConfig(res, rec); err != nil {
			return fabricengine.CloneResult{}, fabricengine.AbandonSeededClone(res, rec, err)
		}
	}
	b := fabricengine.NewBolt(res.BoardDir)
	sha, committed, err := b.Commit("fabric clone: record repo-wide config", fabricengine.SyncOptions{})
	if err != nil {
		return fabricengine.CloneResult{}, fabricengine.AbandonSeededClone(res, rec, err)
	}
	if committed {
		rec.Append(fabriclayout.KindCommitCreated, res.BoardDir, sha)
	}
	// The push records no branch_pushed entry, and that is deliberate.
	// The push returns nil both when a push landed and when nothing was unpushed.
	// Such an entry would claim a push this call did not observe.
	if err := fabricengine.PushCloneBoard(res, rec); err != nil {
		return fabricengine.CloneResult{}, err
	}

	l, err := lymcwd.Resolve(res.PrimeCwd)
	if err != nil {
		return fabricengine.CloneResult{}, err
	}
	names, err := fabricengine.WiredNames(configengine.Dirs{Anchor: res.WeftBase, Board: res.BoardDir})
	if err != nil {
		return fabricengine.CloneResult{}, err
	}
	// WireJunctionsWith records its own link_created entries in rec, so none is added here.
	if err := fabricengine.WireJunctionsWith(rec, l, filepath.Base(l.WorktreePath()), names); err != nil {
		return fabricengine.CloneResult{}, err
	}
	// .lym is excluded through the warp's .git/info/exclude by WireJunctionsWith above, not a .gitignore entry.
	// A committed .gitignore entry in the user's own repo would advertise that LYM is in use,
	// and a warp→weft junction must never leave a tracked artifact behind in the user's repo.
	var relPaths []string
	if !leaveConfig {
		results, err := configsync.ReconcileAll(res.WeftBase, res.BoardDir, configsync.Options{Apply: true})
		if err != nil {
			return fabricengine.CloneResult{}, err
		}
		for _, r := range results {
			if r.Applied && r.Layer == configengine.LayerWorktree {
				rec.Append(fabriclayout.KindFileWritten, configengine.ConfigFile(res.WeftBase, r.Module), "")
				relPaths = append(relPaths, configengine.ConfigFileRel(r.Module))
			}
		}
	}

	// The commit goes on the weft primary branch, with no push.
	// An adopt-path re-clone leaves relPaths empty.
	// The commit then is a legitimate no-op.
	// The commit records its own KindCommitCreated entry, so nothing is recorded here.
	if _, _, err := fabricengine.CommitAnchoredPaths(rec, l, relPaths, "fabric clone: record module configs", fabricengine.SyncOptions{}); err != nil {
		return fabricengine.CloneResult{}, err
	}

	// The prime is now set up as an added pair is when its seam fires:
	// wired, its exclude lines seeded, the Bolt checkout present and its module configs committed.
	// The render needs nothing the walk writes.
	// A seam failure never fails the clone;
	// its warning reaches the operator.
	// A walk failure below returns that warning in its error, since the failure envelope has no field for it.
	res.SeamWarning = fabricengine.NotifyWorktreeMade(l)

	// A new hub has no build stamp, so the walk seeds every absent per-worktree repo default sparse.
	// The walk commits them on the board and pushes it.
	// A walk failure leaves the clone intact, and the walk of the next verb that runs one seeds the defaults.
	absentDefaults := absentRepoDefaults(res.BoardDir)
	if err := hubreconcile.Ensure(hubreconcile.Geometry{BoardDir: res.BoardDir, WorktreePath: l.WorktreePath()}, hubreconcile.Options{}); err != nil {
		if res.SeamWarning != "" {
			err = fmt.Errorf("%w; the prime was not rendered: %s", err, res.SeamWarning)
		}
		return fabricengine.CloneResult{}, err
	}
	for _, module := range absentDefaults {
		if _, statErr := os.Stat(configengine.ConfigFile(res.BoardDir, module)); statErr == nil {
			rec.Append(fabriclayout.KindFileWritten, configengine.ConfigFile(res.BoardDir, module), "")
		}
	}

	return res, nil
}

// writeCloneHubConfig writes the hub-wide config of the clone res, uncommitted, and records in rec each file it wrote.
// A board that holds no config yet also gets every reinterpretation's marker.
// A dev build in a hub that is not its sandbox also writes every repo default of such a board.
func writeCloneHubConfig(res fabricengine.CloneResult, rec *fabricengine.Mutations) error {
	// Such a dev build gets no later seeding, so a new hub's repo defaults are written here.
	// The board is read before the first write, which would make it hold config.
	seedDefaults := !hubreconcile.BoardHoldsConfig(res.BoardDir) && sandboxhub.RefuseDevBuild(res.HubPath) != nil
	// The markers come first, since a new hub is told apart by a board that holds no config yet.
	markers, err := hubreconcile.MarkReinterpretationsOnFirstWrite(res.BoardDir)
	if err != nil {
		return err
	}
	for _, marker := range markers {
		rec.Append(fabriclayout.KindFileWritten, filepath.Join(res.BoardDir, marker), "")
	}
	results, err := configsync.ReconcileHubWideAt(res.BoardDir, res.WeftBase, configsync.HubWideOptions{Apply: true, SeedDefaults: seedDefaults})
	if err != nil {
		return err
	}
	for _, result := range results {
		if result.Applied {
			rec.Append(fabriclayout.KindFileWritten, configengine.ConfigFile(res.BoardDir, result.Module), "")
		}
		if result.WroteTemplateBase {
			rec.Append(fabriclayout.KindFileWritten, configengine.TemplateBaseFile(res.BoardDir, result.Module), "")
		}
	}
	return nil
}

// absentRepoDefaults returns the per-worktree modules whose repo default is absent under boardDir.
func absentRepoDefaults(boardDir string) []string {
	var absent []string
	for _, module := range configreg.Modules() {
		if module.HubWide {
			continue
		}
		if _, err := os.Stat(configengine.ConfigFile(boardDir, module.Name)); os.IsNotExist(err) {
			absent = append(absent, module.Name)
		}
	}
	return absent
}

// cloneDestination returns the directory a clone creates its hub in, from the seam cwd and the --into value.
// An empty into yields cwd unchanged, an absolute into is cleaned as given,
// and a relative into resolves against cwd.
func cloneDestination(cwd, into string) string {
	switch {
	case into == "":
		return cwd
	case filepath.IsAbs(into):
		return filepath.Clean(into)
	}
	return filepath.Join(cwd, into)
}

// recordedHubPaths returns the paths of the live hubs in the machine record of hubs.
func recordedHubPaths() ([]string, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return nil, fmt.Errorf("find the machine record of hubs: %w", err)
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		return nil, err
	}
	live, err := records.Live()
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range live {
		paths = append(paths, entry.HubPath)
	}
	return paths, nil
}

// cloneFlags carries the clone subcommand's flag values.
type cloneFlags struct {
	reset          bool
	discardWork    bool
	subpath        string
	forceBootstrap bool
	into           string
	shortname      string
	singleRepo     bool
}

// runCloneWithReset executes the clone subcommand, writes its envelope to out and returns the exit code.
// args holds the weft URL and, optionally, the warp URL; an idempotent re-clone works with either form.
// The success envelope carries "hub" and "anchor" from the resolved geometry.
// "warp" is the effective warp URL, supplied or derived.
// "warp_binding_recorded" reports whether this clone wrote the .lym-warp record.
// "shortname" is the effective repo shortname.
// "shortname_recorded" reports whether this clone wrote the .lym-shortname record.
// "warning" is empty when there is none.
// "seam_warning" is the warning of a failed render into the prime, naming `lym heddle render` there; empty when none.
// Every field is always present, so a consumer never has to tell an absent field from a false one.
func runCloneWithReset(ctx context.Context, out io.Writer, args []string, flags cloneFlags) int {
	// Nothing has been mutated yet at cwd resolution: a bare output.Err carries no record.
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return output.Err(out, err.Error())
	}

	if len(args) != 1 && len(args) != 2 {
		return output.Err(out, "usage: lym fabric clone [--shortname <shortname>] [--reset [--"+fabricengine.DiscardWorkFlag+"]] [--subpath <rel>] [--force-bootstrap] [--single-repo] [--into <dir>] <records-url> [<project-url>]; with --single-repo the one URL is the project repository's")
	}
	weftURL := args[0]
	warpURL := ""
	if len(args) == 2 {
		warpURL = args[1]
	}
	machineHubs, err := recordedHubPaths()
	if err != nil {
		// With no supplied shortname the other hubs can only add a warning.
		if flags.shortname != "" {
			return output.Err(out, err.Error())
		}
		logger.Warn("fabriccli: clone: the machine record of hubs is not read, so its hubs' shortnames are not compared", "error", err)
	}

	res, err := CloneAndWire(cloneDestination(cwd, flags.into), fabriclayout.CloneOptions{
		WeftURL:        weftURL,
		WarpURL:        warpURL,
		Subpath:        flags.subpath,
		Reset:          flags.reset,
		DiscardWork:    flags.discardWork,
		ForceBootstrap: flags.forceBootstrap,
		Shortname:      flags.shortname,
		MachineHubs:    machineHubs,
		SingleRepo:     flags.singleRepo,
	})
	if err != nil {
		// CloneAndWire's defer sets res.Mutations before it returns,
		// so this failure path carries every mutation made before the error.
		return errWithRecord(out, res.Mutated(), err)
	}

	return okWithRecord(out, res.Mutated(), map[string]any{
		"hub":                   res.HubPath,
		"anchor":                res.Anchor,
		"warp":                  res.WarpURL,
		"warp_binding_recorded": res.WarpBindingRecorded,
		"shortname":             res.Shortname,
		"shortname_recorded":    res.ShortnameRecorded,
		"warning":               res.Warning,
		"seam_warning":          res.SeamWarning,
	})
}
