// rundir.go implements the per-run directory lifecycle of a shuttle run.
// It mints run ids, resolves the run-directory root, and persists each run's RunState as run.json.
// It also finds a run by its strand guid and sweeps orphaned run directories whose strand is gone from reed state.

package shuttleengine

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/state"
)

// runStateFileName is the run.json file name inside a per-run directory.
const runStateFileName = "run.json"

// runDirMarkerFileName is the file inside a per-run directory that shows the directory was made for a run.
// It holds the run id, which is also the directory's name.
const runDirMarkerFileName = "shuttle-run-dir"

// runEndStampFileName names the file at the run-directory root.
// Its modification time records when that run was last finalized.
// The file outlives the run directory that a done run's cleanup removes,
// so the end of a removed run stays readable.
const runEndStampFileName = "run-ended"

// stampRunEnd sets the modification time of the run-end stamp under root to at, creating the file when it is absent.
func stampRunEnd(root string, at time.Time) error {
	path := filepath.Join(root, runEndStampFileName)
	stamp, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if err := stamp.Close(); err != nil {
		return err
	}
	return os.Chtimes(path, at, at)
}

// ErrNoRunRecord marks a strand guid that no run record names.
// It is returned when the run directory root is absent.
// It is also returned when no run.json names the guid and every run directory's record could be read.
// A directory without a run.json that nothing shows to be made for a run is skipped and never counts as unreadable.
// A miss beside a run directory that could not be read does not wrap it.
// That guid may name a recorded run whose run.json is damaged.
var ErrNoRunRecord = errors.New("shuttle: no run record names the strand")

// noRunRecordError carries a not-found answer's full wording while satisfying errors.Is(err, ErrNoRunRecord).
type noRunRecordError struct{ msg string }

// Error implements error.
func (e noRunRecordError) Error() string { return e.msg }

// Unwrap returns ErrNoRunRecord.
func (e noRunRecordError) Unwrap() error { return ErrNoRunRecord }

// newRunID returns a 128-bit random identifier, hex-encoded, drawn from crypto/rand.
// It names one shuttle run's directory.
// It is distinct from the strand guid of the pane running it.
func newRunID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("rand read: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// runDirRoot returns the directory under which every run's subdirectory is created.
// A non-empty cfg.RunDir wins: a relative value resolves against anchorPath, and an absolute value is used as is.
// When cfg.RunDir is empty, the root is the shuttle directory under the machine-local .lym tree in anchorPath.
// A subpath-anchored repo thus gets one run-dir root.
func runDirRoot(cfg Config, anchorPath string) string {
	if cfg.RunDir == "" {
		return filepath.Join(anchorPath, lymdirs.DotLymDirName, "shuttle")
	}
	if filepath.IsAbs(cfg.RunDir) {
		return cfg.RunDir
	}
	return filepath.Join(anchorPath, cfg.RunDir)
}

// RunDirRoot returns the directory under which every run of the worktree anchored at anchorPath keeps its run directory.
// It resolves cfg.RunDir against anchorPath.
func RunDirRoot(cfg Config, anchorPath string) string {
	return runDirRoot(cfg, anchorPath)
}

// RunDirs returns the path of every run directory under the run-directory root, by name.
// A file beside them and the directory of kept manifest copies are none, and an absent root holds none.
func RunDirs(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var runDirs []string
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != manifestsDirName {
			runDirs = append(runDirs, filepath.Join(root, entry.Name()))
		}
	}
	return runDirs, nil
}

// runOutcomeRunning is the sentinel RunState.Outcome value a record holds before any classification.
// It is explicit, not an empty string, so an unfinalized record never reads as running by default.
const runOutcomeRunning = "running"

