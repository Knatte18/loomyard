// cardfixer.go builds the cold fixer that a red `lym gate test --gate card` agent call hands its failure to.
// It holds the hand-off rule and the kit the detached runner drives the fixer through.
// It also holds the store that keeps the fixer's record beside the run.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	// fixerRecordFile is the file in a key directory holding the cold fixer's record, which outlives the spawning run.
	fixerRecordFile = "fixer.json"
	// fixerBodyStencil names the body stencil a card gate's fixer prompt joins behind the shared cold frame.
	fixerBodyStencil = "gatefix-body-card"
	// cardFixerProgram is the program name the card fixer's reply probe signs with.
	cardFixerProgram = "GATE"
	// noEarlierCommits is the earlier-commit list of a task branch that holds no commit of its own beyond its parent branch.
	noEarlierCommits = "none"
	// unreadEarlierCommits is the earlier-commit list when the task branch's commits cannot be read.
	unreadEarlierCommits = "none could be read; `git log` lists the branch's history"
	// shortSHALength is how many characters of a commit's object name the earlier-commit list shows.
	shortSHALength = 12
)

// cardFixerKit is what the detached runner needs to hand a red call to a cold fixer.
type cardFixerKit struct {
	// fixer spawns, waits on and stops the fixer strand.
	fixer gatefixer.Fixer
	// timeout bounds the fixer's run.
	timeout time.Duration
	// worktreeRoot is the worktree the fixer works in, whose tree identity the re-run starts on.
	worktreeRoot string
	// anchorPath is the worktree's anchor, where the fixer's PATTERN directive reads PATTERN.md first.
	anchorPath string
	// stencilsDir is the directory the fixer prompt's stencils are read from.
	stencilsDir string
	// model is the model the fixer runs on, and skills are the language skills it loads.
	model  shuttleengine.ModelChoice
	skills []string
	// engine is the engine model launches on, which the fixer's prompt is rendered for.
	engine string
	// earlierCommits reads the markdown list of the commits the task branch holds beyond its parent branch,
	// so the fixer sees what the plan's earlier cards moved.
	// It reads git on each call, so it is called only when a fixer is spawned.
	earlierCommits func() string
	// format formats the files the fixer left, given the trees before and after it.
	// It reports whether it rewrote any, or left changed a file a program rewrote without being asked.
	// It is nil when the hub turns formatting off.
	format func(ctx context.Context, before, after treeRecord) bool
}

// wallClock is the real time source of a fixer's wait.
type wallClock struct{}

func (wallClock) Now() time.Time        { return time.Now() }
func (wallClock) Sleep(d time.Duration) { time.Sleep(d) }

// flagValues returns the values the call's words give flag, each spelled `--<flag>=<value>`.
// It stops at the `--` that starts the tiers' own arguments.
func flagValues(words []string, flag string) []string {
	prefix := "--" + flag + "="
	var values []string
	for _, word := range words {
		if word == "--" {
			break
		}
		if value, found := strings.CutPrefix(word, prefix); found {
			values = append(values, value)
		}
	}
	return values
}

// handsOff returns the gate key of a request whose red verdict goes to a cold fixer, and true.
// It returns false for a request whose verdict stands.
// A request hands off only when its verb is `test`, its strand's role is no fixer role, and the slug is non-empty.
// It also names a gate key whose `fixer` is non-empty.
// A request with no role, as an older front writes, hands off.
func handsOff(request detachRequest, cfg gateslot.Config, slug string) (string, bool) {
	if request.Verb != verbTest || slug == "" || gatefixer.IsFixerRole(request.Role) {
		return "", false
	}
	keys := flagValues(request.Args, "gate")
	if len(keys) == 0 {
		return "", false
	}
	key := keys[len(keys)-1]
	if cfg.Gates[key].Fixer == "" {
		return "", false
	}
	return key, true
}

// strandRig holds the shuttle runner and reed engine a fixer strand is started, waited on and stopped through.
// It is built over one worktree's geometry.
type strandRig struct {
	runner     *shuttleengine.Runner
	reed       *reedengine.Engine
	engines    shuttleengine.EngineSet
	shuttleCfg shuttleengine.Config
	anchorRoot string
}

