// claudeengine.go defines the Claude type and its compile-time assertion against
// shuttleengine.Engine.
// The type carries its two settles, the reading clock and the told Dirs, fixed at construction.
// Prepare, OpenLaunch and PromptCacheLifetime read claude.yaml through those Dirs,
// and every other method it implements is a pure function of its arguments, those settles and that clock (see command.go, settings.go, events.go, startup.go), which keeps the adapter hermetically testable without tmux or a real claude process.

package claudeengine

import (
	"cmp"
	"crypto/rand"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// LymBinary resolves the absolute path of the lym binary that Prepare names in the python guard hook.
// It defaults to `selfexec.LymBinary`, which refuses a test binary.
// A test that runs Prepare points it at a stand-in path.
var LymBinary = selfexec.LymBinary

// engineName is the name the engine registers under.
// A spec's prompt engine must name it, and a turn hook command is given it as its last argument.
const engineName = "claude"

// defaultSubmitSettleMS is the submit settle New uses, matching the shipped shuttle template.
const defaultSubmitSettleMS = 300

// defaultSubmitRedrawSettleMS is the redraw settle New uses, matching the shipped shuttle template.
const defaultSubmitRedrawSettleMS = 300

// Claude implements shuttleengine.Engine for the Claude Code CLI.
// Prepare, OpenLaunch and PromptCacheLifetime read claude.yaml through the Dirs fixed at construction;
// every other method is a pure function of its arguments, its settle fields and its clock,
// so a Claude is safe to share across concurrent runs.
// The shared mutable state is the session-name reading's:
// nameReads remembers the session ids whose name-read failure was already warned about.
// nameScans remembers how far each transcript was read for its name.
type Claude struct {
	// dirs locate the layered claude.yaml; the zero value makes the config-reading methods refuse, so an engine built by New serves reading uses only.
	dirs configengine.Dirs
	// now is the clock the activity reading takes the time of a fork's pending tool call from.
	now func() time.Time
	// submitSettleMS is the pause between typed text and the Enter that submits it.
	// Claude Code reads a fast character burst as a paste and swallows an Enter that arrives inside it,
	// so the settle moves the Enter out of the paste window.
	submitSettleMS int
	// submitRedrawSettleMS is the wait after an Enter before the input box is read, so Claude Code has redrawn it.
	submitRedrawSettleMS int
	// nameReads is a pointer so a copy of the struct shares one set; nil warns on every failure.
	nameReads *nameReadWarnings
	// nameScans is a pointer so a copy of the struct shares one set; nil reads each transcript whole on every name check.
	nameScans *transcriptNameScans
	// claudeDir, when set, is the config directory a launch reads its plugins, user instructions and skills from.
	// It replaces the launch's own.
	claudeDir string
	// transcriptWait bounds the batching nudge's wait for the call it judges to reach the transcript.
	// The zero value never waits.
	transcriptWait batchingTranscriptWait
	// worktree is the worktree the engine's launches run in; the zero value means none is told.
	worktree shuttleengine.Worktree
	// home, when set, replaces the process's home directory as the parent of the default and numbered config directories.
	home string
	// stateDir, when set, replaces the per-user lym state directory.
	// The machine-wide Claude account directory sits under it, beside the hub record.
	stateDir string
	// usageEndpoint, when set, replaces Claude's account usage endpoint as the URL an account's own reading is taken from.
	usageEndpoint string
	// loginRenewal, when set, replaces the Claude Code command a login renewal runs with binary on configDir.
	loginRenewal func(binary, configDir string) error
	// insideTentCheck, when set, replaces the check of whether this process runs inside a tent.
	insideTentCheck func() bool
}

// homeDir returns the directory the default config directory `.claude` and each numbered `.claude-account<n>` sit in.
func (c *Claude) homeDir() (string, error) {
	if c.home != "" {
		return c.home, nil
	}
	return claudeHomeDir()
}

// New returns a Claude engine with the default submit settle.
func New() *Claude {
	return &Claude{
		now: time.Now, submitSettleMS: defaultSubmitSettleMS, submitRedrawSettleMS: defaultSubmitRedrawSettleMS,
		nameReads: &nameReadWarnings{}, nameScans: &transcriptNameScans{}, transcriptWait: defaultBatchingTranscriptWait(),
	}
}

// NewFromConfig returns a Claude engine whose submit settle is cfg.SubmitSettleMS and whose redraw settle is cfg.SubmitRedrawSettleMS.
// The engine reads claude.yaml from the layers dirs locate.
// It is told no worktree.
func NewFromConfig(cfg shuttleengine.Config, dirs configengine.Dirs) *Claude {
	return &Claude{
		dirs: dirs, now: time.Now, submitSettleMS: cfg.SubmitSettleMS, submitRedrawSettleMS: cfg.SubmitRedrawSettleMS, nameReads: &nameReadWarnings{},
		nameScans: &transcriptNameScans{}, transcriptWait: defaultBatchingTranscriptWait(),
	}
}

// NewForWorktree returns the engine NewFromConfig returns, told the worktree its launches run in.
func NewForWorktree(cfg shuttleengine.Config, dirs configengine.Dirs, worktree shuttleengine.Worktree) *Claude {
	engine := NewFromConfig(cfg, dirs)
	engine.worktree = worktree
	return engine
}

// loadConfigOrRefuse loads claude.yaml from dirs.
// A load error keeps configengine's text naming the file and key and its invalid mark, and gains the way forward.
func loadConfigOrRefuse(dirs configengine.Dirs) (Config, error) {
	claude, err := LoadConfig(dirs)
	if err != nil {
		return Config{}, fmt.Errorf("claudeengine: %w; way forward: correct or remove the key in the file the error names, with lym config claude --layer <default|worktree|local> (or --set for a value)", err)
	}
	return claude, nil
}

// Compile-time proof that Claude satisfies the provider seam.
var _ shuttleengine.Engine = (*Claude)(nil)

// newSessionID mints a UUID v4 (crypto/rand, RFC-4122 bits set) as the session identity.
func newSessionID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("rand read: %w", err)
	}

	// Set version to 4 (bits 12-15 of time_hi_and_version).
	b[6] = (b[6] & 0x0f) | 0x40
	// Set variant to RFC 4122 (bits 6-7 of clock_seq_hi_and_reserved).
	b[8] = (b[8] & 0x3f) | 0x80

	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// sessionIDShape is the lowercase hyphenated UUID shape newSessionID mints.