// RunState is the persisted record for one shuttle run, written as <runDir>/run.json.
// It holds what interrupting the run, sending to it and post-hoc diagnosis need.
// SessionID is the session the run's latest launch resumed or produced.
// The provider may have given that session another id since, which the events file names and this field does not.
// OutputFiles are the files the caller expects.
// A resumed or re-attached session reads the prompt and event file paths from it instead of recomputing them.
// CreatedAt is an RFC3339 string the caller supplies, so RunState does no clock I/O.
// It also records whether the run has ever ended.
type RunState struct {
	RunID       string   `json:"runId"`
	StrandGUID  string   `json:"strandGuid"`
	SessionID   string   `json:"sessionId"`
	Interactive bool     `json:"interactive"`
	OutputFiles []string `json:"outputFiles"`
	PromptPath  string   `json:"promptPath"`
	EventsPath  string   `json:"eventsPath"`
	CreatedAt   string   `json:"createdAt"`
	// EarlierSessionIDs is the ids the session had before the latest launch resumed it, oldest first, without SessionID.
	// It is empty for a launch that started a new session.
	EarlierSessionIDs []string `json:"earlierSessionIDs,omitempty"`
	// SessionStartedAt is the RFC 3339 time the run's session first started, in the earlier run this one resumed it from.
	// Empty means the session started with the run, at CreatedAt.
	SessionStartedAt string `json:"sessionStartedAt,omitempty"`
	// Outcome holds one of two kinds of value.
	// Start writes the sentinel runOutcomeRunning ("running") when it first persists the record.
	// Run.finalize overwrites it with the classification (done, died, timeout, api-error) for every terminal outcome.
	// Any other value, including the empty string, marks a record that is never attachable.
	// The sentinel keeps a running record explicit, so an empty value never reads as running.
	Outcome string `json:"outcome"`
	// Started reports whether a startup probe has seen the run's provider reach shuttleengine.StartupReady.
	// It is false when the record is first persisted.
	// Re-attaching to the run never sets it, and neither does its strand being live in reed:
	// a live reed pane does not show that the provider inside it ever came up.
	// A pane left at its shell prompt, by a driver that died before its first liveness tick
	// or by a launch binary that does not exist, looks like a booted run by Outcome and liveness alone.
	// A re-attached run may skip the startup probe only when this is true.
	// False is the safe default: it costs one extra probe rather than silently skipping one never earned.
	Started bool `json:"started"`
	// StartPending is true from the record's first write until the start has finished.
	// A session whose launch line carries the prompt has its task while this is still true.
	// An attach clears it too, since the attaching process then answers for the run.
	StartPending bool `json:"startPending,omitempty"`
	// StrandName is the reed name of the run's strand, which a hold notice gives its parent to answer by.
	// Empty when unknown, where the notice names the strand guid instead.
	StrandName string `json:"strandName,omitempty"`
	// NotifiedOffset is the events-file byte offset past the last notified held turn end; zero for none.
	// It is persisted before the notice is sent, and a held turn end at or below it is never notified,
	// so a crash between the write and the send loses that one notice and never repeats it.
	NotifiedOffset int64 `json:"notifiedOffset,omitempty"`
	// DialogNotifiedOffset is the events-file byte offset past the last ask whose dialog notice was sent; zero for none.
	// It is persisted before the notice is sent, and no dialog latch is rebuilt from an ask at or below it,
	// so a crash between the write and the send loses that one notice and never repeats it.
	// It is kept apart from NotifiedOffset so a held-turn-end notice and a dialog notice never suppress each other.
	DialogNotifiedOffset int64 `json:"dialogNotifiedOffset,omitempty"`
	// EditLoopNotifiedOffset is an edit-records-file byte offset.
	// It lies past the batch of file edits whose edit-loop notice was last sent.
	// Zero means none.
	// It is persisted before the notice is sent, and no edit at or below it is counted,
	// so a crash between the write and the send loses that notice and a reattach never repeats it.
	EditLoopNotifiedOffset int64 `json:"editLoopNotifiedOffset,omitempty"`
	// PromptLine is the deferred prompt, typed once the provider is ready; empty for a prompt on the command line.
	// It lets a later attach deliver a prompt that a dead step never sent.
	PromptLine string `json:"promptLine,omitempty"`
	// Step is the shed step that started the run, nil for a run whose runner was told none.
	Step *StepTie `json:"step,omitempty"`
	// APIContinued is true while the turn an automatic continue line resumed has not ended on a non-API-error turn end.
	// It is persisted before the line is typed and cleared at the next held turn end that is not an API error.
	// One turn thus gets at most one continue, and a reattach never sends twice.
	APIContinued bool `json:"apiContinued,omitempty"`
	// AwaitsReply is true when the run's agent awaited the reply to a question it asked at its newest held turn end.
	AwaitsReply bool `json:"awaitsReply,omitempty"`
	// OperatorHoldReminded is true once the run's agent got the line naming its missing output files.
	// The line follows a held turn end of a turn the operator started.
	// It is persisted before the line is typed and cleared when the send fails, so a run gets at most one.
	OperatorHoldReminded bool `json:"operatorHoldReminded,omitempty"`
	// PromptOffset is the events-file size just before the prompt is sent.
	// It is zero when the run's start loaded no skills.
	// Readers that replay the events file begin here, so a load turn's end is never read as the run's own.
	PromptOffset int64 `json:"promptOffset,omitempty"`
	// PID is the pid of the process that waits on the run, set at start and rewritten by an attach.
	// Zero for a record with no waiting process, which never counts as live.
	PID int `json:"pid,omitempty"`
	// PIDStartTime tells the waiting process from a later one under the same pid.
	// It is empty where it could not be read and in a record that predates the field, which is judged by PID alone.
	PIDStartTime string `json:"pidStartTime,omitempty"`
	// RecordsSessionStarts is the launch's declaration that it writes a session-start line.
	// Startup needs that line beside the ready pane; a false value keeps pane-only startup.
	RecordsSessionStarts bool `json:"recordsSessionStarts,omitempty"`
	// InTent is true when the run's session starts in a tent, where the agent itself can write the run's events.
	InTent bool `json:"inTent,omitempty"`
	// TentKind is the kind of agent the tent switch knows the run by, empty when the start named no role.
	// It is also empty in a record that predates the field.
	TentKind agentconfig.Role `json:"tentKind,omitempty"`
	// Workdir is the directory the run's sessions start in.
	Workdir string `json:"workdir,omitempty"`
	// ForkSubagents records whether the spawning Spec authorized forking subagents.
	ForkSubagents bool `json:"forkSubagents,omitempty"`
	// ForkTargetDir is the spawning Spec's ForkTargetDir.
	ForkTargetDir string `json:"forkTargetDir,omitempty"`
	// Engine is the name of the engine the run was started with.
	// An empty value reads as the engine set's default engine.
	Engine string `json:"engine,omitempty"`
	// RoleKey is the spawning Spec's name override, else its role, which a later run start matches its predecessor by.
	// It is empty for a Spec with NoCarryOver set.
	// A record without it is never a predecessor.
	RoleKey string `json:"roleKey,omitempty"`
	// CarriedInstructions are the operator instructions a predecessor run carried over, so a re-spawn carries them again.
	// A run that resumes a session records them too, though its prompt carries none.
	CarriedInstructions []string `json:"carriedInstructions,omitempty"`
	// Role is the spawning Spec's role segment, kept so the ended session can be reported from the record alone.
	Role string `json:"role,omitempty"`
	// Model is the spawning Spec's model, kept for the report of the ended session.
	Model string `json:"model,omitempty"`
	// TranscriptCopied is true when the run's latest launch resumed a session after copying its transcript into the account.
	TranscriptCopied bool `json:"transcriptCopied,omitempty"`
	// LaunchOffset is the events file's size at the run's latest launch, zero for its first.
	// A reader counts the first turn end of a resumed launch from it.
	LaunchOffset int64 `json:"launchOffset,omitempty"`
	// RelaunchingAt is the RFC 3339 time a relaunch of the run's session marked the record.
	// The record's Outcome stays running, so every reader that compares the outcome reads a relaunching run as running.
	RelaunchingAt string `json:"relaunchingAt,omitempty"`
	// Interrupted is true on a stopped record when lym stopped the run because its session had ended.
	// It is also true when the run's step was gone, and false when the stop was on purpose.
	// A later start of the run's role may then resume its session.
	Interrupted bool `json:"interrupted,omitempty"`
	// NoResume is true once a later start of the run's role, or a deliberate restart of its work, took the run's place.
	// No start resumes the session of a run that carries it.
	NoResume bool `json:"noResume,omitempty"`
	// UsageLimitWaits holds each wait of the run at a usage limit that no account switch took, oldest first.
	// A caller that bounds the run by a deadline of its own extends it by them, as it does by the paused time.
	UsageLimitWaits []UsageLimitWait `json:"usageLimitWaits,omitempty"`
	// APIErrorResend is the re-send a run with no APIErrorRetries made for an API-error stall, nil when none stands.
	// A later wait over the same stall keeps its bound and types no second line.
	APIErrorResend *APIErrorResend `json:"apiErrorResend,omitempty"`
}

