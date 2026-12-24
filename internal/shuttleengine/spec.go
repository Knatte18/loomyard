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
// Callers construct it as a plain value.
// Its only method, validate, normalizes and checks it in place.
type Spec struct {
	// Prompt is the task text handed to the provider as the launch argument.
	// shuttle never templates prompt content; the caller composes it.
	// shuttle only transports the text.
	Prompt string
	// OutputFiles names the files the agent is instructed to write.
	// The run is not done until every entry exists.
	// A run's output file is its return value.
	// Entries must not already exist when the run starts.
	// A stale file would satisfy the contract on the first turn end.
	// It would silently classify an unfinished run as done.
	// Entries may be absolute or relative to the worktree root.
	// Validation resolves relative entries.
	// It rewrites this slice in place with the absolute paths.
	OutputFiles []string
	// Unawaited marks a session nobody waits on, with no output file: its run record reads running until a stop ends it.
	// Only Runner.StartSession accepts such a spec, and validation refuses one that also names output files.
	Unawaited bool
	// EndsWithSession, set on an Unawaited spec, gives the session an end of life no caller has to drive.
	// When the provider exits, the pane line writes an exit marker in the run directory.
	// It then asks reed to remove the strand and exits the shell, so the session's window closes.
	// The strand carries the marker as its done-when list, so a resume drops a closed session.
	// The run record reads running until the orphan sweep removes the run directory.
	EndsWithSession bool
	// NoCarryOver marks a session whose role names no predecessor and which is no later run's predecessor.
	// Its start appends no earlier run's operator instructions to the prompt,
	// and its record holds no role key, so no later start reads the instructions typed into it.
	NoCarryOver bool
	// ModelChoice is the engine and the model, effort and version the run uses.
	ModelChoice
	// PromptEngine names the engine Prompt was rendered for.
	// The producer sets it from the same model choice it launches with.
	// A prompt worded for one engine therefore never reaches another.
	// An engine's Prepare refuses a spec whose PromptEngine is not its own name,
	// and an empty one unless HandWrittenPrompt is set.
	PromptEngine string
	// HandWrittenPrompt marks Prompt as text a person wrote, rendered for no engine, in place of a PromptEngine.
	// Only `lym shuttle run` sets it, for a prompt given inline or from a file.
	HandWrittenPrompt bool
	// ForkSubagents, when true, authorizes this run to spawn in-session fork subagents.
	// The engine must realize the authorization or refuse the run, through whatever its provider needs.
	// ForkSubagents is engine vocabulary, and validation does not inspect it.
	// The run records it at spawn.
	// The record, not a later Call's Spec, decides the fork audit.
	// It also decides a gate entry's Forked closure.
	ForkSubagents bool
	// ForkTargetDir is the absolute root of the git worktree the run's forks must leave unchanged.
	// The run records that worktree's git state before its forks start and once they have finished,
	// and the fork audit names what changed.
	// An empty value records nothing, and so does an engine without the ForkSpawnReader capability.
	ForkTargetDir string
	// DenyPublish, when true, makes the engine install a shell guard for this one run and announce it.
	// The guard refuses gh calls beyond reads, comments, and title and body edits.
	DenyPublish bool
	// AllowPush, when true, exempts this one run from the shell guard that refuses git push.
	// Only a session that pushes by hand sets it.
	// Examples are the orchestrator's and one started on a hand-written prompt from the operator's own shell.
	AllowPush bool
	// ReadOnly, when true, makes the engine install the read-only guard for this one run and announce it.
	// The shell guard refuses every lym verb but the reads, every git write, and a shell write to a file.
	// The run's edit tools refuse a path other than OutputFiles.
	// A guardrail, not a barrier: a shell spelling the guard does not read still passes.
	// A start refuses an engine that cannot refuse those edits.
	ReadOnly bool
	// AllowRawTmux, when true, exempts this one run from the shell guard that refuses a raw tmux or script command.
	// Only a session whose task is to start tmux servers of its own, such as the sampler's trials, sets it.
	AllowRawTmux bool
	// Advisor, when non-empty, names the model the session consults through its provider's advisor tool, for this run alone.
	// The value is provider vocabulary and is passed through as given; Spec validation does not check it.
	// An engine whose provider has no advisor refuses a non-empty value before it writes anything.
	Advisor string
	// ContextCap, when above zero, is the most tokens the session's context may hold:
	// the provider compacts the session before its context grows past it, so the bound holds whatever the prompt says.
	// Zero leaves the provider's own window, and a negative value is refused at validation.
	// An engine whose provider cannot enforce the value refuses it before it writes anything.
	ContextCap int
	// PermissionMode, when non-empty, selects the run's permission mode.
	// Empty defers to the engine's default, its bypass mode.
	// The values are provider vocabulary; only the engine knows which ones its provider realizes.
	// A value the engine cannot realize is a hard error from that engine.
	// Spec validation does not check the field.
	PermissionMode string
	// ResumeSessionID, when non-empty, names an existing session the engine launches instead of minting one.
	// The run takes that session over.
	// The engine validates the id's shape; validation does not inspect the field.
	// Whether the session can be resumed at all is decided through the optional SessionResumer capability.
	ResumeSessionID string
	// ResumeRunDir is the run directory of the run whose session ResumeSessionID names.
	// It holds the engine's record of the account that session ran under.
	// Empty when the session was not run by a run of this machine.
	ResumeRunDir string
	// Interactive encodes !Autonomous.
	// The Go zero value, false, means autonomous.
	// Autonomous runs add the AskUserQuestion PreToolUse deny.
	// Interactive runs do not.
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
	// The predicate is called from the run's wait loop, so it must not block.
	HoldDeferral func() bool
	// Segment is the loom segment the spawning module names for its role.
	// It is forwarded to reed, which colors the strand's bar button and border from the segment's palette.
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
	// NameOverride is forwarded verbatim into the reed add spec.
	// Runner.Start builds that spec.
	// It is never interpreted.
	// It is an explicit role segment or full name.
	// An empty value leaves reed naming the strand from Role.
	NameOverride string
	// Display carries the reed placement, focus and shrink settings for this run's strand.
	// A strand lands in a window of its own unless the spec names an anchor.
	// An empty Anchor defaults to render.AnchorOwnWindow.
	Display render.Display
	// Timeout is the wall-clock deadline of a run.
	// After it, an in-progress run is classified as timed out.
	// Zero defers to cfg.RunTimeoutMin minutes.
	// cfg.RunTimeoutMin has no unlimited value.
	// A configured 0 makes every run's deadline equal its start time,
	// so the run is classified OutcomeTimeout on the first poll tick.
	// A negative value is rejected at validation.
	// Such a value can only be a mistake, a sign typo or broken duration arithmetic.
	// Letting it through would launch a run that times out on the first tick.
	// It would also leave a live stray agent pane and a kept run directory behind.
	// The caller never meant to start a run with that deadline.
	// Validation therefore refuses the value before any run starts.
	Timeout time.Duration
	// DeadlineNotice warns the session and the parent once the run deadline is near; its zero value is off.
	DeadlineNotice DeadlineNotice
	// KeepPane, when true, leaves the strand and its pane alive after a "done" outcome.
	// Without it, the default removes the strand and cleans up the run directory.
	KeepPane bool
	// AwaitedShellPrefixes names the background shells the run waits on, the way it waits on a fork.
	// A shell whose label starts with one of them stays out of the background-shell wait marker.
	// Such a shell also keeps a gated waiting turn end waiting, with no nudge and no expiry.
	// It likewise keeps an ungated wait from expiring.
	AwaitedShellPrefixes []string
	// ConfigRole, when non-empty, names the agents.yaml role the session runs as.
	// Start puts the role's skill list ahead of Skills, dropping repeats, and refuses a role the config holds no list for.
	// An engine reads the role's efforts for the launch and for the subagents the session spawns.
	// Empty leaves Skills as the whole list.
	ConfigRole agentconfig.Role
	// Skills names the provider-neutral skills shuttle loads into the fresh session, after ConfigRole's list.
	// They all load in one turn, before the prompt is delivered.
	// The engine realizes the list through its skill-loader capability.
	// An engine without that capability refuses a non-empty list at start.
	Skills []string
	// SkipSkillLoadTurn, when true, makes the engine's Prepare keep the prompt pointer on the launch line.
	// Prepare then returns no Launch.PromptLine.
	// The session then takes no skill-load turn, while Skills still shape its scope, settings and standing passages.
	// A resume sets it, since the resumed session already holds the skills its first launch loaded.
	SkipSkillLoadTurn bool
	// TranscriptCopied is true when an earlier resume check of ResumeSessionID already copied its transcript.
	// A caller that resumes again after a refusal sets it from SessionHeldError.TranscriptCopied,
	// so the run's record reports the copy though this attempt's own carry copied nothing.
	TranscriptCopied bool
	// SkillLoadTimeout bounds each load turn's wait before skipping its skills; zero takes the engine's default.
	// A turn still open at the timeout is awaited until it ends or the run's deadline fails the start;
	// a turn the provider's API fails is run again however long that takes, so neither skips a skill at this bound.
	SkillLoadTimeout time.Duration
	// ContextAfterCompaction, when non-empty, is a shell command.
	// The provider adds its standard output to the session's context right after every compaction of this run.
	// The engine runs it verbatim inside the provider's hook shell, on no other session event.
	ContextAfterCompaction string
	// TurnHookCommand, when non-empty, is a shell command the engine runs at each prompt submitted to the session.
	// It also runs at each turn end of the session's main thread, whether or not creel mail is handed to the session.
	// The command gets the provider's hook input on standard input and the engine's registry name as its last argument.
	// It runs from the session's project directory.
	// Its standard output at a prompt goes to the provider as that hook's output, so it can add to the turn's context.
	// Its output at a turn end and every exit status are discarded, so it never holds or continues a turn.
	// An engine that installs no hook for it ignores it.
	TurnHookCommand string
	// RemoteControlName, when non-empty, starts the session with the provider's remote control on, under this session name.
	// The launch and the resume line both carry it, so a revived session comes back with it on.
	// An engine whose provider has no remote control ignores it.
	RemoteControlName string
	// Requires lists what the run requires of its engine, from the closed set of Requirement constants.
	// Start refuses an unknown entry and an engine that does not meet every entry.
	// Attach checks the engine the run's record names in the same way.
	// A ForkSubagents spec requires RequirementForks without listing it, and duplicates are harmless.
	// A ReadOnly spec requires RequirementReadOnly at Start without listing it.
	Requires []Requirement
}

