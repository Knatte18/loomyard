// tent.go decides whether a session starts in a tent, and says what the start of an agent in one is asked for.
// It also keeps a conversation that began in a tent from going on outside one.

package shuttleengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/tentconfig"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// ErrTentRefused matches the error of a start that the tent switch refuses:
// an agent it names cannot start in a tent, or one of the run cannot start at all while it names any.
var ErrTentRefused = errors.New("shuttle: the tent switch refuses the start")

// ErrResumeNeedsTent matches the refusal to resume outside a tent a conversation that began in one.
// A caller that may start the session's work over tells this refusal from every other by errors.Is.
var ErrResumeNeedsTent = errors.New("shuttle: the session began in a tent and is resumed only in one")

// tentRefusal is an error that matches ErrTentRefused and reads as its cause.
type tentRefusal struct{ error }

// Is implements the errors.Is contract.
func (tentRefusal) Is(target error) bool { return target == ErrTentRefused }

// Unwrap returns the cause.
func (r tentRefusal) Unwrap() error { return r.error }

// TentRunEnv marks the process around an agent's tent, whose value is the String of a TentMarker.
// The programs in the tent never see it, so it tells the process outside that lives as long as the agent does.
const TentRunEnv = "LYM_TENT_RUN"

// TentMarker says whose tent a process is around.
type TentMarker struct {
	// SessionID is the session that the launch of the run in RunDir started.
	SessionID string
	RunDir    string
	// PID is the process around the tent, zero on the launch line, which is written before there is one.
	PID int
}

// String returns the text that ParseTentMarker reads.
func (m TentMarker) String() string {
	return m.SessionID + " " + strconv.Itoa(m.PID) + " " + m.RunDir
}

// ParseTentMarker returns the marker whose String is text.
func ParseTentMarker(text string) (TentMarker, error) {
	parts := strings.SplitN(text, " ", 3)
	if len(parts) != 3 {
		return TentMarker{}, fmt.Errorf("shuttle: %q names no session, process and run directory", text)
	}
	pid, err := strconv.Atoi(parts[1])
	return TentMarker{SessionID: parts[0], PID: pid, RunDir: parts[2]}, err
}

// Marks reports whether the process pid is the one around the tent, and not one that inherited the marker.
// Before the tent takes the process over, that is the one that runs the words of a TentAgent.
func (m TentMarker) Marks(pid int) bool {
	if m.PID != 0 {
		return m.PID == pid
	}
	words := proc.Arguments(pid)
	return len(words) > 2 && words[1] == tentGroup && words[2] == TentAgentVerb
}

// tentGroup is the command group of TentAgentVerb.
const tentGroup = "tent"

// The verb of `lym tent` that starts an agent in a tent, and its flags.
const (
	TentAgentVerb  = "agent"
	TentEngineFlag = "engine"
	TentKindFlag   = "kind"
	TentWriteFlag  = "write"
)

// TentAgent is an agent to start in a tent.
type TentAgent struct {
	// Engine is the name of the engine the agent runs on.
	Engine string
	// Kind is the kind of agent, as the tent switch names it.
	Kind agentconfig.Role
	// Writable are the folders this one session writes in, beside those that every agent of its kind does.
	Writable []string
}

// Words returns the words after `lym` that start program as the agent in a tent.
func (a TentAgent) Words(program string) []string {
	words := []string{tentGroup, TentAgentVerb, "--" + TentEngineFlag, a.Engine, "--" + TentKindFlag, string(a.Kind)}
	for _, folder := range a.Writable {
		words = append(words, "--"+TentWriteFlag, folder)
	}
	return append(words, "--", program)
}

// TentAgentOf returns the agent that spec starts on the engine engineName.
// It writes in the folders of spec's output files and in spec's TentFolders.
func TentAgentOf(spec Spec, engineName string) TentAgent {
	agent := TentAgent{Engine: engineName, Kind: spec.tentKind()}
	add := func(folder string) {
		if !slices.Contains(agent.Writable, folder) {
			agent.Writable = append(agent.Writable, folder)
		}
	}
	for _, file := range spec.OutputFiles {
		add(filepath.Dir(file))
	}
	for _, folder := range spec.TentFolders {
		add(folder)
	}
	return agent
}

// tentKind returns the kind of agent the tent switch knows the session by, empty for a session of no role.
func (s Spec) tentKind() agentconfig.Role {
	if s.TentKind != "" {
		return s.TentKind
	}
	return s.ConfigRole
}

// TentSessions is an optional capability of an engine: its sessions can run in a tent.
// An engine without it starts no agent of a run while the tent switch names any.
type TentSessions interface {
	// StartedInTent reports whether the session was ever launched in a tent.
	StartedInTent(sessionID string) (bool, error)
}

