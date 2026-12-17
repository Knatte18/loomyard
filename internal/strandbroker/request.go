// request.go declares the broker's request and answer bodies and the closed sets of kinds a request names.

package strandbroker

import (
	"encoding/json"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// The broker's verbs, as Decide takes them.
const (
	// VerbStart starts one run from a typed spec or a named gated kind.
	VerbStart = "start"
	// VerbList answers the strands and runs in the caller's scope.
	VerbList = "list"
	// VerbEnd removes strands in the caller's scope.
	VerbEnd = "end"
	// VerbRelaunch starts a strand in the caller's scope again.
	VerbRelaunch = "relaunch"
	// VerbGit runs one typed git operation in the caller's own worktree.
	VerbGit = "git"
	// VerbSandbox runs one typed row of the sandbox verb table on a hub the caller's hub owns as a sandbox.
	VerbSandbox = "sandbox"
)

// SandboxRequest is the row of the sandbox verb table a sandbox request asks the host to run.
// It carries typed fields alone, never an argv, an environment, a directory or a key.
type SandboxRequest struct {
	// Target is the sandbox hub's shortname.
	Target string `json:"target,omitempty"`
	// Row is the row's verb path, such as "board get".
	Row string `json:"row,omitempty"`
	// Slug names a task worktree of the sandbox, for a row that takes one.
	Slug string `json:"slug,omitempty"`
	// Payload is the row's one positional: a board verb's JSON, a config module, or the path the records row prints.
	Payload string `json:"payload,omitempty"`
	// Flags are the flags the request gives, in order, each with its value.
	Flags []SandboxFlag `json:"flags,omitempty"`
}

// SandboxFlag is one flag of a sandbox request with its value; a switch's value is true or false.
type SandboxFlag struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// SandboxAnswer is what a run sandbox row answers: the child's exit status and its outputs, each cut at the runner's cap.
type SandboxAnswer struct {
	ExitStatus int    `json:"exitStatus,omitempty"`
	Stdout     []byte `json:"stdout,omitempty"`
	Stderr     []byte `json:"stderr,omitempty"`
	// StdoutCut and StderrCut mark an output cut at the cap, which then ends with the cut mark.
	StdoutCut bool `json:"stdoutCut,omitempty"`
	StderrCut bool `json:"stderrCut,omitempty"`
}

// GitRequest is the git operation a request asks for.
// It carries no argv, environment, config, directory or file name; a field its Op does not take stays empty.
type GitRequest struct {
	// Op is stage, commit, reset, records-commit, records-pull, board-commit or board-pull.
	Op string `json:"op,omitempty"`
	// Pathspecs are a stage's, records commit's or board commit's pathspecs, relative to the root it acts in.
	Pathspecs []string `json:"pathspecs,omitempty"`
	// All stages the whole worktree, and Update the changes of tracked files alone.
	All    bool `json:"all,omitempty"`
	Update bool `json:"update,omitempty"`
	// Message is a commit's message, and AllowEmpty admits a commit that changes no file.
	Message    string `json:"message,omitempty"`
	AllowEmpty bool   `json:"allowEmpty,omitempty"`
	// Mode is a reset's soft, mixed or hard, and Target the full id of the commit it goes to.
	Mode   string `json:"mode,omitempty"`
	Target string `json:"target,omitempty"`
}

// GitAnswer is what a run git operation answers, as a git command would.
type GitAnswer struct {
	ExitCode int    `json:"exitCode,omitempty"`
	Stdout   string `json:"stdout,omitempty"`
	Stderr   string `json:"stderr,omitempty"`
	// Commit is the commit a records commit or a board commit landed, empty when it landed none.
	Commit string `json:"commit,omitempty"`
	// Skip and SkipDetail are why a board pull left the board where it was, both empty when it brought the board up to date.
	Skip       string `json:"skip,omitempty"`
	SkipDetail string `json:"skipDetail,omitempty"`
}

// GatedKind names one of the closed set of runs whose lym code the host runner runs whole, gate included.
type GatedKind string

const (
	// KindWebster is webster's run of the target worktree.
	KindWebster GatedKind = "webster"
	// KindLoomStep is one until-stop step of the target run, with the arbiter attempt it consumes.
	KindLoomStep GatedKind = "loom-step"
	// KindLoomArbiter is the arbiter of one stop of the target run.
	KindLoomArbiter GatedKind = "loom-arbiter"
	// KindLoomDriver is the start of the target run's driver session.
	KindLoomDriver GatedKind = "loom-driver"
	// KindFabricMerge is one step of a merge in the target worktree.
	KindFabricMerge GatedKind = "fabric-merge"
	// KindWebsterReset is the reset of the target worktree's webster run to a batch's report head.
	KindWebsterReset GatedKind = "webster-reset"
)

// The steps a KindFabricMerge start names.
const (
	// MergeStepIn starts the merge of the parent branch.
	MergeStepIn = fabriclayout.MergeStepIn
	// MergeStepStage stages the resolved paths the request names.
	MergeStepStage = fabriclayout.MergeStepStage
	// MergeStepContinue concludes the merge.
	MergeStepContinue = fabriclayout.MergeStepContinue
	// MergeStepAbort gives the merge up.
	MergeStepAbort = fabriclayout.MergeStepAbort
)

// RelaunchKind names one of the closed set of ways a strand is started again, each with a line the host composes.
type RelaunchKind string

const (
	// RelaunchReplay replays the strand's stored line.
	RelaunchReplay RelaunchKind = "replay"
	// RelaunchAccount moves the strand to the account the hub's mapping resolves.
	RelaunchAccount RelaunchKind = "account"
	// RelaunchLoomResume resumes the parked driver of the run, in its live pane.
	RelaunchLoomResume RelaunchKind = "loom-resume"
)

// Request is the JSON body of every broker verb.
// A field a verb does not read stays empty.
type Request struct {
	// Spec is the typed spec of an ungated start, and is nil for a gated start.
	Spec *Spec `json:"spec,omitempty"`
	// Gated names the kind of a gated start, and is empty for an ungated one.
	Gated GatedKind `json:"gated,omitempty"`
	// Target is a worktree's name for a start and for an end of All, and a strand's full name for an end and a relaunch.
	// A start with no target runs in the caller's own worktree.
	Target string `json:"target,omitempty"`
	// All asks to end every strand of the worktree Target names.
	All bool `json:"all,omitempty"`
	// Attempt is the arbiter attempt a loom-step consumes.
	Attempt int `json:"attempt,omitempty"`
	// Step, Paths and Batch are what a gated start carries for its kind: a merge's step, the paths a stage step stages,
	// and the batch a reset returns to.
	Step  string   `json:"step,omitempty"`
	Paths []string `json:"paths,omitempty"`
	Batch int      `json:"batch,omitempty"`
	// Envelope and Report are the stop envelope and the driver's report a loom-arbiter judges.
	// Each is a path inside the target worktree.
	Envelope string `json:"envelope,omitempty"`
	Report   string `json:"report,omitempty"`
	// Relaunch names the kind of a relaunch.
	Relaunch RelaunchKind `json:"relaunch,omitempty"`
	// Prompt is the prompt text of an ungated start.
	Prompt string `json:"prompt,omitempty"`
	// Git is the operation of a git request.
	Git *GitRequest `json:"git,omitempty"`
	// Sandbox is the row of a sandbox request.
	Sandbox *SandboxRequest `json:"sandbox,omitempty"`
}

// Spec is the spec a request carries for an ungated start.
// It holds every field a request may set and, after them, every field a request may not.
// A field of the second group set to a non-zero value is refused, so a request that tries one is seen.
type Spec struct {
	Role              string        `json:"role,omitempty"`
	Round             string        `json:"round,omitempty"`
	RowName           string        `json:"rowName,omitempty"`
	Segment           string        `json:"segment,omitempty"`
	ConfigRole        string        `json:"configRole,omitempty"`
	Engine            string        `json:"engine,omitempty"`
	Model             string        `json:"model,omitempty"`
	Effort            string        `json:"effort,omitempty"`
	Version           string        `json:"version,omitempty"`
	PermissionMode    string        `json:"permissionMode,omitempty"`
	OutputFiles       []string      `json:"outputFiles,omitempty"`
	PromptEngine      string        `json:"promptEngine,omitempty"`
	HandWrittenPrompt bool          `json:"handWrittenPrompt,omitempty"`
	Skills            []string      `json:"skills,omitempty"`
	SkipSkillLoadTurn bool          `json:"skipSkillLoadTurn,omitempty"`
	SkillLoadTimeout  time.Duration `json:"skillLoadTimeout,omitempty"`
	Advisor           string        `json:"advisor,omitempty"`
	ContextCap        int           `json:"contextCap,omitempty"`
	Interactive       bool          `json:"interactive,omitempty"`
	QuietHold         bool          `json:"quietHold,omitempty"`
	APIErrorRetries   int           `json:"apiErrorRetries,omitempty"`
	Timeout           time.Duration `json:"timeout,omitempty"`
	DeadlineLead      time.Duration `json:"deadlineLead,omitempty"`
	DeadlineLimitKey  string        `json:"deadlineLimitKey,omitempty"`
	Unawaited         bool          `json:"unawaited,omitempty"`
	EndsWithSession   bool          `json:"endsWithSession,omitempty"`
	NoCarryOver       bool          `json:"noCarryOver,omitempty"`
	ForkSubagents     bool          `json:"forkSubagents,omitempty"`
	KeepPane          bool          `json:"keepPane,omitempty"`
	TranscriptCopied  bool          `json:"transcriptCopied,omitempty"`
	DenyPublish       bool          `json:"denyPublish,omitempty"`
	ReadOnly          bool          `json:"readOnly,omitempty"`
	// DisplayAnchor is the anchor of the strand's display, within the target worktree's session.
	DisplayAnchor string `json:"displayAnchor,omitempty"`

	// The fields below are refused when set: the broker sets the first itself, and only lym sets the others.
	NameOverride           string            `json:"nameOverride,omitempty"`
	Parent                 string            `json:"parent,omitempty"`
	ResumeSessionID        string            `json:"resumeSessionId,omitempty"`
	ResumeRunDir           string            `json:"resumeRunDir,omitempty"`
	ContextAfterCompaction string            `json:"contextAfterCompaction,omitempty"`
	TurnHookCommand        string            `json:"turnHookCommand,omitempty"`
	RemoteControlName      string            `json:"remoteControlName,omitempty"`
	AllowRawTmux           bool              `json:"allowRawTmux,omitempty"`
	OutsideTenter          bool              `json:"outsideTenter,omitempty"`
	AwaitedShellPrefixes   []string          `json:"awaitedShellPrefixes,omitempty"`
	Requires               []json.RawMessage `json:"requires,omitempty"`
}

// Answer is the JSON body the broker answers a verb with.
// A field a verb does not answer stays empty.
type Answer struct {
	// RunID is the broker run a start or relaunch started or joined.
	RunID string `json:"runId,omitempty"`
	// ShuttleRunDir is the target worktree's shuttle run root, which the run's own directory is created in.
	ShuttleRunDir string `json:"shuttleRunDir,omitempty"`
	// Ended is the full name of every strand an end removed.
	Ended []string `json:"ended,omitempty"`
	// Git is what a git request answers.
	Git *GitAnswer `json:"git,omitempty"`
	// Sandbox is what a sandbox request answers.
	Sandbox *SandboxAnswer `json:"sandbox,omitempty"`
	// Listing is what a list answers.
	Listing
}
