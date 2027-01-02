// runner.go holds Runner: its constructors, the checks on the paths it is told, and the setters for its optional parts.

package shuttleengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// Runner is the provider-invariant run loop: it drives its set's engines over the file contract through the ReedOps seam.
// A caller constructs one Runner per (reed, engines, anchorPath, worktreeRoot, paneCwd, cfg) combination.
// It calls Start/Run for every agent spawn.
// Runner is told its anchor path, worktree root, and pane cwd as plain strings and derives none of them;
// populating all three with usable absolute paths is the caller's obligation.
type Runner struct {
	reed ReedOps
	// engines is the set of engines the runner can drive.
	engines      EngineSet
	anchorPath   string
	worktreeRoot string
	// paneCwd is the pane's own process cwd.
	// The provider's transcript directory is derived from it.
	// A hub runner's pane runs at the anchor, so its paneCwd is a copy of anchorPath.
	// A standalone runner's pane runs at the worktree root, outside its anchor, so its paneCwd is told explicitly.
	paneCwd string
	cfg     Config
	// toldErr is the verdict on the told paths and the default engine.
	// Every public entry point returns it, since the constructors cannot fail.
	toldErr error
	// clock is the time source of the runs this Runner starts or attaches.
	// A test controls an attached run's reconstructed deadline only through this field.
	clock Clock
	// notifier receives each notice line an autonomous run or a held start owes its parent.
	// Nil, the default, holds silently.
	notifier func(line string) error
	// lymBinary resolves the lym binary a notice's attach command names; nil, the default, means the running one.
	lymBinary func() (string, error)
	// sessionEnd receives the report of each ended session; nil, the default, calls nothing.
	sessionEnd func(SessionEnd)
	// launchEstimate tells how long a fresh launch's session is expected to run; nil, the default, tells nothing.
	launchEstimate func(Spec) time.Duration
	// replyProbe reports whether a strand awaits the reply to a question it asked; nil, the default, holds no turn end.
	replyProbe func(strand string) (bool, error)
	// pause is the pause geometry the runner was told, the zero value when it was told none and reads no record.
	pause pauserecord.Geometry
	// gateWaits reads the spans in which a run's session waited on a gate call of its own; nil, the default, reads none.
	gateWaits gateWaitReader
	// skillFilter narrows the skills a spec adds to its role's own; nil, the default, keeps them all.
	skillFilter func(skills []string) []string
	// step is the shed step the runner's process runs, nil when it was told none; each run's record holds a copy.
	step *StepTie
	// tents settles the worktree for agents in tents; nil, the default, starts none in one.
	tents Tents
	// holds keeps one turn-start hold per strand guid, so repeated probes of a strand share one; holdsMu guards it.
	holdsMu sync.Mutex
	holds   map[string]*turnStartHold
	// activityFailures keeps one operator-activity failure episode per strand guid, shared by every send and probe.
	activityFailures logger.EpisodeSet
	// coverageReadWarned is the last pause record error, and statusReadWarned the last reed status error, a send warned of.
	// A persistent error warns once; pauseWarnMu guards both.
	pauseWarnMu        sync.Mutex
	coverageReadWarned string
	statusReadWarned   string
}

// holdFor returns the turn-start hold the runner keeps for the strand guid, creating it on first use.
func (r *Runner) holdFor(guid string) *turnStartHold {
	r.holdsMu.Lock()
	defer r.holdsMu.Unlock()
	if r.holds == nil {
		r.holds = make(map[string]*turnStartHold)
	}
	hold, ok := r.holds[guid]
	if !ok {
		hold = &turnStartHold{}
		r.holds[guid] = hold
	}
	return hold
}

// SetNotifier sets the function that receives one notice line for each held turn end of an autonomous run.
// It also receives one for a skill-load turn held on a lasting API error, and for a prompt still busy at its last send.
// So it does for the first refusal of the turn sent again after a usage limit's reset, or of a held skill load.
// A nil notify, the default, holds silently; a notify error is logged and never ends the run.
func (r *Runner) SetNotifier(notify func(line string) error) {
	r.notifier = notify
}

