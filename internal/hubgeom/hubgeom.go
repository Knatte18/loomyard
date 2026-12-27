// hubgeom.go implements the hub-mode tellers that turn a resolved worktree location into each engine's geometry struct.

package hubgeom

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
)

// ReconcileGeometry builds the hubreconcile.Geometry for l.
// It names the hub's Bolt checkout, l's worktree root and the prime's anchor.
// It reports false, with the zero Geometry, when the hub has no board-level lym dir, so a standalone repository never reconciles.
// A prime that cannot be placed is logged and leaves the prime's anchor empty.
func ReconcileGeometry(l *lymcwd.Location) (hubreconcile.Geometry, bool) {
	if !preflight.BoardLymPresent(l) {
		return hubreconcile.Geometry{}, false
	}
	geometry := hubreconcile.Geometry{BoardDir: fabriclayout.BoltDir(l.HubPath), WorktreePath: l.WorktreePath()}
	prime, err := PrimeWithoutGit(l)
	if err != nil {
		logger.Warn("hubgeom: the prime was not placed, so a config file of its own that came back waits for the next build's walk", "worktree", l.WorktreePath(), "error", err)
		return geometry, true
	}
	geometry.PrimeAnchor = prime.AnchorPath()
	return geometry, true
}

// ReconcileBeforeLoad reconciles the config of l's hub when its build stamp is stale, and does nothing outside a hub.
// Call it before the first load of a config whose keys a reconcile moves.
// A failed reconcile is warned about and the caller goes on.
func ReconcileBeforeLoad(l *lymcwd.Location) {
	if geometry, inHub := ReconcileGeometry(l); inHub {
		hubreconcile.EnsureOrWarn(geometry, hubreconcile.Options{})
	}
}

// ReconcileCellNames carries the hub's beam.yaml and that of the worktree l to the current names of the autonomy levels.
// It reconciles only what is not carried yet, and does nothing outside a hub.
// Call it before a write of an autonomy cell, since an entry at off counts only in a file that is carried.
func ReconcileCellNames(l *lymcwd.Location) error {
	geometry, inHub := ReconcileGeometry(l)
	if !inHub {
		return nil
	}
	if !hubreconcile.CellNamesCurrent(geometry.BoardDir) {
		if err := hubreconcile.Ensure(geometry, hubreconcile.Options{}); err != nil {
			return err
		}
	}
	prime, err := IsPrime(l)
	if err != nil {
		return err
	}
	if !prime && !hubreconcile.CellNamesCurrent(l.AnchorPath()) {
		if err := hubreconcile.Ensure(geometry, hubreconcile.Options{Pair: l.WorktreePath()}); err != nil {
			return err
		}
	}
	if !hubreconcile.CellNamesCurrent(geometry.BoardDir) || !prime && !hubreconcile.CellNamesCurrent(l.AnchorPath()) {
		if refusal := sandboxhub.RefuseDevBuild(l.HubPath); refusal != nil {
			return fmt.Errorf("the autonomy cells of the hub or of this worktree still use the earlier level names: %w", refusal)
		}
		return errors.New("the autonomy cells of the hub or of this worktree still use the earlier level names, since the config reconcile skipped them; " +
			"way forward: finish any merge in progress here, check that the hub's records remote answers, then run the command again")
	}
	return nil
}

// ReedGeometry builds a reedengine.Geometry for l, passing the resolved Location's paths through untouched.
// It also fills the shortname and parent name that strand names are formed from.
//
// NameShortname is the hub's recorded shortname; an absent record leaves it empty and is no error here.
// The prime leaves NameSlug and ParentName empty.
// A task worktree sets NameSlug to its raw worktree name.
// ParentName is the orch name of the worktree the pair was created from, as resolved.
// An unresolvable parent logs a warning and leaves ParentName empty, since the parent is an optional escalation channel.
// SpawnOrder and PaneEnv are lazy: building the geometry reads and spawns nothing for them.
// PaneEnv gives the session settings of the hub's language rows as of each call,
// with the hub's env config module and this machine's override laid over them.
func ReedGeometry(l *lymcwd.Location) (reedengine.Geometry, error) {
	prime, err := isPrimeWorktree(l.WorktreePath())
	// Guessing on an error could give a task worktree's strands the prime's names for life.
	if err != nil {
		return reedengine.Geometry{}, err
	}
	return reedGeometry(l, prime), nil
}

