// Package heddlecli is the heddle module:
// `lym heddle list`, `get`, `set`, `remove`, `import-pattern`, `show`, `render` and `glossary`.
// They are the only way an operator writes or renders heddle's instruction entries.
// The repository's entries live in `heddle.json` in the hub's Bolt checkout.
// Every verb but `glossary` runs from a code worktree of a hub and resolves the hub through lymcwd.
// Heddle has no standalone mode.
//
// `glossary` prints lym's full glossary, which lym ships in its binary, and needs no hub.
// An orch session's prompt carries only the glossary's core, so the session reads the rest through this verb.
//
// # The verbs
//
// `list` prints every entry in render order with its slug, layer, order, targets and condition, without its text.
// The entries lym ships come first, then the repository's.
// A shipped entry an override replaces is marked overridden.
// An override file that does not load is reported in warnings and ignored.
// It prints in `file_targets` each file target and the files it renders into at a worktree's anchor.
// `get <slug>` prints one entry in full, a shipped entry with the text renders use.
// It lists in shadowed any later entry that shares its slug.
//
// `set <slug>` and `remove <slug>` change the repository's store, and refuse a new entry under a slug lym ships;
// an entry the store already holds under one stays open to both.
// With `--layer lym` they change the hub's override of a shipped entry instead, in its own file beside the store:
// `set` takes `--text-file` alone and is refused while the hub leaves heddle.lym_override off,
// and `remove` drops an override whatever the setting holds.
// `set` takes `--text-file <path>` (`-` reads stdin), `--order <n>`, `--targets <a,b>` and `--when-tracks <glob>`.
// It changes only the fields given; a new entry needs the first three.
// `--when-tracks` gives the entry its condition, so it renders only in a repository that tracks a file matching the glob;
// an empty glob clears it.
// An entry aimed at `claude-settings` holds one JSON object and names no text target beside it.
// An entry aimed at `board-policy-skill` adds a hub rule to the `board-policy` skill, after lym's own policy.
// Both take the Bolt write lock and load the file.
// They apply the change, save it, render `HEDDLE.md` and the files it indexes and release the lock.
// They then render every file target into every live worktree of the hub: the prime, beams and task pairs.
// So an agent in a running worktree takes the change at its next compaction instead of waiting for a hand render.
// A worktree git marks prunable, or one still being made in a worktree staging directory, is skipped.
// So is one whose path is not a direct child of the hub.
// They print the worktrees rendered in `rendered`.
// They print in `failed` each worktree whose render failed or left a file unwritten.
// Each failed worktree comes with its cause and the `lym heddle render <worktree>` way forward.
// They print in `render_warnings` the warnings of the rendered worktrees, each opening with its worktree's name,
// and the failure to list the hub's worktrees, in which case no worktree is rendered.
// A failed worktree does not fail the verb, since the change is saved.
// `--no-render` skips the worktree renders, for all but the last of a run of edits.
// Last, they start the board's detached Bolt sync.
// It commits what is dirty under the lock and pushes; starting it last keeps renders from waiting behind its lock.
// A refused change saves nothing, renders nothing and starts no sync.
// A failure to start the sync after the save does not fail the verb:
// it is logged and printed beside the result, naming `lym board sync` as the way to commit and push the saved file.
// Neither verb pulls or commits in the foreground.
// ChangeStore exposes the same write to another module's verb that keeps a heddle entry of its own;
// it renders no worktree.
// ChangeStoreAndRender renders them too, for a change the hub's running worktrees must read at once.
//
// `import-pattern` copies the entries of the current worktree's committed PATTERN into the store in one write.
// They are aimed at `pattern-file`, each with its topic and background file.
// It renders and syncs as `set` does and changes no file of the repository.
//
// `show <target>` prints what the target renders to now for the current worktree and writes nothing.
// It refuses the shared targets `agents-file` and `agents-prompt`, which have no text of their own.
// The refusal names the targets they render into to show instead.
//
// `render [<worktree>]` renders every file target into the named worktree of the current hub.
// The current worktree is the default.
// It then prints the files written and removed and the render's warnings.
// A worktree name is the last element of a path `lym fabric list` prints;
// a name matching no listed worktree, or only one git marks prunable, is refused.
//
// # Who may write
//
// The operator audience annotation is help text and denies nothing.
// Any lym caller in the hub can therefore change the text that later launches append to a session's system prompt.
// It also changes what later renders write into a worktree's anchor directory.
// A write lands only through the store's validation under the Bolt write lock,
// and the board's sync commits it to Bolt's history, where it can be read and reverted.
//
// # Wiring
//
// The pre-run refuses a cwd that is no drivable worktree of a hub, and a hub whose Bolt checkout is absent.
package heddlecli