// Tents settles a worktree for the agents that start in it, in a tent or beside one.
// Each error names its way forward.
type Tents interface {
	// Known reports whether an agent of kind can start in a tent.
	Known(kind agentconfig.Role) bool
	// OfRun reports whether an agent of kind works in a run.
	// While the tent switch names any kind, a run starts no agent on an engine without tents.
	OfRun(kind agentconfig.Role) bool
	// SettlePair undoes, or refuses, what an earlier agent changed that a start outside its tent would act on.
	SettlePair() error
	// Check reports whether the agent can start in a tent now.
	Check(agent TentAgent) error
	// CheckPair refuses a worktree whose records lym must not act on, since an agent changed where they lie.
	CheckPair() error
}

// checkPairAfterTent refuses to act on the records of a run in a tent once its agent may have changed where they lie.
func (run *Run) checkPairAfterTent() error {
	if !run.record().InTent || run.runner.tents == nil {
		return nil
	}
	return run.runner.tents.CheckPair()
}

// endTent removes the hub's environment variables that a refused start in a tent left in the run's directory.
// It refuses, and removes nothing, once the run's agent may have changed where the run's records lie.
func (run *Run) endTent() error {
	return run.runner.removeStartFiles(run.record(), run.runDir)
}

// removeStartFiles removes what a refused start in a tent left of the hub's environment variables.
// The run is that of the record rs in runDir.
// It does nothing for a run outside a tent.
// It refuses, and removes nothing, once the run's agent may have changed where the run's records lie.
func (r *Runner) removeStartFiles(rs RunState, runDir string) error {
	if !rs.InTent {
		return nil
	}
	if r.tents != nil {
		if err := r.tents.CheckPair(); err != nil {
			return err
		}
	}
	tentrun.RemoveStartFiles(HookDir(runDir))
	return nil
}

// removeStoppedStartFiles removes what a refused start in a tent left of the hub's environment variables.
// The run is the stopped one of the record rs in runDir.
// It removes nothing when the runner was told nothing of tents, since it cannot check where the run's records lie.
// A refused removal is only logged, so the stop goes on.
func (r *Runner) removeStoppedStartFiles(rs RunState, runDir string) {
	if r.tents == nil {
		return
	}
	if err := r.removeStartFiles(rs, runDir); err != nil {
		logger.Warn("shuttle: left the environment file of a stopped run in place", "strandGUID", rs.StrandGUID, "runDir", runDir, "error", err)
	}
}

// SetTents tells the runner how agents start in tents.
// A runner never told starts no agent of a kind that the tent switch names.
func (r *Runner) SetTents(tents Tents) {
	r.tents = tents
}

// placeStart settles whether spec's session starts in a tent, and then checks the resume that spec asks for.
// It returns the spec to start, the resume check's warning and whether the session's transcript was copied.
func (r *Runner) placeStart(spec Spec, engine Engine, engineName string) (Spec, string, bool, error) {
	var err error
	if spec.InTent, err = r.startsInTent(spec, engine, engineName); err != nil {
		return spec, "", false, err
	}
	return r.checkStartResume(spec, engine)
}

// startsInTent reports whether spec's session starts in a tent, once the worktree is settled for it.
// An error refuses the start, so that an agent the switch names never starts outside; it matches ErrTentRefused.
func (r *Runner) startsInTent(spec Spec, engine Engine, engineName string) (bool, error) {
	inTent, err := r.judgeTent(spec, engine, engineName)
	if err != nil {
		return false, tentRefusal{err}
	}
	return inTent, nil
}

// judgeTent is startsInTent with its refusals unmarked.
func (r *Runner) judgeTent(spec Spec, engine Engine, engineName string) (bool, error) {
	kind := spec.tentKind()
	if len(r.cfg.TentAgents) == 0 || kind == "" {
		return false, nil
	}
	key := configengine.KeyName(tentconfig.ModuleName, tentconfig.AgentsKey)
	listed := slices.Contains(r.cfg.TentAgents, kind)
	if r.tents == nil || !r.tents.Known(kind) {
		if !listed {
			return false, nil
		}
		return false, fmt.Errorf("shuttle: %s names %q, and lym cannot start that agent in a tent here; "+
			"way forward: the operator takes %q off %s with `lym config tent`", key, kind, kind, key)
	}
	if listed || r.tents.OfRun(kind) {
		if err := r.checkTentGround(kind, engine, engineName, key); err != nil {
			return false, err
		}
	}
	if err := r.tents.SettlePair(); err != nil {
		return false, err
	}
	if !listed {
		return false, nil
	}
	if err := r.tents.Check(TentAgentOf(spec, engineName)); err != nil {
		return false, fmt.Errorf("shuttle: the %s agent does not start, since %s puts it in a tent: %w", kind, key, err)
	}
	return true, nil
}

// checkTentGround refuses a run folder that an agent in a tent could move, and an engine whose sessions run in no tent.
// key is the full name of the tent switch.
func (r *Runner) checkTentGround(kind agentconfig.Role, engine Engine, engineName, key string) error {
	if r.cfg.RunDir != "" && !liesInDotLym(r.cfg.RunDir) {
		return fmt.Errorf("shuttle: %s is %q, and while %s names an agent the runs lie under %s, where an agent cannot move them; "+
			"way forward: clear the key with `lym config shuttle`", keyName("run_dir"), r.cfg.RunDir, key, lymdirs.DotLymDirName)
	}
	if _, can := engine.(TentSessions); !can {
		return fmt.Errorf("shuttle: the %s agent is on the engine %q, which has no pack in tenter, and %s is on; "+
			"way forward: set that agent's model to one of another engine, or the operator empties %s with `lym config tent`", kind, engineName, key, key)
	}
	return nil
}