var sessionIDShape = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// validateSessionID reports an error unless id is the lowercase hyphenated UUID shape newSessionID mints.
// The shape also keeps shell metacharacters out of the id quoted onto the pane line.
func validateSessionID(id string) error {
	if !sessionIDShape.MatchString(id) {
		return fmt.Errorf("claudeengine: invalid resume session id %q; expected a lowercase hyphenated UUID (8-4-4-4-12 hex digits)", id)
	}
	return nil
}

// Prepare writes prompt.md, settings.json and the Bash env file bash-env.sh into runDir and returns the Launch command strings.
// The launch line carries a pointer to prompt.md rather than the prompt, so a prompt of any size launches.
// A spec that names skills carries the skill-load message on the launch line instead and returns the pointer as Launch.PromptLine, for shuttle to send after the skills load.
// A spec that sets SkipSkillLoadTurn keeps the pointer on the launch line, whatever skills it names.
// It returns no Launch.PromptLine.
// It loads claude.yaml and the hub's gate.refuse_raw list, which the run's shell guard installs.
// A gate key the launch does not read never refuses it.
// It then validates spec.Effort, spec.Model, spec.PermissionMode and spec.ResumeSessionID before writing any artifacts.
// It refuses a spec.ContextCap below the auto-compact window's floor before then too.
// The settings carry the cap as the session's auto-compact window.
// It validates the prompt-cache TTL config, the keep-warm caps and the batching nudge before then too.
// With the batching nudge on it also seeds the nudge's state file beside the settings.
// The settings carry the session's scope, resolved from claude.session_scope, spec.Skills and spec.Role.
// The settings' env block sets the role's prompt-cache TTL for the main conversation and for subagents.
// There it wins over a TTL the user settings set.
// A spec with no effort takes the one cfg.Agents gives spec.ConfigRole on spec.Model.
// The settings set the effort a subagent of the role falls back to,
// and the appended system prompt tells the session the effort and skills to give each subagent it spawns.
// It first refuses a spec whose prompt was not rendered for Claude, unless the prompt is marked hand-written.
// It resolves the told worktree's account before writing any artifact, and refuses the launch when that fails.
// A fresh launch takes the reservation the worktree holds.
// It runs on the reserved account while the setting is auto and the account is usable.
// Otherwise it picks anew, or follows a letter, and releases the reservation.
// A spec that resumes a session stays on the account spec.ResumeRunDir's record names, and takes no reservation.
// A record on `default` or on a number the registry no longer holds resolves as a fresh launch would.
// So does a resume with no record, and either picks as for a session of no known kind.
// Both launch lines then export or unset CLAUDE_CONFIG_DIR for it.
// A spec.Confined launch runs on the account's confined config directory instead, made ready first.
// Both lines then export that directory.
// account.json records the directory and account the run launched under.
// For a confined launch it also records the account's own directory, which holds the real login.
// The run directory also records the access token the session takes up as it starts.
// That is the token in the account's own directory for a confined launch, and in the config directory otherwise.
// The record holds the token's digest, and its expiry except for a confined launch.
// The scope's installed plugins and the manifest's user setup are read from that directory.
// The settings run lym's account status line, whatever account the session runs under.
// It names the session's kind, from spec.Role else spec.ConfigRole.
// It also names the model key, the launch id, and the run's activity stamp, which its hooks touch.
// The launch id is the taken reservation's id, so the first activity stamp drops it, and otherwise the session id.
// The launch names the account's plugin tree and settings as paths its session must not write,
// and its credentials too when the session runs on the account's own directory.
// Last it writes the launch manifest, read back from the artifacts above and the launch line.
// It refuses the launch when that write fails.
func (c *Claude) Prepare(runDir string, spec shuttleengine.Spec, cfg shuttleengine.Config) (shuttleengine.Launch, error) {
	if err := shuttleengine.CheckPromptEngine(spec, engineName); err != nil {
		return shuttleengine.Launch{}, err
	}
	claude, err := c.loadAccountConfig()
	if err != nil {
		return shuttleengine.Launch{}, err
	}

	// The refuse list and the language row live in the hub's gate config; an absent file means the hub refuses nothing.
	guards, err := gateslot.LoadLaunchGuards(c.dirs)
	if err != nil {
		return shuttleengine.Launch{}, fmt.Errorf("claudeengine: %w", err)
	}
	cfg.RefuseRaw, cfg.Language = guards.RefuseRaw, guards.Language

	// A spec whose model-spec names no effort takes the one agents.yaml gives its role and model.
	spec.Effort = effortFor(cfg.Agents, spec.ConfigRole, spec.Effort, spec.Model)
	// Reject unrealizable effort before any artifact is written (claude ignores bad efforts at launch).
	if err := validateEffort(spec.Effort); err != nil {
		return shuttleengine.Launch{}, err
	}

	// Reject an unrealizable permission mode before any artifact is written.
	skipPermissions, err := validatePermissionMode(spec.PermissionMode, spec.Interactive)
	if err != nil {
		return shuttleengine.Launch{}, err
	}

	// Claude Code reads a smaller window as its floor, so such a cap would not bound the session at the value asked.
	if spec.ContextCap > 0 && spec.ContextCap < minAutoCompactWindow {
		return shuttleengine.Launch{}, fmt.Errorf("claudeengine: context cap %d is below %d tokens, the smallest auto-compact window Claude Code enforces; way forward: cap the context at %d or more, or leave the cap at 0", spec.ContextCap, minAutoCompactWindow, minAutoCompactWindow)
	}

	// Resolve the bare-word model + version into the final model id before any artifact is written.
	resolvedModel, err := resolveModelID(spec.Model, spec.Version)
	if err != nil {
		return shuttleengine.Launch{}, err
	}

	// Resolve the role's prompt-cache TTL once, so both lines carry the same value, before any artifact is written.
	promptCacheTTL, err := resolvePromptCacheTTL(spec.Role, claude)
	if err != nil {
		return shuttleengine.Launch{}, err
	}
	logger.Info("claudeengine: resolved the prompt-cache TTL", "role", spec.Role, "ttl", promptCacheTTL)
	if err := ValidateKeepWarm(claude); err != nil {
		return shuttleengine.Launch{}, err
	}
	if err := ValidateBatchingNudge(claude); err != nil {
		return shuttleengine.Launch{}, err
	}
	session := activeLaunch{Kind: sessionKind(spec.RowName, spec.Role, spec.ConfigRole), Model: modelKey(spec.Model)}
	resume := spec.ResumeSessionID != ""
	account, launched, launchID, err := c.resolveLaunchAccount(launchRequest{session: session, resumeRunDir: spec.ResumeRunDir, resume: resume, mayTakeReservation: !resume})
	if err != nil {
		return shuttleengine.Launch{}, err
	}
	if spec.Confined {
		account, launched, err = c.confinedLaunch(launched)
		if err != nil {
			return shuttleengine.Launch{}, err
		}
	}

	// An adopted run takes over an existing session; reject a malformed id before any artifact is written.
	sessionID := spec.ResumeSessionID
	if resume {
		if err := validateSessionID(sessionID); err != nil {
			return shuttleengine.Launch{}, err
		}
	} else {
		sessionID, err = newSessionID()
		if err != nil {
			return shuttleengine.Launch{}, fmt.Errorf("mint session id: %w", err)
		}
	}

	promptPath, err := filepath.Abs(filepath.Join(runDir, "prompt.md"))
	if err != nil {
		return shuttleengine.Launch{}, fmt.Errorf("resolve prompt path: %w", err)
	}
	// The launch argument is a pointer to prompt.md, so the prompt's own size never reaches the command line.
	pointer := launchPointer(promptPath)
	if len(pointer) > maxLaunchPromptBytes {
		return shuttleengine.Launch{}, fmt.Errorf(
			"launch pointer is %d bytes, over the %d-byte launch limit: the pane launch carries it as one command-line argument and Windows caps a process command line at 32,767 characters — shorten the run-directory path %q",
			len(pointer), maxLaunchPromptBytes, promptPath,
		)
	}
	loadsSkills := len(spec.Skills) > 0 && !spec.SkipSkillLoadTurn
	skillLoadMessage := ""
	if loadsSkills {
		skillLoadMessage = c.SkillLoadMessage(spec.Skills)
		if len(skillLoadMessage) > maxLaunchPromptBytes {
			return shuttleengine.Launch{}, fmt.Errorf(
				"skill-load message is %d bytes, over the %d-byte launch limit: the pane launch carries it as one command-line argument and Windows caps a process command line at 32,767 characters — name fewer or shorter skills than %v",
				len(skillLoadMessage), maxLaunchPromptBytes, spec.Skills,
			)
		}
	}
	// The python guard hook runs this binary by path, so a lym of another version on PATH never answers it.
	lymPath, err := LymBinary()
	if err != nil {
		return shuttleengine.Launch{}, fmt.Errorf("resolve the lym binary the python guard hook runs: %w", err)
	}
	if err := os.WriteFile(promptPath, []byte(spec.Prompt), 0o644); err != nil {
		return shuttleengine.Launch{}, fmt.Errorf("write prompt: %w", err)
	}

	// On Windows, convert the events path to git-bash POSIX form (backslash is git-bash's escape character).
	// On POSIX, pass it through unconverted.
	eventsPath := filepath.Join(runDir, "events.jsonl")
	eventsPathForHook := eventsPath
	if runtime.GOOS == "windows" {
		eventsPathForHook, err = shuttleengine.PosixPath(eventsPath)
		if err != nil {
			return shuttleengine.Launch{}, fmt.Errorf("convert events path to posix: %w", err)
		}
	}

	creelFlagDirForHook, err := c.creelFlagDirForHook()
	if err != nil {
		return shuttleengine.Launch{}, err
	}

	scope := c.sessionScopeFor(claude.SessionScope, spec.Skills, spec.Role, launched.ConfigDir)
	scope.Env = promptCacheTTLEnv(promptCacheTTL)
	maps.Copy(scope.Env, subagentEffortEnv(cfg.Agents, spec.ConfigRole))
	settingsJSON, err := buildSettings(eventsPathForHook, spec.Interactive, cfg, claude, spec.ForkSubagents, spec.DenyPublish, spec.ReadOnly, spec.AllowRawTmux, spec.ContextAfterCompaction, spec.TurnHookCommand, creelFlagDirForHook, spec.Advisor, spec.ContextCap, lymPath, scope)
	if err != nil {
		return shuttleengine.Launch{}, fmt.Errorf("build settings: %w", err)
	}
	if spec.ReadOnly {
		settingsJSON, err = addReadOnlyEditDeny(settingsJSON, spec.OutputFiles)
		if err != nil {
			return shuttleengine.Launch{}, fmt.Errorf("add the read-only edit deny to the settings: %w", err)
		}
	}
	machineDir, err := c.machineDir()
	if err != nil {
		return shuttleengine.Launch{}, err
	}
	statusLine := statusLineCommand(lymPath, launched.statusLineAccount(), machineDir, statusLineLaunch{
		kind:     sessionKind(spec.RowName, spec.Role, spec.ConfigRole),
		model:    modelKey(spec.Model),
		id:       cmp.Or(launchID, sessionID),
		activity: filepath.Join(filepath.Dir(promptPath), shuttleengine.ActivityStampFileName),
	})
	settingsJSON, err = addStatusLine(settingsJSON, statusLine)
	if err != nil {
		return shuttleengine.Launch{}, fmt.Errorf("add the status line to the settings: %w", err)
	}
	settingsPath := filepath.Join(runDir, settingsFileName)
	if err := os.WriteFile(settingsPath, settingsJSON, 0o644); err != nil {
		return shuttleengine.Launch{}, fmt.Errorf("write settings: %w", err)
	}
	if claude.BatchingNudge.Enabled {
		if err := writeBatchingNudgeState(filepath.Join(runDir, batchingNudgeStateFileName), claude.BatchingNudge); err != nil {
			return shuttleengine.Launch{}, fmt.Errorf("write batching nudge state: %w", err)
		}
	}

	// The env file path stays the native absolute path on every OS: Claude Code reads the file itself and runs its content in the Bash tool's shell.
	envFilePath, err := filepath.Abs(filepath.Join(runDir, envFileName))
	if err != nil {
		return shuttleengine.Launch{}, fmt.Errorf("resolve env file path: %w", err)
	}
	if err := os.WriteFile(envFilePath, []byte(envFileContentFor(runtime.GOOS)), 0o644); err != nil {
		return shuttleengine.Launch{}, fmt.Errorf("write env file: %w", err)
	}

	// The deny notice and the creel trust sentence ride one file, since the trust sentence holds a quote that not every shell passes through as an argument.
	appendPromptPath, err := filepath.Abs(filepath.Join(runDir, appendPromptFileName))
	if err != nil {
		return shuttleengine.Launch{}, fmt.Errorf("resolve append system prompt path: %w", err)
	}
	notice := buildDenyNotice(spec.Interactive, cfg, claude, spec.ForkSubagents, spec.DenyPublish, spec.ReadOnly, spec.AllowRawTmux)
	// The told Board dir is the hub's Bolt checkout, empty outside a hub.
	standing := shuttleengine.StandingPassages(c.dirs.Board, c.dirs.Anchor, "claude", spec.Role)
	var passages []string
	for _, passage := range standing.Passages {
		passages = append(passages, passage.Text)
	}
	subagentRule := subagentPassage(cfg.Agents, spec.ConfigRole, spec.Skills, promptCacheTTL)
	if subagentRule != "" {
		passages = append([]string{subagentRule}, passages...)
	}
	if err := os.WriteFile(appendPromptPath, []byte(appendPromptText(notice, passages)), 0o644); err != nil {
		return shuttleengine.Launch{}, fmt.Errorf("write append system prompt: %w", err)
	}

	bin := claudeBinary(claude)
	// sh selects pane-shell mechanics per OS (pwsh on Windows, posix elsewhere).
	sh := shell.ForGOOS()
	// A spec that names skills launches with the load message as its first turn, and the pointer goes out after the skills as Launch.PromptLine.
	launchArg, promptLine := pointer, ""
	if loadsSkills {
		launchArg, promptLine = skillLoadMessage, pointer
	}
	guardedLinks, err := c.accountGuardedLinks(launched)
	if err != nil {
		return shuttleengine.Launch{}, err
	}
	launchLine := buildLaunchCmd(sh, bin, launchArg, settingsPath, sessionID, resolvedModel, spec.Effort, appendPromptPath, envFilePath, promptCacheTTL, spec.RemoteControlName, account, resume, skipPermissions, spec.ForkSubagents)
	if err := writeLaunchedAccount(runDir, launched); err != nil {
		return shuttleengine.Launch{}, fmt.Errorf("write the launched account: %w", err)
	}
	recordLaunchLogin(runDir, launched)
	err = c.writeLaunchManifest(runDir, launchArtifacts{
		spec:             spec,
		cfg:              cfg,
		sessionID:        sessionID,
		configDir:        launched.ConfigDir,
		settingsPath:     settingsPath,
		appendPromptPath: appendPromptPath,
		launchLine:       launchLine,
		eventsPathPosix:  eventsPathForHook,
		lymPath:          lymPath,
		notice:           notice,
		subagentPassage:  subagentRule,
		standing:         standing,
	})
	if err != nil {
		return shuttleengine.Launch{}, err
	}
	return shuttleengine.Launch{
		Cmd:        launchLine,
		ResumeCmd:  buildResumeCmd(sh, bin, settingsPath, sessionID, resolvedModel, spec.Effort, appendPromptPath, envFilePath, promptCacheTTL, spec.RemoteControlName, account, skipPermissions, spec.ForkSubagents),
		SessionID:  sessionID,
		PromptLine: promptLine,

		RecordsSessionStarts: true,
		// The settings carry the PostToolUse, Stop and waiter hooks exactly when a creel flag directory was passed.
		CreelHooks:   creelFlagDirForHook != "",
		GuardedPaths: accountGuardedPaths(launched),
		GuardedLinks: guardedLinks,
	}, nil
}