// APIErrorResend is the re-send of a turn that stood stalled on an API error.
type APIErrorResend struct {
	// Offset is the events-file offset past the turn end that was re-sent.
	Offset int64 `json:"offset"`
	// At is when the turn was re-sent.
	At time.Time `json:"at"`
	// Excluded is the time the run's deadline had excluded by then.
	Excluded time.Duration `json:"excluded,omitempty"`
}

// recordWaiter makes the calling process the one that waits on the run.
func (rs *RunState) recordWaiter() {
	rs.PID = os.Getpid()
	rs.PIDStartTime, _ = proc.StartReading(rs.PID)
}

// waiterRuns reports whether the process recorded as waiting on the run still runs.
func (rs RunState) waiterRuns() bool {
	return proc.RecordedProcessRuns(rs.PID, rs.PIDStartTime)
}

// sessionStart returns when rs's session first started, over every run that resumed it.
// It is zero when the recorded time does not parse.
func (rs RunState) sessionStart() time.Time {
	startedAt, err := time.Parse(time.RFC3339, cmp.Or(rs.SessionStartedAt, rs.CreatedAt))
	if err != nil {
		return time.Time{}
	}
	return startedAt
}

// relaunchBound returns how long a record's relaunching mark holds its run live: twice the startup timeout.
// A relaunched session gets that long to come up before its record reads by its pid again.
func relaunchBound(cfg Config) time.Duration {
	return 2 * time.Duration(cfg.StartupTimeoutS) * time.Second
}

