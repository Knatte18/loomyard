// gatefixer.go wires Env.GateFixer for the Darn-Write, Plan-Write and Discussion-Write rows and Weave's guard pass:
// the seam that wraps a row's gate with a cold fixer; the visit directory that keys a row's fixer records;
// and the launch of each fixer's prompt, model and skills.

package loomcli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	// legacyGateFixerDirName is the directory under a run's scratch directory.
	// Earlier builds kept the row fixers' records there.
	legacyGateFixerDirName = "gatefix"
	// darnWriteGateKey is the gate.yaml key a Darn-Write row's verify gate runs, and so the call its fixer re-runs.
	darnWriteGateKey = "darn-write"
	// Plan self-checks a Plan-Write fixer re-runs; the lens-review variant serves a gate that also demands it.
	planCheckCommand           = "lym loom validate-plan"
	planLensReviewCheckCommand = "lym loom validate-plan --lens-review"
	// discussionCheckCommand is the discussion self-check a Discussion-Write fixer re-runs.
	discussionCheckCommand = "lym loom validate-discussion"
	// discussionWriteEngine is the engine of the Discussion-Write row, whose discussion gate element carries a fixer.
	discussionWriteEngine = "DiscussionWrite"
	// Gate elements that carry a fixer.
	// guardsGateEntry is the Weave row's element whose fixer clears the guard pass alone.
	darnGateEntry       = "verify"
	planGateEntry       = "plan"
	discussionGateEntry = "discussion"
	guardsGateEntry     = "guards"
)

// guardsNoteFormat opens the report of a fixer that a guard pass failure spawns; %s is the guard pass's agent gate call.
// The body's own gate call does not run the guard tests, so the fixer is told the call that does.
const guardsNoteFormat = "These failures are the guard pass's, which the row's own gate call does not run. " +
	"Re-run them with `%s` first, and fix what that call still reports of them. " +
	"Then run the row's own gate call as this prompt says, so a guard fix that breaks the diff's own packages is caught before the gate judges the fixer's tree.\n\n"

// gateFixerInputs is every told value the row fixers' wrap and launch read.
type gateFixerInputs struct {
	// pairSlug is the worktree's pair slug, empty on the prime and outside a hub, where no fixer runs.
	pairSlug string
	// runProcDir is the hub's directory of run process owner records.
	runProcDir string

	starter    gatefixer.Starter
	stopper    gatefixer.Stopper
	reed       shuttleengine.ReedOps
	engines    gatefixer.Engines
	shuttleCfg shuttleengine.Config
	anchorRoot string

	registry modelspec.Registry
	gate     gateslot.Config

	stencilsDir    string
	repoRoot       string
	languageSkills []string
	parentName     string
	frictionDir    string

	// fixerRecordsDir is the kept directory's row gate fixer subdirectory, which the run's archive keeps.
	fixerRecordsDir string
	// legacyRecordsDir is where earlier builds kept those records, under the run's scratch directory.
	legacyRecordsDir string
	// statusPath and statusLockPath locate the run's status file, which keys a row visit.
	statusPath     string
	statusLockPath string

	// patternRecordPath is the record whose declared PATTERN changes the prompt renders, empty for a run that declares none.
	patternRecordPath string

	// The paths below are the ones the body stencils name.
	worktreeRoot       string
	decisionRecordPath string
	supportLogPath     string
	relevantPath       string
	planDir            string
	lensReviewPath     string
	// landingDir holds the change description, which the Darn-Write fixer edits.
	landingDir string
}

// gateFixerBody is one fixer body: the stencil joined behind the shared frame.
// It also holds the segment color of the session and the function that fills the markers.
type gateFixerBody struct {
	stencil string
	segment segmentcolor.Segment
	values  func(in gateFixerInputs, req shedrecipe.GateFixerRequest) (map[string]string, error)
	// patternChanges reads the declared PATTERN changes of the record at recordPath.
	// It accepts a malformed section only for a fixer whose job is to mend that record.
	patternChanges func(recordPath string) ([]string, error)
	// folder returns the folder of records the fixer edits; nil for a fixer of code alone.
	folder func(in gateFixerInputs) string
}