// newStrandRig builds the rig over the reed and pause geometry of location's worktree.
func newStrandRig(location *lymcwd.Location) (strandRig, error) {
	dirs := fabricengine.ConfigDirs(location)
	shuttleCfg, err := shuttleengine.LoadConfig(dirs, "shuttle")
	if err != nil {
		return strandRig{}, err
	}
	reedCfg, err := reedengine.LoadConfig(dirs, "reed")
	if err != nil {
		return strandRig{}, err
	}
	reedGeom, err := hubgeom.ReedGeometry(location)
	if err != nil {
		return strandRig{}, err
	}
	pauseGeom, err := hubgeom.PauseGeometry(location)
	if err != nil {
		return strandRig{}, err
	}
	access, err := shuttleengines.Access(shuttleengines.AccessSpec{
		ReedConfig:    reedCfg,
		ReedGeometry:  reedGeom,
		ShuttleConfig: shuttleCfg,
		Dirs:          dirs,
		Worktree:      hubgeom.EngineWorktree(location),
	})
	if err != nil {
		return strandRig{}, err
	}
	runner := access.Runner
	runner.SetPause(pauseGeom)
	runner.SetGateWaits(CallWaitsIn(location.AnchorPath()))
	shedadapters.TrackSessionUsage(runner, location, hubgeom.UsageHistoryPath(location), shuttleengines.RecordReaders(dirs))
	runner.SetReplyProbe(creelcli.AwaitsReplyProbe(location, cardFixerProgram))
	return strandRig{runner: runner, reed: access.Reed, engines: access.Engines, shuttleCfg: shuttleCfg, anchorRoot: reedGeom.AnchorPath}, nil
}

// newCardFixer builds the kit of a request that hands its red verdict to a cold fixer.
// It resolves the worktree from the request's Cwd and loads the gate config.
// It reads the slug from the fabric origin record.
// The kit's fixer is a strand over the worktree's reed geometry, registered under the slug with the gate fixer role.
// Its model is the one the key's `fixer` names, and its timeout is gate.fixer_timeout_min.
// Its stencils and language skills come from the hub.
// Its earlier-commit list holds the task branch's commits beyond its parent branch.
// That list is read when the fixer is spawned.
// The kit formats the files the fixer leaves while `gate.format` is true.
// A call outside a hub, or one whose verdict stands, returns false.
// A config or model that cannot be loaded or resolved is an error.
func newCardFixer(request detachRequest) (cardFixerKit, bool, error) {
	location, inHub, err := resolveHub(request.Cwd)
	if err != nil {
		return cardFixerKit{}, false, err
	}
	if !inHub {
		return cardFixerKit{}, false, nil
	}
	_, _, _, cfg, refusal, _ := loadGate(request.Cwd)
	if refusal != "" {
		return cardFixerKit{}, false, errors.New(refusal)
	}
	slug := originSlug(location)
	key, hands := handsOff(request, cfg, slug)
	if !hands {
		return cardFixerKit{}, false, nil
	}

	dirs := fabricengine.ConfigDirs(location)
	modelSpec, err := modelspec.Parse(cfg.Gates[key].Fixer)
	if err != nil {
		return cardFixerKit{}, false, fmt.Errorf("gate test: the %s gate fixer %q is no model-spec: %w", key, cfg.Gates[key].Fixer, err)
	}
	registry, err := modelspec.LoadRegistry(dirs)
	if err != nil {
		return cardFixerKit{}, false, err
	}
	resolved, err := registry.Resolve(modelSpec)
	if err != nil {
		return cardFixerKit{}, false, fmt.Errorf("gate test: resolve the %s gate fixer's model-spec: %w; way forward: set %s with lym config gate to an alias models.yaml holds, or to \"\" to turn the fixer off", key, err, keyName(gatesKey+"."+key+".fixer"))
	}
	language, err := languageconfig.Load(dirs)
	if err != nil {
		return cardFixerKit{}, false, err
	}
	rig, err := newStrandRig(location)
	if err != nil {
		return cardFixerKit{}, false, err
	}
	fixer := gatefixer.NewStrandFixer(gatefixer.Deps{
		Starter:    rig.runner,
		Stopper:    rig.runner,
		Reed:       rig.reed,
		Engines:    rig.engines,
		ShuttleCfg: rig.shuttleCfg,
		AnchorRoot: rig.anchorRoot,
		Clock:      wallClock{},
		Register:   gatefixer.Registrar(rig.reed, fabriclayout.RunProcDir(location.HubPath), slug, gatefixer.RoleGateFixer),
	})
	model := shuttleengine.NewModelChoice(resolved)
	var format func(ctx context.Context, before, after treeRecord) bool
	if cfg.Format {
		format = func(ctx context.Context, before, after treeRecord) bool {
			return formatFixerEdits(ctx, location.WorktreePath(), gateslot.WaitDir(location.AnchorPath()), before, after)
		}
	}
	return cardFixerKit{
		fixer:          fixer,
		timeout:        cfg.FixerTimeout(),
		worktreeRoot:   location.WorktreePath(),
		anchorPath:     location.AnchorPath(),
		stencilsDir:    fabriclayout.StencilsDir(location.HubPath),
		model:          model,
		skills:         language.Skills,
		engine:         rig.engines.EngineName(model),
		earlierCommits: func() string { return earlierCommitList(location) },
		format:         format,
	}, true, nil
}