// SetReplyProbe sets the probe that reports whether a run's strand awaits the reply to a question it asked.
// A turn end that would end the run, or start its gate's evaluation, is held while the probe answers true,
// so the reply reaches a live session instead of a finished run.
// A nil probe, the default, holds no turn end.
func (r *Runner) SetReplyProbe(probe func(strand string) (bool, error)) {
	r.replyProbe = probe
}

// HasReplyProbe reports whether the runner was told a reply probe.
func (r *Runner) HasReplyProbe() bool {
	return r.replyProbe != nil
}

// SetPause tells the runner the pause geometry it reads, so a run start waits while a pause covers the geometry's slug,
// and a run skips its deadline and notices while covered.
// A send into a session the geometry shows as covered is refused with ErrPaused.
// A runner never told one reads no record.
func (r *Runner) SetPause(geom pauserecord.Geometry) {
	r.pause = geom
}

// PauseGeometry returns the pause geometry the runner was told, the zero value when none.
func (r *Runner) PauseGeometry() pauserecord.Geometry {
	return r.pause
}

// SetClock sets the time source of the runs this Runner starts or attaches.
// It is the time seam for replaying a run.
// Every deadline and every sleep of those runs comes from c, so a replaying clock skips real sleeping.
// A run takes the clock when it is started or attached, so a later call never changes a run in flight;
// a new Runner has the real clock.
func (r *Runner) SetClock(c Clock) {
	r.clock = c
}

// NewRunner returns a Runner that starts runs against reed and the engines of the set.
// It is scoped to anchorPath, worktreeRoot, and the tuning knobs of cfg.
// The caller must populate anchorPath and worktreeRoot with usable absolute paths; neither is derived.
// The pane's process cwd is anchorPath: in the hub geometry the pane runs at the anchor.
// This constructor does not serve the standalone shape:
// that shape has its pane at the worktree root and its anchor outside it.
// An anchor below the worktree root makes every session started refuse a shell write into the root's lym directories.
func NewRunner(reed ReedOps, engines EngineSet, anchorPath, worktreeRoot string, cfg Config) *Runner {
	_, engineErr := engines.Lookup("")
	return &Runner{
		reed:         reed,
		engines:      engines,
		anchorPath:   anchorPath,
		worktreeRoot: worktreeRoot,
		paneCwd:      anchorPath,
		cfg:          cfg.withStrayLymDirs(anchorPath, worktreeRoot),
		toldErr:      errors.Join(validateToldPaths(anchorPath, worktreeRoot), engineErr),
		clock:        realClock{},
	}
}

// NewDetachedRunner returns a Runner for the standalone geometry.
// Its anchor sits deliberately outside its worktree root, the geometry's real shape.
// It is only for a standalone CLI's own wiring:
// building a Runner over any other detached pair violates the plan, so do not copy that wiring.
// paneCwd is told explicitly, since the pane runs at the worktree root rather than at the anchor.
// The anchor and the worktree root must be disjoint.
// Do not swap anchorPath and worktreeRoot: a swap of two disjoint directories goes undetected.
func NewDetachedRunner(reed ReedOps, engines EngineSet, anchorPath, worktreeRoot, paneCwd string, cfg Config) *Runner {
	_, engineErr := engines.Lookup("")
	return &Runner{
		reed:         reed,
		engines:      engines,
		anchorPath:   anchorPath,
		worktreeRoot: worktreeRoot,
		paneCwd:      paneCwd,
		cfg:          cfg,
		toldErr:      errors.Join(validateDetachedToldPaths(anchorPath, worktreeRoot, paneCwd), engineErr),
		clock:        realClock{},
	}
}