// IsPrime reports whether l is its hub's prime worktree, the one carrying the hub's prime parent branch.
// It spawns nothing.
func IsPrime(l *lymcwd.Location) (bool, error) {
	return isPrimeWorktree(l.WorktreePath())
}

// gitEntryName is the entry at every git worktree's root.
const gitEntryName = ".git"

// isPrimeWorktree reports whether the worktree at worktreeRoot is the hub's prime, the repository's main worktree.
// It spawns nothing.
func isPrimeWorktree(worktreeRoot string) (bool, error) {
	// Do not ask `git worktree list` instead: every hub wiring path must stay spawn-free,
	// so that the untagged wiring tests stay offline (the Test Tier Purity Invariant).
	entry := filepath.Join(worktreeRoot, gitEntryName)
	info, err := os.Stat(entry)
	if err != nil {
		return false, fmt.Errorf("hubgeom: cannot tell the prime from a task worktree: %w", err)
	}
	if info.IsDir() {
		return true, nil
	}
	data, err := os.ReadFile(entry)
	if err != nil {
		return false, fmt.Errorf("hubgeom: cannot tell the prime from a task worktree: %w", err)
	}
	gitDir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
	if !ok {
		return false, fmt.Errorf("hubgeom: cannot tell the prime from a task worktree: %s is neither a directory nor a gitdir file", entry)
	}
	// Git points a linked worktree's gitdir file into the common git directory's worktrees/ directory,
	// and a main worktree's gitdir file straight at its git directory.
	return filepath.Base(filepath.Dir(filepath.Clean(strings.TrimSpace(gitDir)))) != "worktrees", nil
}

// reedGeometry builds the geometry of l once the caller has told whether l is the prime.
// It takes either answer without a .git entry.
func reedGeometry(l *lymcwd.Location, prime bool) reedengine.Geometry {
	shortname, _ := fabricengine.ReadShortname(fabriclayout.BoltDir(l.HubPath))
	var slug, parent string
	if !prime {
		slug = l.WorktreeName
		parent = parentNameOrEmpty(l, "strands")
	}
	return reedengine.Geometry{
		SpawnOrder:         spawnOrder(l),
		Buttons:            buttonContext(l, prime),
		PaneEnv:            paneEnv(l),
		SocketKey:          reedengine.ServerName(l.HubPath),
		SessionName:        reedengine.SessionName(l.WorktreePath()),
		AnchorPath:         l.AnchorPath(),
		PaneCwd:            l.AnchorPath(),
		WorktreeRoot:       l.WorktreePath(),
		LogsDir:            fabriclayout.HubLogsDir(l.HubPath),
		WorktreeName:       l.WorktreeName,
		HubPath:            l.HubPath,
		NameShortname:      shortname,
		NameSlug:           slug,
		ParentName:         parent,
		PauseRecordPath:    PauseGeometryAs(l, prime).RecordPath,
		DiscoverSignalPath: filepath.Join(fabriclayout.HubScratchDir(l.HubPath), reedengine.DiscoverSignalFileName),
	}
}

// paneEnv returns a closure that loads the variables a strand pane in l's worktree exports, on each call.
func paneEnv(l *lymcwd.Location) func() (map[string]string, error) {
	return func() (map[string]string, error) {
		cfg, err := sessionEnv(l)
		return cfg.Vars, err
	}
}

// EnvEntries returns a closure that loads the variables a strand pane in l's worktree exports, as NAME=value entries.
// It serves a command run outside a strand pane that must see what an agent in one sees.
// The variables are loaded on each call.
func EnvEntries(l *lymcwd.Location) func() ([]string, error) {
	return func() ([]string, error) {
		cfg, err := sessionEnv(l)
		return cfg.Entries(), err
	}
}