// gateFixerBodies maps the gate entry that carries a fixer to its body.
var gateFixerBodies = map[string]gateFixerBody{
	darnGateEntry: {"gatefix-body-darn", segmentcolor.Darn, darnFixerValues, discussionparser.DeclaredPatternChanges,
		func(in gateFixerInputs) string { return in.landingDir }},
	planGateEntry: {"gatefix-body-plan", segmentcolor.Plan, planFixerValues, discussionparser.DeclaredPatternChanges,
		func(in gateFixerInputs) string { return in.planDir }},
	discussionGateEntry: {"gatefix-body-discussion", segmentcolor.Discussion, discussionFixerValues, discussionparser.DraftPatternChanges,
		func(in gateFixerInputs) string { return filepath.Dir(in.decisionRecordPath) }},
	guardsGateEntry: {"gatefix-body-guards", segmentcolor.Weaver, guardsFixerValues, discussionparser.DeclaredPatternChanges, nil},
}

// darnFixerValues returns the values that fill the markers of the Darn-Write fixer's body.
func darnFixerValues(in gateFixerInputs, _ shedrecipe.GateFixerRequest) (map[string]string, error) {
	fixGate, err := in.gate.AgentGateCall(darnWriteGateKey)
	if err != nil {
		return nil, fmt.Errorf("loomcli: render the Darn-Write fixer's gate call: %w", err)
	}
	return map[string]string{
		"fix_gate":             fixGate,
		"worktree_root":        in.worktreeRoot,
		"decision_record_path": in.decisionRecordPath,
	}, nil
}

// planFixerValues returns the values that fill the markers of the Plan-Write fixer's body.
// The self-check they name demands the lens review when req.Forked is set.
func planFixerValues(in gateFixerInputs, req shedrecipe.GateFixerRequest) (map[string]string, error) {
	recheck := planCheckCommand
	if req.Forked {
		recheck = planLensReviewCheckCommand
	}
	return map[string]string{
		"plan_dir":         in.planDir,
		"lens_review_path": in.lensReviewPath,
		"recheck_command":  recheck,
	}, nil
}

// guardsFixerValues returns the values that fill the markers of the guard pass fixer's body.
func guardsFixerValues(in gateFixerInputs, req shedrecipe.GateFixerRequest) (map[string]string, error) {
	guardsGate, err := in.gate.AgentGateCall(req.GuardsKey)
	if err != nil {
		return nil, fmt.Errorf("loomcli: render the %s guard pass's gate call: %w", req.Row, err)
	}
	return map[string]string{
		"guards_gate":          guardsGate,
		"worktree_root":        in.worktreeRoot,
		"decision_record_path": in.decisionRecordPath,
	}, nil
}

// discussionFixerValues returns the values that fill the markers of the Discussion-Write fixer's body.
func discussionFixerValues(in gateFixerInputs, _ shedrecipe.GateFixerRequest) (map[string]string, error) {
	return map[string]string{
		"decision_record_path": in.decisionRecordPath,
		"support_log_path":     in.supportLogPath,
		"relevant_path":        in.relevantPath,
		"recheck_command":      discussionCheckCommand,
	}, nil
}

// wallClock is the real time source of a fixer's wait.
type wallClock struct{}

func (wallClock) Now() time.Time        { return time.Now() }
func (wallClock) Sleep(d time.Duration) { time.Sleep(d) }

// pairSlugOf returns location's worktree name when the fabric origin record names it.
// It returns "" on the prime and outside a hub.
func pairSlugOf(location *lymcwd.Location) (string, error) {
	_, found, err := fabricengine.ReadOrigin(location)
	if err != nil {
		return "", fmt.Errorf("loomcli: read the fabric origin record: %w", err)
	}
	if !found {
		return "", nil
	}
	return location.WorktreeName, nil
}

