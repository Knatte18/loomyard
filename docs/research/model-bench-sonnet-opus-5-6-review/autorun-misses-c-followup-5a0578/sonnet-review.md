---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    location: "internal/autorunfiles/definitions.go#skillsDir"
    summary: "The diff repeats the literals .claude/skills and SKILL.md instead of one named constant, which PATTERN-code-conventions forbids"
    fix: "In internal/autorunfiles/definitions.go, delete the const skillsDir and use agentconfig.ProjectSkillsDir (declared in internal/agentconfig/boardpolicyskill.go) where skillsDir is used, in definitionDirs and inStartingSkill. Add an exported const SkillFileName = \"SKILL.md\" with a docstring to internal/agentconfig, use it in definitions.go, and replace the two local skillFileName = \"SKILL.md\" constants in internal/shuttleengine/claudeengine/usersetup.go and internal/shuttleengine/codexengine/skillload.go with it."
    origin: "lens:code-affected-set"
  - id: F2
    severity: LOW
    class: design
    location: "internal/autorunfiles/definitions.go#startingKeys"
    summary: "An agent with permissionMode plan, default or manual halts the landing, though these values lift no approval and can be told apart by value"
    fix: "In internal/autorunfiles/definitions.go, make hasStartingKey ignore the permissionmode key when its value is the string plan, default or manual; every other value, a non-string one included, still counts. Say so in the docstrings of startingKeys and hasStartingKey, and change 'grants tools or a permission mode' in internal/autorunfiles/doc.go to say a permission mode that lets commands run without asking. Add an agent file with permissionMode: plan to the PlainDefinitions row of TestPresentJudgesDefinitionsByContent."
    origin: handler
  - id: F3
    severity: LOW
    class: design
    location: "internal/autorunfiles/autorunfiles.go#Present"
    summary: "A deleted definition whose parent folder is now a regular file makes Lstat return ENOTDIR, so the landing and autorun-approve fail instead of skipping the deletion"
    fix: "In Present in internal/autorunfiles/autorunfiles.go, skip the path when errors.Is(err, fs.ErrNotExist) or errors.Is(err, syscall.ENOTDIR)."
    origin: "lens:code-correctness"
  - id: F4
    severity: LOW
    class: consistency
    location: "internal/autorunfiles/doc.go:5"
    summary: "The package doc still says the list is the one place lym names these files, but definitions.go now names definition directories and starting keys outside it"
    fix: "In internal/autorunfiles/doc.go, replace 'The list is the one place lym names these files: a newly found trigger file is one more entry.' with 'This package is the one place lym names these files: a newly found trigger file is one more entry in it.'"
    origin: "lens:code-affected-set"
  - id: F5
    severity: LOW
    class: consistency
    location: "internal/autorunfiles/doc.go:16"
    summary: "The documented gap names only a directory link, but a definition reached through a file link that landed earlier is not caught either"
    fix: "In internal/autorunfiles/doc.go, change 'Neither is a definition reached through a directory link that landed earlier.' to 'Neither is a definition reached through a file or directory link that landed earlier.'"
    origin: handler
---

The diff makes the change the entry asks for.
One repository rule is broken, and the other findings are small.

`lym gate test` ran no failing test and no build failure: tier0 and the guard tests passed their tests.
It exited 1 on a test-count budget finding for `internal/autorunfiles`, which declares 4 tests against 2 at the merge base.
The gate decides that, so it is no finding here.
The change description already states why the new test is needed,
and the way forward the gate names is `lym gate baseline raise internal/autorunfiles --reason <why>`.

### [BLOCKING] Skill directory and skill file name are repeated literals

**Location:** `internal/autorunfiles/definitions.go` (`skillsDir`, `skillFileName`)

**Issue:** `skillsDir = ".claude/skills"` declares again what `agentconfig.ProjectSkillsDir` already names.
`skillFileName = "SKILL.md"` adds a third copy beside those in `claudeengine` and `codexengine`.
`PATTERN-code-conventions` asks for "one named constant, declared once and referenced everywhere".

### [LOW] Restrictive permission modes halt a landing

**Location:** `internal/autorunfiles/definitions.go` (`startingKeys`, `hasStartingKey`)

**Issue:** The key counts whatever its value, so an agent with `permissionMode: plan` halts.
The Claude Code documentation names `plan` as a mode and `manual` as an alias for `default`.
The entry asks not to halt a plain-text edit "where that can be told apart reliably".

### [LOW] A deletion under a folder turned into a file fails the check

**Location:** `internal/autorunfiles/autorunfiles.go` (`Present`)

**Issue:** `.claude/skills/x/SKILL.md` deleted and `.claude/skills/x` added as a file gives ENOTDIR,
which `errors.Is(err, fs.ErrNotExist)` does not match.
The operator cannot approve past the error, since `autorun-approve` reads the same way.

### [LOW] Package doc still calls the list the one place

**Location:** `internal/autorunfiles/doc.go:5`

**Issue:** `definitionDirs`, `startingKeys` and `inlineCommand` in `definitions.go` now also decide which files count.

### [LOW] Package doc names only the directory link gap

**Location:** `internal/autorunfiles/doc.go:16`

**Issue:** A landed link at `.claude/skills/x/SKILL.md` to a file elsewhere leaves later changes to that file uncounted,
since its path is neither listed nor under a definition directory.

## Rejected

- `lens:code-scope`, `allowed-tools` halts even with a narrow grant: the key lifts approval prompts, the package already counts files that do, and telling a harmless grant from a harmful one by its value is not reliable.
- `lens:code-correctness`, an ordinary directory at a changed path counts: it takes a link or nested repository replaced by a folder, halting is the safe reading there, and an approval at that head lands it.