// validate normalizes s in place and reports an error if it is not runnable.
// Prompt must be non-empty.
// OutputFiles must name at least one file, since the file contract is the only return channel a run has.
// Without one, "done" would be undetectable.
// An Unawaited spec is the exception: it has no output file, so it is refused when it names one.
// Each OutputFiles entry is resolved to an absolute path: an absolute entry is kept as it is,
// and a relative one is joined onto worktreeRoot and cleaned.
// The resolved paths are written back into s.OutputFiles.
// A resolved entry that already exists on disk is rejected, since outcome classification tests bare existence.
// A stale file would classify the run as done at its first turn end.
// A misconfigured spec must fail loudly here, never become silent success.
// A negative Timeout is rejected, because it would launch a run whose deadline has already passed.
// A zero Timeout is replaced with cfg.RunTimeoutMin minutes.
// A negative ContextCap is rejected, since no session can hold fewer than no tokens.
// An empty Display.Anchor defaults to render.AnchorOwnWindow,
// so a run's strand opens in its own window unless the spec names an anchor.
// A hidden anchor is refused: reed registers a hidden strand without starting its command or giving it a pane,
// so its provider would never start.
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

	// Resolve every output file to an absolute path up front,
	// so the run loop's later existence polls never reason about worktree context.
	resolved := make([]string, len(s.OutputFiles))
	for i, f := range s.OutputFiles {
		if filepath.IsAbs(f) {
			resolved[i] = f
			continue
		}
		resolved[i] = filepath.Clean(filepath.Join(worktreeRoot, f))
	}
	s.OutputFiles = resolved

	// Reject entries that already exist: "done" is bare file existence.
	// A stale artifact would satisfy the contract before the agent writes anything.
	// It would silently swallow an unfinished run as success.
	for _, f := range s.OutputFiles {
		if _, err := os.Stat(f); err == nil {
			return fmt.Errorf("shuttle: spec.OutputFiles entry %q already exists — a pre-existing file would satisfy the file contract immediately; remove it or name a fresh path", f)
		}
	}

	// A negative deadline can only be a caller mistake: 0 is the documented "defer to config" value,
	// and there is no "unlimited" spelling.
	// Fail here, before any run dir or strand exists.
	// Otherwise the run would launch and classify OutcomeTimeout on its first poll tick.
	// It would then keep its live pane and run dir as stray state.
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