// earlierCommitList renders the commits location's task branch holds beyond its parent branch as a markdown list.
// A branch whose commits cannot be read is logged and renders unreadEarlierCommits, so the fixer still starts.
func earlierCommitList(location *lymcwd.Location) string {
	origin, _, err := fabricengine.ReadOrigin(location)
	var line []fabricengine.LineCommit
	if err == nil {
		line, err = fabricengine.BeamLineCommits(location, origin.ParentBranch)
	}
	if err != nil {
		logger.Warn("gate test: could not list the task branch's earlier commits for the card fixer", "cause", err)
		return unreadEarlierCommits
	}
	return renderEarlierCommits(line)
}

// renderEarlierCommits renders line as a markdown list in line's order.
// Each item is a commit's object name cut to shortSHALength characters, and its subject.
// It leaves out a commit that changes only the pair's records.
// It renders noEarlierCommits when no commit is left.
func renderEarlierCommits(line []fabricengine.LineCommit) string {
	var items []string
	for _, commit := range line {
		if commit.RecordsOnly {
			continue
		}
		subject, _, _ := strings.Cut(commit.Message, "\n")
		items = append(items, fmt.Sprintf("- `%s` %s", commit.SHA[:min(shortSHALength, len(commit.SHA))], subject))
	}
	if len(items) == 0 {
		return noEarlierCommits
	}
	return strings.Join(items, "\n")
}

// newFixerStopper builds the strand stop over request's worktree's reed geometry alone.
// It needs no fixer setting, so a live fixer an earlier run left stays stoppable.
// That holds when the key's `fixer` was emptied since, or the kit cannot be built.
func newFixerStopper(request detachRequest) (func(guid string) error, error) {
	location, inHub, err := resolveHub(request.Cwd)
	if err != nil {
		return nil, err
	}
	if !inHub {
		return nil, fmt.Errorf("gate test: %s is in no hub, so no fixer strand can be stopped from there", request.Cwd)
	}
	rig, err := newStrandRig(location)
	if err != nil {
		return nil, err
	}
	return rig.runner.StopStrand, nil
}

// keyFixerStore is a gatefixer.Store over fixer.json in a key directory, the parent of the run directory.
// The record of a live fixer outlives the run that spawned it.
// It holds one record, replaced by the next spawn once the earlier one is terminal; writes go through internal/state.
type keyFixerStore struct {
	dir string
}

func (s keyFixerStore) path() string {
	return filepath.Join(s.dir, fixerRecordFile)
}

// Live returns the record while it has no terminal status, and nil otherwise.
func (s keyFixerStore) Live() (*gatefixer.Record, error) {
	record, found, err := state.ReadJSON[gatefixer.Record](s.path(), s.path()+".lock")
	if err != nil {
		return nil, fmt.Errorf("gate: read the fixer record %s: %w", s.path(), err)
	}
	if !found || record.Status != "" {
		return nil, nil
	}
	return &record, nil
}

// Save replaces the stored record with rec.
func (s keyFixerStore) Save(rec *gatefixer.Record) error {
	if err := state.WriteJSON(s.path(), s.path()+".lock", *rec); err != nil {
		return fmt.Errorf("gate: write the fixer record %s: %w", s.path(), err)
	}
	return nil
}

// markTerminal gives the stored record the status and dead reason, leaving its other fields as they are.
func (s keyFixerStore) markTerminal(status, deadReason string) error {
	err := state.UpdateJSON(s.path(), s.path()+".lock", func(current gatefixer.Record, found bool) (gatefixer.Record, error) {
		if !found {
			return current, fmt.Errorf("no fixer record to mark %s", status)
		}
		current.Status = status
		current.DeadReason = deadReason
		return current, nil
	})
	if err != nil {
		return fmt.Errorf("gate: mark the fixer record %s: %w", s.path(), err)
	}
	return nil
}