// writerFixerOn reports whether a cold fixer, not the writer's validator loop,
// clears the gate element gate of the row running engine in recipe.
// It holds when the worktree has a pair slug and the element names a fixer setting that holds a non-empty value.
func writerFixerOn(recipe, engine, gate string, setting func(module, key string) (any, error), pairSlug string) (bool, error) {
	if pairSlug == "" {
		return false, nil
	}
	reference, err := loomrecipe.GateFixerSetting(recipe, engine, gate)
	if err != nil {
		return false, err
	}
	if reference == "" {
		return false, nil
	}
	module, key, dotted := strings.Cut(reference, ".")
	if !dotted || module == "" || key == "" {
		return false, fmt.Errorf("loomcli: the %s gate fixer names %q, which is not a <module>.<key> setting", gate, reference)
	}
	value, err := setting(module, key)
	if err != nil {
		return false, fmt.Errorf("loomcli: read the %s gate fixer setting %s: %w", gate, reference, err)
	}
	text, isString := value.(string)
	if !isString {
		return false, fmt.Errorf("loomcli: the %s gate fixer setting %s holds %v, want a model-spec string", gate, reference, value)
	}
	return text != "", nil
}

// gateFixerRecordsDir returns the directory of l's worktree anchor where the row gate fixer records are kept.
// The run's archive keeps it, so the records outlive the worktree.
func gateFixerRecordsDir(l *lymcwd.Location) string {
	return filepath.Join(l.AnchorPath(), shedrun.KeptGateFixerDirRel())
}

// rowVisitDir returns the directory the fixer records of one visit to row live in:
// `<fixerRecordsDir>/<row>-<history length>-<newest entry's repeat count>`.
// A crash re-step, and a resume that appended no history entry, keep the directory;
// a goto, a resume of a halt that appended an entry, and a fresh entry into the row get a new one.
// A visit directory that an earlier build left under legacyRecordsDir stays in use for that visit.
// The run's archive does not keep it.
// Its records name paths inside it, which a fixer that build left running still writes to.
func rowVisitDir(fixerRecordsDir, legacyRecordsDir, statusPath, statusLockPath, row string) (string, error) {
	status, found, err := state.ReadJSON[shedengine.Status](statusPath, statusLockPath)
	if err != nil {
		return "", fmt.Errorf("loomcli: read the run status %s to key the %s fixer directory: %w", statusPath, row, err)
	}
	if !found {
		return "", fmt.Errorf("loomcli: the run status %s is missing, so the %s fixer directory cannot be keyed; way forward: step the run again once its status file exists", statusPath, row)
	}
	repeats := 0
	if n := len(status.History); n > 0 {
		repeats = status.History[n-1].Repeats
	}
	name := gatefixer.VisitDirName(row, len(status.History), repeats)
	legacy := filepath.Join(legacyRecordsDir, name)
	if _, err := os.Stat(legacy); err == nil {
		return legacy, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("loomcli: stat the earlier fixer directory %s: %w", legacy, err)
	}
	return filepath.Join(fixerRecordsDir, name), nil
}