// validateDetachedToldPaths reports an error unless the told triple can be used by a detached runner.
//
// Every path must be non-empty and absolute.
// The anchor and the worktree root must be disjoint: neither may equal the other or lie beneath it.
// paneCwd has no relational requirement against the other two paths.
// It equals the anchor under hub geometry and the worktree root under standalone geometry,
// so any relation worth asserting would fail in one of the two modes.
func validateDetachedToldPaths(anchorPath, worktreeRoot, paneCwd string) error {
	if anchorPath == "" || worktreeRoot == "" || paneCwd == "" {
		return fmt.Errorf("shuttle: NewDetachedRunner was told an empty path (anchorPath %q, worktreeRoot %q, paneCwd %q); all three are required and none is derived", anchorPath, worktreeRoot, paneCwd)
	}
	if !filepath.IsAbs(anchorPath) || !filepath.IsAbs(worktreeRoot) || !filepath.IsAbs(paneCwd) {
		return fmt.Errorf("shuttle: NewDetachedRunner was told a relative path (anchorPath %q, worktreeRoot %q, paneCwd %q): a relative value does not fail, it silently resolves the run directory, reed's state lookup, and the fork audit's transcript directory against whatever working directory the caller happens to have", anchorPath, worktreeRoot, paneCwd)
	}
	if anchorPath == worktreeRoot {
		return fmt.Errorf("shuttle: NewDetachedRunner was told an anchor path %q equal to its worktree root: the two are supposed to be disjoint under standalone geometry, so an equal pair is most likely a root-anchored hub geometry handed to the wrong constructor", anchorPath)
	}
	if rel, err := filepath.Rel(worktreeRoot, anchorPath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("shuttle: NewDetachedRunner was told an anchor path %q inside its worktree root %q: the two are supposed to be disjoint under standalone geometry, so an anchor inside the worktree is most likely a subpath-anchored hub geometry handed to the wrong constructor", anchorPath, worktreeRoot)
	}
	if rel, err := filepath.Rel(anchorPath, worktreeRoot); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("shuttle: NewDetachedRunner was told a worktree root %q inside its anchor path %q: the two are supposed to be disjoint under standalone geometry", worktreeRoot, anchorPath)
	}
	return nil
}

// validateToldPaths reports an error unless the told pair is one this package can spend.
//
// Both paths must be non-empty and absolute, since an empty or relative value succeeds against the wrong tree.
// anchorPath must be worktreeRoot or a directory beneath it.
// Hub geometry always satisfies that, and equality covers a worktree anchored at its own root.
// The requirement is the swap detector rather than a geometric preference:
// the two parameters share a type, so a swap compiles;
// in a subpath-anchored worktree it silently puts both somewhere real but wrong.
// anchorPath sites the run-dir root (.lym is the anchor-side sibling of _lym) and reed.json;
// worktreeRoot is what a relative OutputFiles entry resolves against.
func validateToldPaths(anchorPath, worktreeRoot string) error {
	if anchorPath == "" || worktreeRoot == "" {
		return fmt.Errorf("shuttle: NewRunner was told an empty path (anchorPath %q, worktreeRoot %q); both are required and neither is derived", anchorPath, worktreeRoot)
	}
	if !filepath.IsAbs(anchorPath) || !filepath.IsAbs(worktreeRoot) {
		return fmt.Errorf("shuttle: NewRunner was told a relative path (anchorPath %q, worktreeRoot %q): a relative value does not fail, it silently resolves the run directory, reed's state lookup, and the fork audit's transcript directory against whatever working directory the caller happens to have", anchorPath, worktreeRoot)
	}
	rel, err := filepath.Rel(worktreeRoot, anchorPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("shuttle: NewRunner was told an anchor path %q outside its worktree root %q: the anchor is always the worktree root or a subdirectory of it, so this pair is most likely swapped — anchorPath sites the run directory, reed's state lookup, and the fork audit's workdir, while worktreeRoot only resolves relative output files", anchorPath, worktreeRoot)
	}
	return nil
}
