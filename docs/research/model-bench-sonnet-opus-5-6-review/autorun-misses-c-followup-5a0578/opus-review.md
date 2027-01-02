---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    origin: lens:code-affected-set
    location: internal/autorunfiles/definitions.go:20
    summary: "`skillsDir` declares `.claude/skills` again, although `agentconfig.ProjectSkillsDir` already owns that path, which breaks PATTERN-code-conventions."
    fix: "In internal/autorunfiles/definitions.go, delete the `skillsDir` constant with its comment, import `github.com/Knatte18/loomyard/internal/agentconfig`, and use the exported constant `agentconfig.ProjectSkillsDir` in `definitionDirs` and in `inStartingSkill`. `go list -deps ./internal/agentconfig` does not list `autorunfiles`, so no import cycle arises."
  - id: F2
    severity: MEDIUM
    class: design
    origin: handler
    location: internal/autorunfiles/definitions.go:121
    summary: "A header whose opening `---` is followed by a no-break space, form feed or vertical tab is read as no header, so hooks declared in it pass as plain text."
    fix: "In `markdownStarts` (internal/autorunfiles/definitions.go), accept the opening line as a marker when it is `---` followed only by white space in the wide sense: trim its right end with `strings.TrimRightFunc`, using a function that is true for `unicode.IsSpace` and for U+FEFF. Leave the test of the closing line as it is, since a wider closing marker could end the header before a key that Claude Code still reads. Add one file to the `Hooks` row of `TestPresentJudgesDefinitionsByContent` whose first line is `---` and a no-break space and whose header declares `hooks`. Unverified: which of the header patterns in the installed Claude Code reads skill, agent and command files."
  - id: F3
    severity: MEDIUM
    class: scope
    origin: lens:code-scope
    location: internal/autorunfiles/definitions.go:34
    summary: "`allowed-tools` and `permissionMode` count whatever their value, so an edit of a plain-text skill with `allowed-tools: Read, Grep` or an agent with `permissionMode: plan` halts the landing."
    fix: "In internal/autorunfiles/definitions.go, take `allowedtools` and `permissionmode` out of the keys that count by presence and judge their values. A tool grant is harmless only when it is a string split on commas and white space, or a list of strings, and every entry is exactly `Read`, `Grep` or `Glob`. A mode is harmless only when it is the string `default`, `manual` or `plan`. Count every other value, an entry with a parenthesis and a value of another type included. Add a skill with `allowed-tools: Read, Grep` and an agent with `permissionMode: plan` to the `PlainDefinitions` row of `TestPresentJudgesDefinitionsByContent`, and say in internal/autorunfiles/doc.go that a grant counts unless it covers reading alone."
  - id: F4
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: internal/autorunfiles/autorunfiles.go:56
    summary: "When a change replaces a folder under a definition directory with a file of the same name, `Lstat` of the deleted path gives ENOTDIR, and both the landing and `lym loom autorun-approve` fail with a read error."
    fix: "In `Present` (internal/autorunfiles/autorunfiles.go), skip the path also when `errors.Is(err, syscall.ENOTDIR)` holds, beside the `fs.ErrNotExist` test, since the path is then absent from the worktree."
  - id: F5
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: internal/autorunfiles/definitions.go:45
    summary: "A change that replaces a skill link with a real folder of plain text halts, because the deleted link's path now names an ordinary directory and every non-regular path counts."
    fix: "Let a directory at a definition path pass when it is an ordinary folder: it holds no `.git` entry and another path of the `paths` given to `Present` lies beneath it, so its files are judged by their own paths. Keep counting every other directory, so that a nested repository counts, also one not checked out, which is an empty folder with no `.git`. This needs `Present` to hand the paths, or the answer, to `definitionStarts`. Links keep counting."
  - id: F6
    severity: LOW
    class: consistency
    origin: lens:code-affected-set
    location: internal/landingshed/autorun.go:111
    summary: "The halt reason and the `autorun-approve` help describe only files known by path, so an operator halted by an unparsable header or by a script in a starting skill's folder is not told why the file counts."
    fix: "In the halt reason of `autorunStop` (internal/landingshed/autorun.go), add a clause saying that a skill, agent or command file is listed when it or its skill's folder declares hooks, MCP servers or tool grants, holds an inline command, is a link or has a header that does not parse, and that correcting such a header clears the halt. Keep the way-forward clause. Add one sentence to the `Long` text of `autorunApproveCmd` (internal/loomcli/autorunapprove.go) saying that a skill, agent or command file counts by its content."
  - id: F7
    severity: LOW
    class: consistency
    origin: lens:code-affected-set
    location: internal/autorunfiles/doc.go:5
    summary: "The package doc still says the list is the one place that names these files and that a new trigger is one more entry, and its last line names directory links alone, although a file link that landed earlier leaves the same gap."
    fix: "In internal/autorunfiles/doc.go, limit the sentence that opens `The list is the one place lym names these files` to files known by their path, and change the last sentence to cover a definition reached through any link that landed earlier, to a file or to a directory."
---

# Code review, round 1

The content check does what the board entry asks, and the halt and `lym loom autorun-approve` share one list.
One finding blocks: a path constant declared a second time, which a repository rule forbids.
Its effect at run time is nil.

`lym gate test` passed: tier0 ran 14113 tests with none failed and 368 skipped, and the guard tests of tier0 and tier1 passed.
I ran no session with a definition file, so what Claude Code and Codex do rests on their documentation and on the patterns named under F2.
A subagent read the pages, and parts of them, most of the Codex ones included, reached me only as summaries.

