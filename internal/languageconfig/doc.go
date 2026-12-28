// Package languageconfig owns the hub-wide _lym/config/language.yaml.
// It holds the skills every code-writing or code-reviewing role loads after its agents.yaml list.
// It also holds the hub's structure-aware rename tools and the commands that prove those tools run.
//
// The module has three keys: language.skills, language.rename_tools and language.rename_checks.
// Each is an ordered list of strings.
// The first two are classified Guard and language.rename_checks is classified Executable.
// So a worktree's local override cannot set any of them.
// lym hard-codes no language: the template's lists are empty, and the operator names the hub's skills and rename tools.
//
// A `verify_tiers` key is retired and Guard-classified:
// a load ignores it, and a reconcile removes it from the hub file.
// The hub's tiers and gate lists live in gate.yaml.
//
// Load degrades to every list empty when no board directory is told or when the hub holds no language.yaml.
// An empty skills list leaves every role's skills as without the module.
// It never checks that a named skill exists.
// The list is the whole hub's; a session of a run loads of it what serves the languages its task touches.
//
// RenameScribeSkills rewrites a hub's file that still names scribe's former per-language comments and build skills.
// FlagSkillsOfSeveralLanguages flags a hub's list that a run now narrows to the languages of its task.
//
// A content failure is an unparseable file, a local override holding any key, or a value that is not a list of strings.
// An entry that is empty, has leading or trailing whitespace, or in language.rename_tools holds a line break is one too.
// A content failure returns an error marked configengine.ErrInvalid that wraps ErrUnusable.
// The error names the key where there is one and ends with the way forward:
// fix it with "lym config language" from the prime.
// Any other error is returned unwrapped.
//
// Each language.rename_tools entry is one rule.
// It names the hub's structure-aware rename tool for one language and how to run it.
// The empty list means no tool, so a plan with a symbol Rename pair is refused.
//
// A Go hub sets language.rename_tools to a rule built on gopls, such as:
//
//   - For a Go symbol, run `gopls rename -w <file>:#<offset> <new name>` for each symbol pair from the worktree root.
//
// A Python hub runs rope through uv, which puts rope in a cached environment of its own.
// The project's dependencies stay unchanged, and rope needs no install:
//
//   - For a Python symbol, rename it with rope through `uv run --no-project --with rope python <script>`.
//     Run it from the worktree root, one rope rename per symbol pair.
//
// A Python-based rename tool needs shuttle.deny_python off, since the shell guard's python row refuses it otherwise.
// The switch does not lift the shell guard's foreign-script row.
// That row still refuses a run session Python when the hub's rows all list source extensions and none is python.
//
// Each language.rename_checks entry is a shell command that exits 0 only when a tool the rules name runs.
// For the rule above it is `uv run --no-project --with rope python -c "import rope"`.
// CheckRenameTools runs them in order before a batch holding a symbol Rename pair begins,
// and the first that fails refuses the batch, naming the command and its output.
// The empty list runs no check.
// When language.rename_tools lists a rule, such a batch then goes ahead with a warning that the tool was not checked.
// In a hub a check runs with the variables of the env module.
//
// Load never resolves cwd itself: the caller hands it the directories (see PATTERN-cwd-resolution).
package languageconfig