// sessionEnv loads the variables an agent session in l's worktree runs with:
// the session settings of the hub's language rows, with the hub's env config module laid over them.
// The module is loaded with this machine's override, and a value it holds wins over a row's of the same name.
// Of two rows that set one name, the earlier of the hub's languages wins.
// A hub whose gate config is not yet written names no row, so it adds no setting.
// A gate config that fails to load is warned about and adds none either.
func sessionEnv(l *lymcwd.Location) (envconfig.Config, error) {
	dirs := fabricengine.ConfigDirs(l)
	env, err := envconfig.LoadConfig(dirs)
	if err != nil {
		return envconfig.Config{}, err
	}
	gate, err := gateslot.LoadConfig(dirs)
	if errors.Is(err, gateslot.ErrConfigAbsent) {
		return env, nil
	}
	if err != nil {
		logger.Warn("hubgeom: could not read the hub's language rows, leaving their session settings out", "error", err)
		return env, nil
	}
	vars := env.Vars
	for _, row := range gate.HubLanguageRows() {
		vars = envconfig.Config{Vars: expandHome(row.Session.Settings)}.Beneath(vars)
	}
	return envconfig.Config{Vars: vars}, nil
}

// expandHome returns a copy of settings in which a value that opens with ~/ is a path under the user's home directory.
// An exported value is read as written, so a program would take the ~ for a directory name.
// An unknown home directory leaves every value as it is.
func expandHome(settings map[string]string) map[string]string {
	expanded := maps.Clone(settings)
	home, err := os.UserHomeDir()
	if err != nil {
		return expanded
	}
	for name, value := range expanded {
		if below, ok := strings.CutPrefix(value, "~/"); ok {
			expanded[name] = filepath.Join(home, below)
		}
	}
	return expanded
}

// BurlerGeometry builds a burlerengine.Geometry for l, passing the resolved Location's paths through untouched.
// WorktreeRoot is l.AnchorPath(), not l.WorktreePath().
// Do not converge the two: a review segment's _lym content is anchor-anchored, as is the commit of it,
// so in a subpath-anchored hub, where the two paths diverge, the change would silently alter behaviour.
// RepoRoot is l.WorktreePath().
// ParentName is the resolved parent's name; an unresolvable parent logs a warning and leaves it empty.
// Shortname is the hub's recorded shortname, and Slug is the worktree name unless the worktree is the prime,
// so the names formed from them match the strand names.
// GuardsAccepted reports whether the gate takes `--guards`.
// Only a hub with a language that takes Go's extras does.
func BurlerGeometry(l *lymcwd.Location) (burlerengine.Geometry, error) {
	prime, err := isPrimeWorktree(l.WorktreePath())
	if err != nil {
		return burlerengine.Geometry{}, err
	}
	return burlerGeometry(l, prime), nil
}

// burlerGeometry builds the geometry of l once the caller has told whether l is the prime.
// It takes either answer without a .git entry.
func burlerGeometry(l *lymcwd.Location, prime bool) burlerengine.Geometry {
	shortname, _ := fabricengine.ReadShortname(fabriclayout.BoltDir(l.HubPath))
	var slug string
	if !prime {
		slug = l.WorktreeName
	}
	return burlerengine.Geometry{
		WorktreeRoot:   l.AnchorPath(),
		AnchorPath:     l.AnchorPath(),
		RepoRoot:       l.WorktreePath(),
		ParentName:     parentNameOrEmpty(l, "burler prompts"),
		Shortname:      shortname,
		Slug:           slug,
		SpecsDir:       fabriclayout.SpecsDir(l.HubPath),
		GuardsAccepted: guardsAccepted(l),
	}
}

// guardsAccepted reports whether the gate of l's hub takes `--guards`.
// Only a hub with a language that takes Go's extras does.
// A hub whose gate config is not yet written, or fails to load, reports false:
// a call without the flag runs in every hub.
func guardsAccepted(l *lymcwd.Location) bool {
	gate, err := gateslot.LoadConfig(fabricengine.ConfigDirs(l))
	if err != nil {
		if !errors.Is(err, gateslot.ErrConfigAbsent) {
			logger.Warn("hubgeom: could not read the hub's gate config; burler fixers are told a gate call without --guards", "error", err)
		}
		return false
	}
	return gate.GoExtras()
}
