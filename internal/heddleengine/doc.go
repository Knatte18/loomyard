// Package heddleengine holds heddle's instruction layers and renders them.
// Two layers hold entries of instruction text, each aimed at targets of a table that is this package's code.
// They render in this order: shipped, repository.
// The shipped layer is lym's own: shipped.json, embedded in the binary, read-only and changed only by a lym release.
// Two shipped entries come from markdown files instead, so their text is edited as markdown:
// `lym-glossary` from glossary-core.md, and `lym-board-policy` from board-policy.md.
// glossary-core.md holds the glossary's everyday terms, which every orch prompt carries;
// glossary.md holds the full glossary, which is read on demand and is no entry.
// The repository layer is heddle.json at the Bolt checkout's root, which the `lym heddle` verbs write.
// The file targets are the one place a per-worktree file lym seeds is declared, so a new such file is a new target.
// heddle.json carries a format version, which a save writes and a read keeps.
// placement-rules.md beside this file holds lym's rules for which layer and target an instruction belongs in.
//
// An entry may carry a condition, so an entry that fits only some repositories reaches only those.
// The one condition kind is a glob: the entry renders only where the repository tracks a file matching it.
// A render, a show and a session's passages check it against the repository at the worktree's anchor.
// The shipped `lym-notebooks` entry carries the condition `*.ipynb`.
//
// A file target is rendered into a git-excluded file at a worktree's anchor.
// The file sits beside the repository's own CLAUDE and AGENTS files.
// The claude-file target renders into CLAUDE.local.md, which a Claude session reads.
// The codex-file target renders into AGENTS.override.md, which a Codex session reads.
// The agents-file target is shared: it has no file of its own, and its entries render into both files.
// The codex-file target opens with the anchor's AGENTS.md when it exists.
// It never carries the anchor's CLAUDE.md, which is written for Claude Code alone.
//
// The claude-settings target is a JSON-object target, rendered into the anchor's `.claude/settings.local.json`:
// the settings every Claude session started in the worktree loads, one started by hand included.
// Each of its entries holds one JSON object, and an entry aimed at it names no text target.
// A render folds the entries in render order.
// Objects merge key by key at every depth, a later scalar replaces an earlier one, and lists join without repeats.
// The folded object merges into the file by the same rules, so a key the file holds that heddle never set stays.
// The render records the folded object in the scratch directory's heddle directory,
// and the next render takes out of the file what that record holds and no entry sets any more.
// The file holds no marker: heddle merges into whatever file is there, and leaves alone one holding no JSON object.
// A derived entry, `lym-agent-defaults`, follows the shipped ones at every render and in `show`:
// it sets `effortLevel` and the subagent effort variable to the default of the agents.yaml the worktree resolves,
// so a session started by hand runs at the effort lym's own launches default to.
// A setting that differs per session or role stays in the settings document a session is launched with.
//
// A skill target is a file target rendered as a project skill's SKILL.md under the anchor's `.claude/skills`.
// The file opens with the skill's frontmatter, its name and description fixed by the target's row, and then the marker.
// A Claude session started in the worktree lists the skill by its bare name, and a Codex session reads the file by path.
// The board-policy-skill target is the `board-policy` skill.
// The shipped `lym-board-policy` entry, embedded from board-policy.md, is lym's board policy's index:
// it names, for each kind of step, the `lym board policy` topic that prints the step's rules from a deployed spec.
// A repository entry aimed at the target adds a rule of the hub's own.
//
// The pattern-file target holds the repository's PATTERN rules, for a repository that keeps them out of git.
// It renders an overview into PATTERN.local.md, which is read beside a committed PATTERN.md,
// and the background of each entry that has one into a file of its own, `pattern.local/PATTERN-<name>.md`.
// A render writes only the ones whose text changed, and removes the background files no entry has any more.
// Each of its entries is one PATTERN entry, under the lower-cased ID as its slug and aimed at no other target.
// Its text is an optional `## <topic>` line, the one-line entry bullet, and the entry's background.
// ImportPatternEntries stores a committed PATTERN's entries.
// ApplyPatternChanges applies the changes a landed task declared: of an entry's rule, or of one place in its background.
// It refuses an edit of a background whose old text the background does not hold once.
//
// Heddle renders files at the Bolt checkout's root, beside heddle.json, one per thing a reader looks for;
// BoltFiles lists them.
// AGENT-FILES.md shows what a worktree's CLAUDE.local.md, AGENTS.override.md, PATTERN.local.md and pattern.local receive.
// SESSION-PROMPTS.md shows what every Claude and Codex session's prompt carries.
// BOARD-POLICY.md shows the board-policy skill as a worktree receives it, and CLAUDE-SETTINGS.md the Claude settings.
// ORCH.md shows what an orch session reads at its launch:
// the `orch-prompt` entries, then the orch role and its side files.
// HEDDLE.md indexes them: a section per file, listing each entry that feeds it by order, source and slug.
// They hold no state of their own:
// every `lym heddle` write, Bolt replay and hub config reconcile renders them all afresh.
// A dev build in a hub that is not its sandbox renders none of them, and no file target of the hub's worktrees.
// The orch role is not this package's: it comes from the reader InstallOrchRoleReader installs;
// with none installed ORCH.md is not written.
//
// A render overwrites any edit of a file it renders whole, and git shows no such edit in a worktree.
// RenderedFile tells such a file, so a guard can refuse the edit before it is made.
//
// A prompt target is read as passages appended to a session's system prompt, the shipped ones first.
// A prompt target reaches the sessions its row names by engine, by strand role, or both:
// `claude-prompt` reaches every Claude session, `codex-prompt` every Codex session and `orch-prompt` every orch session.
// The shared `agents-prompt` target has no engine or role of its own:
// its entries reach every session `claude-prompt` or `codex-prompt` reaches, the Claude orch included.
// An engine whose launch appends no passages delivers none of them.
// Each passage a session receives carries its entry's slug.
// A passage's Engine is empty when its entry reaches the session through a shared or engine-neutral target,
// so a comparison across engines asks for it, and names the engine when only a target aimed at that engine reaches it.
//
// A hub that sets heddle.lym_override renders a shipped entry with the text of its override.
// The override lives in heddle-lym-override.json beside heddle.json, so lym's own text is tuned there with no build.
// With the setting off every override is ignored.
// The override file is not claimed by heddle's Bolt replayer, so a commit of it replays as a plain cherry-pick.
//
// The package runs no git and is handed every path it reads or writes.
// heddle adds only the passages its layers hold, so lym's appended deny notice and creel sentence are not among them.
package heddleengine
