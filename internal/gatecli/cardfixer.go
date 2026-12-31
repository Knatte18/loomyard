// cardfixer.go holds the cold fixer for a red card gate:
// its hand-off rule, the kit that starts it, and the store of its record beside the run.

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
	"github.com/Knatte18/loomyard/internal/langtable"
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
	// fixerBodyStencil names the body stencil of a card gate's fixer prompt.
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

// cardFixerKit is what a red card gate call needs to start a cold fixer.
type cardFixerKit struct {
	// fixer spawns, waits on and stops the fixer strand.
	fixer gatefixer.Fixer
	// timeout bounds the fixer's run.
	timeout time.Duration
	// worktreeRoot is the worktree the fixer works in.
	worktreeRoot string
	// anchorPath is the path of the worktree's anchor.
	anchorPath string
	// stencilsDir is the directory holding the fixer prompt's stencils.
	stencilsDir string
	// model is the model the fixer runs on, and skills are the language skills for the fixer.
	model  shuttleengine.ModelChoice
	skills []string
	// engine is the engine that `model` launches on.
	engine string
	// earlierCommits reads the markdown list of the commits the task branch holds beyond its parent branch,
	// so the fixer sees what the plan's earlier cards moved.
	// It reads git on each call, so it is called only when a fixer is spawned.
	earlierCommits func() string
	// content reads what the worktree holds now.
	content func() (worktreeContent, error)
	// format formats the files the fixer left, given the trees before and after it.
	// It reports whether it rewrote any, or left changed a file a program rewrote without being asked.
	// It is nil when the hub turns formatting off.
	format func(ctx context.Context, before, after treeRecord) bool
}

// wallClock is the real time source of a fixer's wait.
type wallClock struct{}

// Now returns the current time.
func (wallClock) Now() time.Time { return time.Now() }

// Sleep pauses for d.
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
// A request hands off only when its verb is `test`, its strand's role is no fixer role, the slug is non-empty,
// and its gate key's `fixer` is non-empty.
// A request with no role hands off.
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

// strandRig holds its `runner` and `reed`, through which a fixer strand is started, waited on and stopped.
// It is built over one worktree's geometry.
type strandRig struct {
	runner     *shuttleengine.Runner
	reed       *reedengine.Engine
	engines    shuttleengine.EngineSet
	shuttleCfg shuttleengine.Config
	anchorRoot string
}

// newStrandRig builds the rig over the reed and pause geometry of location's worktree.
// A session it starts takes the language skills of those of languages the worktree's task touches.
func newStrandRig(location *lymcwd.Location, languages langtable.Table) (strandRig, error) {
	access, err := hubgeom.NewPausingReedAccess(location)
	if err != nil {
		return strandRig{}, err
	}
	runner := access.Runner
	runner.SetSkillFilter(hubgeom.TaskSkills(location, languages))
	runner.SetGateWaits(CallWaitsIn(location))
	shedadapters.TrackSessionUsage(runner, location, hubgeom.UsageHistoryPath(location), shuttleengines.RecordReaders(fabricengine.ConfigDirs(location)))
	runner.SetReplyProbe(creelcli.AwaitsReplyProbe(location, cardFixerProgram))
	return strandRig{
		runner:     runner,
		reed:       access.Reed,
		engines:    access.Engines,
		shuttleCfg: access.ShuttleConfig,
		anchorRoot: access.ReedGeometry.AnchorPath,
	}, nil
}

// newCardFixer returns the kit that hands request's red verdict to a cold fixer, and true.
// It returns false when request is outside a hub or its verdict stands.
// The kit's model is the one the gate key's fixer setting names,
// and its timeout is gate.fixer_timeout_min.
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
	rig, err := newStrandRig(location, cfg.Languages)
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
		tent, err := hubgeom.GateTent(location)
		if err != nil {
			return cardFixerKit{}, false, err
		}
		format = func(ctx context.Context, before, after treeRecord) bool {
			return formatFixerEdits(ctx, tent, location.WorktreePath(), gateslot.WaitDir(location.AnchorPath()), before, after)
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
		content:        func() (worktreeContent, error) { return readWorktreeContent(location.WorktreePath()) },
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
// It needs neither the key's `fixer` setting nor a `cardFixerKit`, so a live fixer an earlier run left stays stoppable.
func newFixerStopper(request detachRequest) (func(guid string) error, error) {
	location, inHub, err := resolveHub(request.Cwd)
	if err != nil {
		return nil, err
	}
	if !inHub {
		return nil, fmt.Errorf("gate test: %s is in no hub, so no fixer strand can be stopped from there", request.Cwd)
	}
	// The rig only stops strands, so it needs no language to narrow skills by.
	rig, err := newStrandRig(location, langtable.Table{})
	if err != nil {
		return nil, err
	}
	return rig.runner.StopStrand, nil
}

// keyFixerStore keeps a key's fixer record as `fixer.json` in a key directory, the parent of the run directory.
// The record of a live fixer outlives the run that spawned it.
// It holds one record; a spawn replaces it only once that record is terminal.
type keyFixerStore struct {
	dir string
}

// path returns the record's file in the key directory.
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

// Discard marks the stored record dead when it is the live record of guid.
func (s keyFixerStore) Discard(guid string) error {
	live, err := s.Live()
	if err != nil || live == nil || live.StrandGUID != guid {
		return err
	}
	return s.markTerminal(gatefixer.StatusDead, gatefixer.DeadReasonDied)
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
