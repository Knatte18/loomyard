// gate.go installs the process-wide network gate for a lym process that runs in a hub.
// It also builds the gate a pass run inside its host's process carries on its context.

package tendercli

import (
	"context"
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/loomyard/internal/proc"
)

// DetachedChild describes the hidden flags a detached child process was spawned with.
// They decide how the child's network gate behaves.
// The zero value is an ordinary process.
type DetachedChild struct {
	// Deferrable marks a detached push or board-sync child whose gate defers under a pause instead of waiting.
	Deferrable bool
	// ParentLocked marks a push child spawned while a parent lock record named its slug.
	ParentLocked bool
	// HubScope marks a board-sync child, held only by a hub entry whichever worktree spawned it.
	HubScope bool
}

// InstallNetworkGate installs the pause gate that holds the process's network git and GitHub calls during a pause.
// Only a run's own process is held; any other process runs an operator's verb, and its gate lets every live entry pass.
// A run's own process is a run command, a lym process a run command started, or a detached child.
// An agent of a strand other than an orch is one too.
// A run command marks the process environment, so every lym process it starts is held too.
// The hub is the one the context's working directory resolves to; outside a hub nothing is installed.
// A git worktree nested in a repository without a board-level _lym is outside a hub,
// so no in-flight marker is written under a path guessed from its parent.
// The gate is told the process's strand name, pid and start time.
// Its in-flight markers tell a live process from a dead one,
// and the gate reads whether a live parent lock record names the slug it is asked about.
// A nil pauseSlug takes the slug from the working directory's worktree.
// A non-nil pauseSlug is the slug the process is held under, empty for the prime's,
// and the working directory is resolved as a worktree root.
// A detached push child starts in the hub's board worktree, which says nothing of the pair it serves.
// The gated resolution refuses that worktree on a hub with a subpath anchor.
// With child.HubScope set and a nil pauseSlug, the process is held under the empty slug and resolved the same way.
// Only a hub entry holds such a process.
// A child that is Deferrable and not ParentLocked defers under a pause instead of waiting.
// A ParentLocked child lets its own slug's owner entry pass.
// The parent lock it was spawned under makes it the process that must finish the run's push.
func InstallNetworkGate(ctx context.Context, pauseSlug *string, child DetachedChild, runCommand bool) {
	if runCommand {
		// The key is a valid constant, so Setenv cannot fail.
		_ = os.Setenv(pauserecord.RunProcessEnv, pauserecord.RunProcessMarked)
	}
	if pauseSlug == nil && child.HubScope {
		hubSlug := ""
		pauseSlug = &hubSlug
	}
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return
	}
	var location *lymcwd.Location
	if pauseSlug == nil {
		location, err = lymcwd.Resolve(cwd)
	} else {
		location, err = lymcwd.ResolveWorktree(cwd)
	}
	if err != nil || !preflight.BoardLymPresent(location) {
		return
	}
	geometry, err := hubgeom.PauseGeometry(location)
	if err != nil {
		return
	}
	if pauseSlug != nil {
		geometry.Slug = *pauseSlug
	}
	strand := os.Getenv(agentname.StrandNameEnv)
	gate := processGate(location, geometry, strand)
	gate.ExemptAll = !heldByPause(child, strand)
	gate.Defer = child.Deferrable && !child.ParentLocked
	pauserecord.InstallGate(gate)
}

// PassGate returns the network gate of a pass of slug's run that a host runs inside its own process.
// The gate is built over the prime location, and the pass carries it on its context.
// A pause then holds the network calls made under that context under slug's pause entry, as for a run's own process.
// The host's own calls stay as they are, whatever gate the host installed.
// It reports false outside a hub with a board-level _lym, where nothing is held.
func PassGate(prime *lymcwd.Location, slug string) (pauserecord.Gate, bool) {
	if !preflight.BoardLymPresent(prime) {
		return pauserecord.Gate{}, false
	}
	geometry, err := hubgeom.PauseGeometry(prime)
	if err != nil {
		return pauserecord.Gate{}, false
	}
	geometry.Slug = slug
	return processGate(prime, geometry, ""), true
}

// processGate returns a gate of this process over geometry, in the hub of location, for the named strand.
// It holds under every live entry: it carries no exemption and does not defer.
// It reads whether a live parent lock record names the slug it is asked about.
// It writes its held line to stderr and the log.
func processGate(location *lymcwd.Location, geometry pauserecord.Geometry, strand string) pauserecord.Gate {
	pid := os.Getpid()
	startTime, _ := proc.StartTime(pid)
	locks := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoltDir(location.HubPath))}
	return pauserecord.Gate{
		Geometry:  geometry,
		Strand:    strand,
		PID:       pid,
		StartTime: startTime,
		HoldsParentLock: func(slug string) bool {
			held, err := locks.HeldBy(slug)
			if err != nil {
				logger.Warn("tendercli: the parent locks cannot be listed, so the gate reads none held", "error", err)
				return false
			}
			return held
		},
		Notify: func(line string) {
			fmt.Fprintln(os.Stderr, line)
			logger.Info("tendercli: a network call is held by a pause", "line", line)
		},
	}
}

// heldByPause reports whether a pause holds the network calls of this process, which is a run's own process.
// That is a detached child, a process whose environment carries the run-process mark,
// or an agent of the named strand when the strand is no orch.
// A strand name that does not parse is held.
// Every other process runs an operator's verb, which a pause never holds.
func heldByPause(child DetachedChild, strand string) bool {
	if child != (DetachedChild{}) || os.Getenv(pauserecord.RunProcessEnv) != "" {
		return true
	}
	if strand == "" {
		return false
	}
	name, err := agentname.Parse(strand)
	return err != nil || !agentname.MatchesRole(name.Role, agentname.RoleOrch)
}