// gateFixerSeam returns the Env.GateFixer seam over in.
// With no pair slug it returns the request's spec unchanged:
// a row on the prime or outside a hub spawns no fixer, and its gate failure reaches the writer.
// Otherwise it returns the spec wrapped so a failure at the entry goes to a cold fixer.
func gateFixerSeam(in gateFixerInputs) func(shedrecipe.GateFixerRequest) (shuttleengine.GateSpec, error) {
	return func(req shedrecipe.GateFixerRequest) (shuttleengine.GateSpec, error) {
		if in.pairSlug == "" {
			return req.Spec, nil
		}
		resolved, err := in.registry.Resolve(req.Model)
		if err != nil {
			return nil, fmt.Errorf("loomcli: resolve the %s gate fixer's model-spec: %w; way forward: set the setting that names it to an alias models.yaml holds with lym config, or to \"\" to turn the fixer off", req.Row, err)
		}
		choice := shuttleengine.NewModelChoice(resolved)
		spec, err := fixerSpec(in, req, choice)
		if err != nil {
			return nil, err
		}
		// A guards entry's body is the guard pass's own job, so its report needs no note.
		var guardsNote string
		if req.Guards != nil && req.Entry != guardsGateEntry {
			call, err := in.gate.AgentGateCall(req.GuardsKey)
			if err != nil {
				return nil, fmt.Errorf("loomcli: render the %s guard pass's gate call: %w", req.Row, err)
			}
			guardsNote = fmt.Sprintf(guardsNoteFormat, call)
		}
		return gatefixer.WrapRowGate(req.Spec, req.Entry, gatefixer.RowFixer{
			Fixer: gatefixer.NewStrandFixer(gatefixer.Deps{
				Starter:    in.starter,
				Stopper:    in.stopper,
				Reed:       in.reed,
				Engines:    in.engines,
				ShuttleCfg: in.shuttleCfg,
				AnchorRoot: in.anchorRoot,
				Clock:      wallClock{},
				Register:   gatefixer.Registrar(in.reed, in.runProcDir, in.pairSlug, gatefixer.RoleGateFixer),
			}),
			VisitDir: func() (string, error) {
				return rowVisitDir(in.fixerRecordsDir, in.legacyRecordsDir, in.statusPath, in.statusLockPath, req.Row)
			},
			Spec:       spec,
			Timeout:    in.gate.FixerTimeout(),
			Forked:     req.Forked,
			SkipForked: req.SkipForked,
			Guards:     req.Guards,
			GuardsNote: guardsNote,
		})
	}
}

// fixerSpec returns the function that builds one fixer's launch for the entry req.Entry names.
// Each launch reflects the declared PATTERN changes as they stand at its spawn.
func fixerSpec(in gateFixerInputs, req shedrecipe.GateFixerRequest, choice shuttleengine.ModelChoice) (func(reportPath, replyPath string) (gatefixer.Spec, error), error) {
	body, ok := gateFixerBodies[req.Entry]
	if !ok {
		return nil, fmt.Errorf("loomcli: the %s row names a gate fixer on entry %q, which has no fixer body; way forward: put the fixer element on the verify, plan, discussion or guards entry", req.Row, req.Entry)
	}
	values, err := body.values(in, req)
	if err != nil {
		return nil, err
	}
	notePath := friction.NotePath(in.frictionDir, "gate-fixer-"+strings.ToLower(req.Row))
	engine := in.engines.EngineName(choice)
	var folders []string
	if body.folder != nil {
		folders = []string{body.folder(in)}
	}
	return func(reportPath, replyPath string) (gatefixer.Spec, error) {
		patternChanges, err := body.patternChanges(in.patternRecordPath)
		if err != nil {
			return gatefixer.Spec{}, err
		}
		prompt, err := gatefixer.RenderPrompt(gatefixer.PromptInputs{
			StencilsDir:    in.stencilsDir,
			BodyStencil:    body.stencil,
			BodyValues:     values,
			ReportPath:     reportPath,
			ReplyPath:      replyPath,
			AnchorPath:     in.anchorRoot,
			RepoRoot:       in.repoRoot,
			PatternChanges: patternChanges,
			ParentName:     in.parentName,
			NotePath:       notePath,
			Engine:         engine,
			Timeout:        in.gate.FixerTimeout(),
		})
		if err != nil {
			return gatefixer.Spec{}, err
		}
		return gatefixer.Spec{
			Prompt:       prompt,
			PromptEngine: engine,
			ReportPath:   reportPath,
			ReplyPath:    replyPath,
			TentFolders:  folders,
			Role:         gatefixer.RoleGateFixer,
			RowName:      req.Row,
			ModelChoice:  choice,
			Skills:       in.languageSkills,
			Segment:      body.segment,
			Timeout:      in.gate.FixerTimeout(),
		}, nil
	}, nil
}