### [BLOCKING] The skills directory is declared twice

**Location:** `internal/autorunfiles/definitions.go:20`

**Issue:** `PATTERN-code-conventions` asks for one named constant, "declared once and referenced everywhere, never a repeated literal".
`internal/agentconfig/boardpolicyskill.go:7` already declares `ProjectSkillsDir = ".claude/skills"`,
and `claudeengine/usersetup.go`, `codexengine/skillload.go` and `heddleengine/target.go` use it.
The severity comes from the directive that every violation of a listed constraint blocks.

### [MEDIUM] A header opened with unusual white space passes as plain text

**Location:** `internal/autorunfiles/definitions.go:121`

**Issue:** `isMarker` trims only blanks, tabs and carriage returns.
A first line of `---` and a no-break space, form feed or vertical tab is then no marker, and `markdownStarts` returns false without reading the keys.
The installed Claude Code, 2.1.358, holds the pattern `^---\s*\n([\s\S]*?)---\s*\n?`, whose `\s` accepts all three.
It also holds a stricter pattern that accepts only blanks and tabs, and I could not tell which one reads these files.
The entry says to take the reading that halts where a question is open, and `inlineCommand` in the same file already allows for such white space.

### [MEDIUM] Harmless grants halt a plain-text edit

**Location:** `internal/autorunfiles/definitions.go:34`

**Issue:** `hasStartingKey` looks at the key and never at its value.
The entry asks not to halt an edit of a plain-text skill, agent or command where that can be told apart reliably.
A grant of `Read`, `Grep` or `Glob` runs no command, and the modes `default`, `manual` and `plan` lift nothing, so these can be told apart.
Counting other grants fits the package's own rule on files that let a program run commands without asking.

### [LOW] A folder replaced by a file fails the landing

**Location:** `internal/autorunfiles/autorunfiles.go:56`

**Issue:** The change deletes `.claude/skills/foo/SKILL.md` and adds a file `.claude/skills/foo`.
`Lstat` of the old path then gives ENOTDIR, which `fs.ErrNotExist` does not match, so `Present` returns an error.
`lym loom autorun-approve` makes the same call, so approving is no way out.
The replaced code had this fault for listed paths, and the diff extends it to every definition path.

### [LOW] A link replaced by a plain folder halts

**Location:** `internal/autorunfiles/definitions.go:45`

**Issue:** Git lists the deleted link by its own path, and that path is now an ordinary directory.
`definitionStarts` counts everything that is not a regular file, so the landing halts though every file in the folder is plain.
The approval then holds at that head alone, since `allRegularFiles` is false for a directory.

### [LOW] The halt does not say why a definition file counts

**Location:** `internal/landingshed/autorun.go:111`

**Issue:** The reason says a program runs or obeys each file when it opens the directory or starts a session there.
A skill's inline command runs when the skill is rendered, a script is listed only for the folder it lies in, and an unparsable header starts nothing known.
The remedy for the last, quoting a colon, stands only in the change description.
The help of `lym loom autorun-approve` gives path-listed examples alone.

### [LOW] Two sentences of the package doc do not match the code

**Location:** `internal/autorunfiles/doc.go:5`

**Issue:** Definition files are named by `definitionDirs`, `startingKeys` and `inlineCommand`, not by the list, so a new trigger there is no new entry in it.
The last sentence names directory links alone.
When `SKILL.md` is itself a link that landed earlier, a change to its target outside the definition directories is not counted either.

## Verdicts on the focus questions

- **Forms read as plain:** the header shape of F2. The inline-command pattern covers every form the documentation and the installed program's patterns show.
- **Plain files halted:** F3 and F5. A quoted example of an inline command halts too, which is right: the documentation does not exempt examples.
- **Layouts:** links at each level, the `.claude` directory included, nested and differently cased directories and plugin folders are counted. The gap for links that landed earlier is documented, bar what F7 names.
- **Approval:** it holds only while the listed files stand unchanged. A file whose verdict turns to starting after the approval is not listed, so it halts.
- **Texts and callers:** F6 and F7. `Touched` has one production caller, and `sharesPath` covers what it no longer sees.
- **Claims about Claude Code and Codex:** none is contradicted by the pages read. The Codex page lists no hooks for agent files and does not say what happens to one that declares them, so halting is right.

## Rejected

- An unparsable header should land, since the documentation says its fields are ignored: the YAML parser here may reject what Claude Code's accepts, so the halting reading fits the entry.
- `sandbox_mode`, `approval_policy` and `model_providers` in a Codex agent file read as plain: the page says such a file cannot override the parent's permissions or provider.
- `initialPrompt` in an agent file reads as plain: it is submitted only when the agent runs as the main session agent, through `--agent` or the `agent` setting, and the project's settings files are already listed.
- The check reads the worktree and not the commit, so an agent could hide a difference from git: the check before this diff trusted the worktree in the same way, and Finalize refuses a visibly dirty one before a merge-in.
- The commit has no `Root-Cause:` trailer: the entry asks to close a coverage gap that was accepted on purpose, not to fix a bug.
- `TestPresentJudgesDefinitionsByContent` is a new top-level test: the package's one table matched paths alone, so none covered file content.
- `docs/research/harness-needs-web.md` and `docs/research/tent-files-lym-acts-on.md` describe an older list: both were out of date before this diff.