// settingsFileName is the settings document a launch writes and names with --settings.
const settingsFileName = "settings.json"

// accountGuardedPaths answers the files of launched's config directory that lym trusts outside every tent:
// its plugin tree, its settings and, where the directory holds the account's real login, its credentials.
// A confined config directory holds a stand-in login its session may rewrite, which lym trusts nowhere.
// An account with no config directory answers none.
func accountGuardedPaths(launched launchedAccount) []string {
	if launched.ConfigDir == "" {
		return nil
	}
	paths := []string{
		filepath.Join(launched.ConfigDir, pluginsDirName),
		filepath.Join(launched.ConfigDir, accountSettingsFileName),
	}
	if launched.LoginDir == "" {
		paths = append(paths, filepath.Join(launched.ConfigDir, credentialsFileName))
	}
	return paths
}

// creelFlagDirForHook returns the creel flag directory a session's hooks test, empty for an engine told no hub board directory.
// On Windows it takes the git-bash POSIX conversion the hook commands need.
func (c *Claude) creelFlagDirForHook() (string, error) {
	if c.dirs.Board == "" {
		return "", nil
	}
	flagDir := shuttleengine.CreelFlagDir(c.dirs.Board)
	if runtime.GOOS != "windows" {
		return flagDir, nil
	}
	posix, err := shuttleengine.PosixPath(flagDir)
	if err != nil {
		return "", fmt.Errorf("convert creel flag directory to posix: %w", err)
	}
	return posix, nil
}