// liesInDotLym reports whether the run directory dir is a relative path under the anchor's `.lym`.
func liesInDotLym(dir string) bool {
	first, _, _ := strings.Cut(filepath.ToSlash(filepath.Clean(dir)), "/")
	return filepath.IsLocal(dir) && first == lymdirs.DotLymDirName
}

// settleRelaunch settles the worktree for a launch that goes on with run, and returns spec as it launches.
// A session that was in a tent stays in one; any other goes into one when the switch now names its kind.
func (run *Run) settleRelaunch(spec Spec) (Spec, error) {
	r := run.runner
	spec.InTent = spec.InTent || run.record().InTent
	if !spec.InTent {
		var err error
		spec.InTent, err = r.startsInTent(spec, run.engine, run.engineName)
		return spec, err
	}
	if len(r.cfg.TentAgents) == 0 || r.tents == nil || !r.tents.Known(spec.tentKind()) {
		return spec, nil
	}
	return spec, r.tents.SettlePair()
}

// checkTentResume refuses to go on outside a tent with a conversation that began in one.
// What the agent read and wrote in the tent would then steer a session with the user's own rights.
// The refusal matches ErrResumeNeedsTent.
func checkTentResume(spec Spec, engine Engine) error {
	if spec.InTent {
		return nil
	}
	inTent := false
	if spec.ResumeRunDir != "" {
		// A directory with no readable record is judged by the engine's own.
		rs, found, err := loadRunState(spec.ResumeRunDir)
		inTent = err == nil && found && rs.InTent
	}
	if sessions, can := engine.(TentSessions); can && !inTent {
		var err error
		if inTent, err = sessions.StartedInTent(spec.ResumeSessionID); err != nil {
			return fmt.Errorf("look up whether session %q began in a tent: %w", spec.ResumeSessionID, err)
		}
	}
	if inTent {
		return fmt.Errorf("%w: session %q; "+
			"way forward: start the agent afresh, or the operator names its kind in %s with `lym config tent`",
			ErrResumeNeedsTent, spec.ResumeSessionID, configengine.KeyName(tentconfig.ModuleName, tentconfig.AgentsKey))
	}
	return nil
}

// RunSessionIDs returns the ids the session of the run in runDir has had:
// recorded holds those its record names, and named those that its events alone name, which its agent may have written.
// workdir is the directory the run's sessions start in, empty when the record names none.
// It returns nothing for a directory that holds no readable run record.
func RunSessionIDs(engine Engine, runDir string) (recorded, named []string, workdir string) {
	// Loading a record creates its lock file, so a directory with no record is judged without loading one.
	if _, err := os.Lstat(filepath.Join(runDir, runStateFileName)); err != nil {
		return nil, nil, ""
	}
	rs, found, err := loadRunState(runDir)
	if err != nil || !found {
		return nil, nil, ""
	}
	for _, id := range readRunSessions(engine, rs).ids {
		if id == rs.SessionID || slices.Contains(rs.EarlierSessionIDs, id) {
			recorded = append(recorded, id)
		} else {
			named = append(named, id)
		}
	}
	return recorded, named, rs.Workdir
}

// ownSignals returns signals without those that name a session of another run of the same worktree.
// An agent in a tent writes the events of its run, so it could name any session as the one to go on with.
// The signals of a run outside a tent are returned as they are.
func ownSignals(rs RunState, signals []SessionSignal) []SessionSignal {
	recorded := append(slices.Clone(rs.EarlierSessionIDs), rs.SessionID)
	unrecorded := func(signal SessionSignal) bool {
		return signal.SessionID != "" && !slices.Contains(recorded, signal.SessionID)
	}
	if !rs.InTent || !slices.ContainsFunc(signals, unrecorded) {
		return signals
	}
	others := sessionsOfOtherRuns(rs)
	return slices.DeleteFunc(signals, func(signal SessionSignal) bool {
		return unrecorded(signal) && others[signal.SessionID]
	})
}

// sessionsOfOtherRuns returns the sessions that the records of the other runs beside the run of rs name.
func sessionsOfOtherRuns(rs RunState) map[string]bool {
	root := filepath.Dir(filepath.Dir(rs.PromptPath))
	sessions := map[string]bool{}
	// A root that cannot be read shows no other run.
	entries, _ := os.ReadDir(root)
	for _, entry := range entries {
		runDir := filepath.Join(root, entry.Name())
		if entry.Name() == rs.RunID || !madeForRun(runDir) {
			continue
		}
		other, _, err := loadRunStateLogged(runDir)
		if err != nil {
			continue
		}
		for _, id := range append(slices.Clone(other.EarlierSessionIDs), other.SessionID) {
			sessions[id] = true
		}
	}
	return sessions
}
