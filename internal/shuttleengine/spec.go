// spec.go defines Spec, the caller-supplied description of one shuttle run.
// Its validate method enforces the file contract, under which a run's output files are its return value.
// It also fills in the defaults a caller may omit: the timeout and the display anchor.

package shuttleengine

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
)

// Spec describes one shuttle run: its prompt, its output files, and its display and lifecycle settings.
// It is built as a plain value.
// Its validate method normalizes and checks it in place.
// A run directory keeps it as JSON under its field names, so a renamed field is lost to the runs already started.
type Spec struct {
	// Prompt is the task text handed to the provider as the launch argument.
	// The caller composes it; shuttle never templates prompt content.
	Prompt string
	// OutputFiles names the files the agent is instructed to write.
	// The run is not done until every entry exists.
	// A run's output file is its return value.
	// Entries must not already exist when the run starts:
	// a stale file would satisfy the contract on the first turn end and silently classify an unfinished run as done.
	// Entries may be absolute or relative to the worktree root.
	// Validation resolves relative entries.
	// It rewrites this slice in place with the absolute paths.
	OutputFiles []string
	// Unawaited marks a session nobody waits on, with no output file: its run record reads running until a stop ends it.
	// Only Runner.StartSession accepts such a spec.
	Unawaited bool
	// EndsWithSession, set on an Unawaited spec, gives the session an end of life no caller has to drive.
	// When the provider exits, an exit marker is written in the run directory,
	// the strand is removed and the session's window closes.
	// A resume drops a closed session.
	// The run record reads running until the orphan sweep removes the run directory.
	EndsWithSession bool
	// NoCarryOver marks a session whose role names no predecessor and which is no later run's predecessor.
	// Its start appends no earlier run's operator instructions to the prompt,
	// and no later start reads the instructions typed into it.
	NoCarryOver bool
	// ModelChoice is the engine and the model, effort and version the run uses.
	ModelChoice
	// PromptEngine names the engine Prompt was rendered for.
	// It is set from the same model choice the run launches with,
	// so a prompt worded for one engine never reaches another.
	PromptEngine string
	// HandWrittenPrompt marks Prompt as text a person wrote, rendered for no engine, in place of a PromptEngine.
	// It is set only for a prompt given to `lym shuttle run` inline or from a file.
	HandWrittenPrompt bool
	// ForkSubagents, when true, authorizes this run to spawn in-session fork subagents.
	// The engine must realize the authorization or refuse the run, through whatever its provider needs.
	// The value the run is spawned with, not one in a later call's Spec, decides the fork audit.
	// It also decides a gate entry's Forked closure.
	ForkSubagents bool
	// ForkTargetDir is the absolute root of the git worktree the run's forks must leave unchanged.
	// The run records that worktree's git state before its forks start and once they have finished,
	// and the fork audit names what changed.
	// An empty value records nothing, and so does an engine without the ForkSpawnReader capability.
	// An engine whose tool hooks can tell a fork's call also refuses a fork's writes outside a scratch directory.
	ForkTargetDir string
	// DenyPublish, when true, makes the engine install a shell guard for this one run and announce it.
	// The guard refuses gh calls beyond reads, comments, and title and body edits,
	// and a gh read of comments, reviews, a timeline or events.
	DenyPublish bool
	// AllowPush, when true, exempts this one run from the shell guard that refuses lym fabric git-push.
	// Only a session that pushes by hand sets it, and a raw git push is refused there too.
	AllowPush bool
	// ReadOnly, when true, makes the engine install the read-only guard for this one run and announce it.
	// The shell guard refuses every lym verb but the reads, every git write, and a shell write to a file.
	// The run's edit tools refuse a path other than OutputFiles.
	// A guardrail, not a barrier: a shell spelling the guard does not read still passes.
	// A start refuses an engine that cannot refuse those edits.
	ReadOnly bool
	// AllowRawTmux, when true, exempts this one run from the shell guard that refuses a raw tmux or script command.
	// Only a session whose task is to start tmux servers of its own sets it.
	AllowRawTmux bool
	// Advisor, when non-empty, names the model the session consults through its provider's advisor tool, for this run alone.
	// The value is provider vocabulary and is passed through as given; Spec validation does not check it.
	Advisor string
	// ContextCap, when above zero, is the most tokens the session's context may hold:
	// the provider compacts the session before its context grows past it, so the bound holds whatever the prompt says.
	// Zero leaves the provider's own window.
	ContextCap int
	// PermissionMode, when non-empty, selects the run's permission mode.
	// Empty defers to the engine's default, its bypass mode.
	// The values are provider vocabulary; only the engine knows which ones its provider realizes.
	// Spec validation does not check the field.
	PermissionMode string
	// ResumeSessionID, when non-empty, names an existing session the engine launches instead of minting one.
	// The run takes that session over.
	// When the record in ResumeRunDir holds this id, the run may take over a newer one of the same run.
	// Validation does not inspect the field.
	// Whether the session can be resumed at all is decided through the optional SessionResumer capability.
	ResumeSessionID string
	// ResumeRunDir is the run directory of the run whose session ResumeSessionID names.
	// It holds the engine's record of the account that session ran under.
	// Empty when the session was not run by a run of this machine.
	ResumeRunDir string
	// Interactive encodes !Autonomous.
	// The Go zero value, false, means autonomous.
	// Autonomous runs add the AskUserQuestion PreToolUse deny.
	// The Agent tool deny and the python deny are included in both modes.
	// The python deny is toggleable via the shuttle.deny_python key.
	// The AskUserQuestion deny is toggleable via the claude engine's own config;
	// the Agent tool deny has no switch.
	// Whether the launch carries --dangerously-skip-permissions follows the resolved PermissionMode.
	// An empty PermissionMode skips in both modes.
	Interactive bool
	// QuietHold skips the held-turn parent notice alone.
	// The hold itself, the wait mark, the deadline and attach behaviour are unchanged.
	QuietHold bool
	// APIErrorRetries is how many times the run re-sends a turn the provider's API ended on an error.
	// Re-sends apply only while an output file is missing.
	// Each re-send waits a back-off that doubles with each API-error turn end of the run.
	// The API-error turn end past the last re-send ends the run as OutcomeAPIError, whose Result names the error.
	// Zero re-sends once, after the stall has stood for a fixed bound of minutes of awake, unpaused time.
	// The run then ends as OutcomeAPIError when the stall still stands a bound later.
	// It also ends so when the re-sent turn ends on an API error within that bound; a later one starts a new stall.
	// It also ends so when no re-send could be delivered within twice the bound.
	// An ungated run whose output files all exist ends done at once, and a gated one stays under the bound.
	// A stall the provider's usage limit caused waits out the run's deadline instead.
	// A turn end marked as rejecting the session's model ends the run as OutcomeAPIError at once.
	APIErrorRetries int
	// HoldDeferral, when set, reports whether outstanding work elsewhere defers this run's held-turn parent notice.
	// A held turn end is noticed once the settle interval has passed and the predicate reports false.
	// Past the maximum deferral it is noticed whatever the predicate reports.
	// A new event or turn start drops the pending notice.
	// The predicate must not block, since the run's wait stalls while it runs.
	HoldDeferral func() bool `json:"-"`
	// OnStrand, when set, is told each strand the start makes, with its saved run record and run directory.
	// It is called before the wait for the provider's startup, so a caller can record the strand while it starts.
	// A start that launches again calls it once per strand, and the strand told before is then gone.
	OnStrand func(state RunState, runDir string) `json:"-"`
	// Segment is the loom segment of the run's role.
	// The segment's palette colors the strand's bar button and border.
	// Validation does not inspect it.
	Segment segmentcolor.Segment
	// Role is the role segment of the strand's name; it may be empty.
	// Round is not part of the name; it names the run's directory.
	Role  string
	Round string
	// RowName is the name of the recipe row whose producer, perch or fixer the run is, such as `Darn-Write`.
	// An engine that records the session's usage records it under this kind of session, ahead of Role.
	// It is empty for a run no row spawns.
	RowName string
	// Parent is the parent strand's GUID, or "" for a root strand.
	Parent string
	// NameOverride is an explicit role segment or full name for the strand.
	// It is used verbatim and never interpreted.
	// An empty value leaves the strand named from Role.
	NameOverride string
	// Display carries the placement, focus and shrink settings for this run's strand.
	// An empty Anchor defaults to render.AnchorOwnWindow, so the strand lands in a window of its own.
	Display render.Display
	// Timeout is the wall-clock deadline of a run.
	// After it, an in-progress run is classified as timed out.
	// Zero defers to cfg.RunTimeoutMin minutes.
	// cfg.RunTimeoutMin has no unlimited value.
	// A configured 0 makes every run's deadline equal its start time,
	// so the run is classified OutcomeTimeout at once.
	// A negative value is rejected at validation.
	Timeout time.Duration
	// DeadlineNotice warns the session and the parent once the run deadline is near; its zero value is off.
	DeadlineNotice DeadlineNotice
	// KeepPane, when true, leaves the strand and its pane alive after a "done" outcome.
	// Without it, the default removes the strand and cleans up the run directory.
	KeepPane bool
	// ConfigRole, when non-empty, names the agents.yaml role the session runs as.
	// The role's skill list goes ahead of Skills, with repeats dropped.
	// The role's efforts apply to the launch and to the subagents the session spawns.
	// Empty leaves Skills as the whole list.
	ConfigRole agentconfig.Role
	// TentKind is the kind of agent the tent switch knows the session by, empty when that is ConfigRole.
	TentKind agentconfig.Role
	// TentFolders are folders the session writes in while in a tent, beside those of its output files.
	TentFolders []string
	// InTent is whether the session starts in a tent.
	// A start sets it by the hub's switch, whatever the caller gave.
	InTent bool
	// Skills names the provider-neutral skills shuttle loads into the fresh session, after ConfigRole's list.
	// They all load in one turn, before the prompt is delivered.
	Skills []string
	// SkipSkillLoadTurn, when true, keeps the prompt pointer on the launch line.
	// The session then takes no skill-load turn, while Skills still shape its scope, settings and standing passages.
	// It is set for a resume, since the resumed session already holds the skills its first launch loaded.
	SkipSkillLoadTurn bool
	// TranscriptCopied is true when an earlier resume check of ResumeSessionID already copied its transcript.
	// A caller that resumes again after a refusal sets it from SessionHeldError.TranscriptCopied,
	// so the run's record reports the copy though this attempt itself copied nothing.
	TranscriptCopied bool
	// SkillLoadTimeout bounds each load turn's wait before skipping its skills; zero takes the engine's default.
	// A turn still open at the timeout is awaited until it ends or the run's deadline fails the start;
	// a turn the provider's API fails is run again however long that takes, so neither skips a skill at this bound.
	SkillLoadTimeout time.Duration
	// ContextAfterCompaction, when non-empty, is a shell command.
	// The provider adds its standard output to the session's context right after every compaction of this run.
	// It runs verbatim inside the provider's hook shell, on no other session event.
	ContextAfterCompaction string
	// TurnHookCommand, when non-empty, is a shell command the engine runs at each prompt submitted to the session.
	// It also runs at each turn end of the session's main thread, whether or not mail is handed to the session.
	// The command gets the provider's hook input on standard input and the engine's registry name as its last argument.
	// It runs from the session's project directory.
	// Its standard output at a prompt goes to the provider as that hook's output, so it can add to the turn's context.
	// Its output at a turn end and every exit status are discarded, so it never holds or continues a turn.
	// An engine that installs no hook for it ignores it.
	TurnHookCommand string
	// RemoteControlName, when non-empty, starts the session with the provider's remote control on, under this session name.
	// A revived session comes back with remote control on.
	// An engine whose provider has no remote control ignores it.
	RemoteControlName string
	// Requires lists what the run requires of its engine, from the closed set of Requirement constants.
	// A ForkSubagents spec requires RequirementForks without listing it, and duplicates are harmless.
	// A ReadOnly spec requires RequirementReadOnly at Start without listing it.
	Requires []Requirement
}