// relaunching reads rs's relaunching mark at now against bound.
// within is true while the mark is set and younger than bound.
// past is true once the mark is bound old or older, or when it does not parse.
// A record with no mark is neither.
func (rs RunState) relaunching(now time.Time, bound time.Duration) (within, past bool) {
	if rs.RelaunchingAt == "" {
		return false, false
	}
	markedAt, err := time.Parse(time.RFC3339, rs.RelaunchingAt)
	if err != nil {
		return false, true
	}
	if now.Sub(markedAt) < bound {
		return true, false
	}
	return false, true
}

// HookDir returns the folder of the run directory runDir that the session's hooks write in, apart from the launch files.
// A run directory made without that folder, by an earlier build, is its own hook folder.
func HookDir(runDir string) string {
	dir := agentdirs.Hooks(runDir)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return runDir
	}
	return dir
}

// EventsPath returns the path of the events file that the hooks of the run in runDir record to.
func EventsPath(runDir string) string { return filepath.Join(HookDir(runDir), eventsFileName) }

// createRunDir mints a fresh run id, creates <root>/<runID> marked as a run directory, and returns both.
// It creates the folder the session's hooks write in with it.
// The directory is created before its strand exists,
// so a sweep must treat a directory this fresh as a run still starting, never as an orphan.
func createRunDir(root string) (runID, runDir string, err error) {
	runID, err = newRunID()
	if err != nil {
		return "", "", fmt.Errorf("mint run id: %w", err)
	}
	runDir = filepath.Join(root, runID)
	if err := os.MkdirAll(agentdirs.Hooks(runDir), 0o755); err != nil {
		return "", "", fmt.Errorf("create run dir: %w", err)
	}
	if err := markRunDir(runDir); err != nil {
		_ = os.RemoveAll(runDir)
		return "", "", fmt.Errorf("mark run dir: %w", err)
	}
	return runID, runDir, nil
}