// validate normalizes s in place and reports an error if it is not runnable.
// Prompt must be non-empty.
// OutputFiles must name at least one file, since the file contract is the only return channel a run has.
// Without one, "done" would be undetectable.
// An Unawaited spec is the exception: it has no output file.
// Each OutputFiles entry is resolved to an absolute path: an absolute entry is kept as it is,
// and a relative one is joined onto worktreeRoot and cleaned.
// The resolved paths are written back into s.OutputFiles.
// A zero Timeout is replaced with cfg.RunTimeoutMin minutes.
// An empty Display.Anchor defaults to render.AnchorOwnWindow,
// so a run's strand opens in its own window unless the spec names an anchor.
func (s *Spec) validate(worktreeRoot string, cfg Config) error {
	if s.Prompt == "" {
		return fmt.Errorf("shuttle: spec.Prompt must not be empty")
	}
	if s.Unawaited && len(s.OutputFiles) > 0 {
		return fmt.Errorf("shuttle: spec.OutputFiles must be empty for an unawaited session, which has no output file")
	}
	if !s.Unawaited && len(s.OutputFiles) == 0 {
		return fmt.Errorf("shuttle: spec.OutputFiles must name at least one file — a run's output file IS its return value")
	}

	// Absolute paths keep the later existence checks independent of the worktree.
	resolved := make([]string, len(s.OutputFiles))
	for i, f := range s.OutputFiles {
		if filepath.IsAbs(f) {
			resolved[i] = f
			continue
		}
		resolved[i] = filepath.Clean(filepath.Join(worktreeRoot, f))
	}
	s.OutputFiles = resolved

	// "done" is bare file existence,
	// so a stale artifact would satisfy the contract before the agent writes anything.
	// It would silently swallow an unfinished run as success.
	for _, f := range s.OutputFiles {
		if _, err := os.Stat(f); err == nil {
			return fmt.Errorf("shuttle: spec.OutputFiles entry %q already exists — a pre-existing file would satisfy the file contract immediately; remove it or name a fresh path", f)
		}
	}

	// A negative deadline can only be a caller mistake: 0 is the documented "defer to config" value,
	// and there is no "unlimited" spelling.
	// Once a run dir and strand exist, such a run would classify OutcomeTimeout at once
	// and keep its live pane and run dir as stray state.
	if s.Timeout < 0 {
		return fmt.Errorf("shuttle: spec.Timeout must not be negative (got %s); use 0 for the config default %s", s.Timeout, keyName(runTimeoutMinKey))
	}
	if s.Timeout == 0 {
		s.Timeout = time.Duration(cfg.RunTimeoutMin) * time.Minute
	}
	if s.ContextCap < 0 {
		return fmt.Errorf("shuttle: spec.ContextCap must not be negative (got %d); use 0 to leave the provider's own window", s.ContextCap)
	}

	if s.Display.Anchor == "" {
		s.Display.Anchor = render.AnchorOwnWindow
	}
	if s.Display.Anchor == render.AnchorHidden {
		return fmt.Errorf("shuttle: spec.Display.Anchor %q cannot run: reed registers a hidden strand without starting its command or giving it a pane, so the provider never starts; use %q, with KeepViewer set to leave a viewer on another agent's window where they are", render.AnchorHidden, render.AnchorOwnWindow)
	}

	return nil
}