// markRunDir writes the marker that shows runDir was made for a run.
func markRunDir(runDir string) error {
	return os.WriteFile(filepath.Join(runDir, runDirMarkerFileName), []byte(filepath.Base(runDir)), 0o644)
}

// madeForRun reports whether runDir was made for a run: its marker, or its run record, names the directory itself.
// A directory whose files cannot show that reads as foreign.
func madeForRun(runDir string) bool {
	runID := filepath.Base(runDir)
	if marker, err := os.ReadFile(filepath.Join(runDir, runDirMarkerFileName)); err == nil && string(marker) == runID {
		return true
	}
	// Loading a record creates its lock file, so a directory with no record is judged without loading one.
	if _, err := os.Lstat(filepath.Join(runDir, runStateFileName)); err != nil {
		return false
	}
	rs, found, err := loadRunState(runDir)
	return err == nil && found && rs.RunID == runID && rs.StrandGUID != ""
}

// removeRunDir removes runDir and everything in it.
// A directory it can remove only in part still reads as made for a run.
func removeRunDir(runDir string) error {
	err := os.RemoveAll(runDir)
	if err != nil {
		_ = markRunDir(runDir)
	}
	return err
}

// saveRunState writes rs to <runDir>/run.json atomically.
func saveRunState(runDir string, rs RunState) error {
	path := filepath.Join(runDir, runStateFileName)
	lockPath := path + ".lock"
	return state.WriteJSON(path, lockPath, rs)
}

// errLeaveRunRecord is what an updateRunState mutate returns to leave the record exactly as it is, unwritten.
var errLeaveRunRecord = errors.New("shuttle: leave the run record as it is")

// updateRunState reads <runDir>/run.json, hands it to mutate and writes the result, all in one hold of the record's lock.
// found is false for an absent record, which mutate receives as the zero RunState.
// A mutate that returns errLeaveRunRecord leaves the file unwritten and updateRunState returns nil.
func updateRunState(runDir string, mutate func(rs RunState, found bool) (RunState, error)) error {
	path := filepath.Join(runDir, runStateFileName)
	err := state.UpdateJSON(path, path+".lock", mutate)
	if errors.Is(err, errLeaveRunRecord) {
		return nil
	}
	return err
}

// loadRunState reads the RunState persisted at <runDir>/run.json.
// found is false, with a zero RunState and no error, for an absent file.
func loadRunState(runDir string) (RunState, bool, error) {
	path := filepath.Join(runDir, runStateFileName)
	lockPath := path + ".lock"
	return state.ReadJSON[RunState](path, lockPath)
}

// loadRunStateLogged returns what loadRunState returns, and logs a record that does not read once per episode.
func loadRunStateLogged(runDir string) (RunState, bool, error) {
	rs, found, err := loadRunState(runDir)
	if err != nil {
		unreadableFiles.Fail(runDir, "shuttle: skipping an unreadable run record", "runDir", runDir, "cause", err)
		return rs, found, err
	}
	unreadableFiles.Recover(runDir, "shuttle: run record readable again", "runDir", runDir)
	return rs, found, nil
}

// pendingSendFileName is the file name of the pending-send record inside a per-run directory.
// It is a file of its own so its writes never race run.json's writers.
const pendingSendFileName = "pending-send.json"

// pendingSend records a send that may have left its text in the strand's input box, a paste that got no answer in time,
// or a command the provider took as a prompt.
// EventsOffset is the events-file size just before the text was written,
// so a later turn start past it reads as the text having taken effect;
// for a command, a session start of its landing source past it does.
type pendingSend struct {
	Text         string `json:"text"`
	EventsOffset int64  `json:"eventsOffset"`
}

// savePendingSend writes p to <runDir>/pending-send.json atomically.
func savePendingSend(runDir string, p pendingSend) error {
	path := filepath.Join(runDir, pendingSendFileName)
	return state.WriteJSON(path, path+".lock", p)
}

// loadPendingSend reads the pending-send record at <runDir>/pending-send.json.
// found is false, with a zero pendingSend and no error, for an absent file.
func loadPendingSend(runDir string) (pendingSend, bool, error) {
	path := filepath.Join(runDir, pendingSendFileName)
	return state.ReadJSON[pendingSend](path, path+".lock")
}

// clearPendingSend removes the pending-send record; an absent record is already cleared.
func clearPendingSend(runDir string) error {
	err := os.Remove(filepath.Join(runDir, pendingSendFileName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// findRunByStrand returns the RunState and run directory of the run under root whose StrandGUID matches guid.
// Unreadable or corrupt run.json files are skipped,
// so a partially written or already swept directory does not abort the search for every other run.
// The directory of kept manifest copies holds no run.json and is skipped without counting as unreadable.
// So is a directory without a run.json that nothing shows to be made for a run.
// A guid whose run.json was truncated by a crash or a full disk names a run whose agent may still be live in its pane.
// Never tell the operator such a guid is not a shuttle strand: that sends them away from a running agent.
func findRunByStrand(root, guid string) (RunState, string, error) {
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return RunState{}, "", noRunRecordError{fmt.Sprintf("shuttle: no run found for strand %q: run dir root does not exist", guid)}
	}
	runDirs, err := RunDirs(root)
	if err != nil {
		return RunState{}, "", fmt.Errorf("read run dir root: %w", err)
	}

	unreadable := 0
	for _, runDir := range runDirs {
		// A foreign directory with no record is passed over without loading one, since the load can fail there.
		if _, err := os.Lstat(filepath.Join(runDir, runStateFileName)); os.IsNotExist(err) && !madeForRun(runDir) {
			continue
		}
		rs, found, err := loadRunState(runDir)
		if err != nil || !found {
			// The count lets the not-found error say the scan was incomplete.
			unreadable++
			continue
		}
		if rs.StrandGUID == guid {
			return rs, runDir, nil
		}
	}

	if unreadable > 0 {
		return RunState{}, "", fmt.Errorf(
			"shuttle: no run found for strand %q, but %d run director%s under %s could not be read — if this guid names a run that is still live, its run.json is damaged rather than absent, and its agent is still in its pane; inspect those directories before treating the guid as unknown",
			guid, unreadable, pluralDirectorySuffix(unreadable), root)
	}
	return RunState{}, "", noRunRecordError{fmt.Sprintf("shuttle: no run found for strand %q", guid)}
}

// pluralDirectorySuffix returns the suffix that completes "director" for count: "y" for one,
// "ies" otherwise.
func pluralDirectorySuffix(count int) string {
	if count == 1 {
		return "y"
	}
	return "ies"
}

// FindRun resolves guid to the RunState and run directory of the shuttle run whose strand it names,
// deriving the run directory root from cfg and anchorPath.
// It also confirms the guid names a shuttle run.
func FindRun(cfg Config, anchorPath, guid string) (RunState, string, error) {
	return findRunByStrand(runDirRoot(cfg, anchorPath), guid)
}

// sweepOrphans removes every run directory under root whose run.json names a StrandGUID that none of strands has.
// strands is the strand table of reed state.
// A directory that nothing in it shows to be made for a run is never removed, since root may be any configured path.
// A directory younger than minAge is never removed, live guid or not.
// The age guard exists because a starting run creates its directory and run.json before its strand is persisted.
// An unguarded sweep could delete a run that is still starting up.
// strands comes from one worktree's reed.json, so the configured shuttle.run_dir must stay worktree-local:
// under a root shared across worktrees, every other worktree's runs look like orphans,
// and their kept diagnosis directories would be swept once past the age guard.
// A run directory without a run.json counts as an orphan, under the same age guard.
// One whose run.json fails to read is kept, since the read may succeed later.
// One whose run.json does not decode is kept only while the launch line of a strand names the directory.
// Only then may its run still be live.
// The directory of kept manifest copies is never removed, only the copies in it that are past their keep time.
// A directory whose record's relaunching mark is within bound of now is kept whatever its strand.
// A relaunch holds its strand down for a moment.
// Past its bound the rule above applies.
// A stopped run that a later start of its role may resume is kept too:
// its record is the only one saying the run was interrupted.
// The directory keep names is kept whatever its record says, and an empty keep names none:
// a start that resumes a session reads the account that session ran under from that directory.
// now is the clock the caller supplies.
// It returns the removed directory paths and a joined error naming every directory and copy that could not be removed.
func sweepOrphans(root string, strands []reedengine.Strand, minAge time.Duration, now time.Time, bound time.Duration, keep string) ([]string, error) {
	runDirs, err := RunDirs(root)
	if err != nil {
		return nil, fmt.Errorf("read run dir root: %w", err)
	}

	strandGUIDs := map[string]bool{}
	for _, s := range strands {
		strandGUIDs[s.GUID] = true
	}

	var removed []string
	var removeErrs []error
	for _, runDir := range runDirs {
		if runDir == keep {
			continue
		}

		info, err := os.Lstat(runDir)
		if err != nil {
			// Cannot stat this directory; leave it for a later sweep
			// rather than guessing at its age.
			continue
		}
		if now.Sub(info.ModTime()) < minAge {
			// Too young to trust: a run in the middle of starting up looks
			// identical to an orphan from here.
			continue
		}
		if !madeForRun(runDir) {
			continue
		}

		rs, found, err := loadRunStateLogged(runDir)
		if err != nil && keepsUnreadRecord(runDir, err, strands) {
			continue
		}
		if found {
			if within, _ := rs.relaunching(now, bound); within {
				continue
			}
			if rs.Outcome == runOutcomeStopped && resumableAfterInterruption(rs, now, bound) {
				continue
			}
		}
		if !found || !strandGUIDs[rs.StrandGUID] {
			if rerr := removeRunDir(runDir); rerr != nil {
				// Returning on the first failure would leave every later orphan in place.
				// Causes of a failed removal include a file held open on Windows,
				// a permission-denied subtree, and an NFS .nfs* stub.
				removeErrs = append(removeErrs, fmt.Errorf("remove orphan run dir %s: %w", runDir, rerr))
				continue
			}
			removed = append(removed, runDir)
		}
	}

	removeErrs = append(removeErrs, sweepManifestCopies(root, now))
	return removed, errors.Join(removeErrs...)
}

// keepsUnreadRecord reports whether an orphan sweep keeps runDir, whose run.json failed to load with loadErr.
// An absent run.json is never kept.
// One that does not decode is kept while a launch line of strands names runDir, and any other failure always keeps it.
func keepsUnreadRecord(runDir string, loadErr error, strands []reedengine.Strand) bool {
	if _, err := os.Lstat(filepath.Join(runDir, runStateFileName)); os.IsNotExist(err) {
		return false
	}
	if !errors.Is(loadErr, state.ErrDecode) {
		return true
	}
	// The run id alone is matched, since a launch line quotes and escapes the path around it.
	runID := filepath.Base(runDir)
	return slices.ContainsFunc(strands, func(s reedengine.Strand) bool {
		return strings.Contains(s.Cmd, runID) || strings.Contains(s.ResumeCmd, runID)
	})
}
