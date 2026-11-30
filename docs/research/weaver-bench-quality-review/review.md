---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: consistency
    location: internal/shuttleengine/codexengine/manifest.go:18
    summary: "The manifest keys both engines must agree on are declared twice, once in each engine's manifest.go, against PATTERN-code-conventions' one named constant rule"
    fix: "In internal/shuttleengine/manifest.go, beside WebsterForkDenyKey, declare exported constants PromptEngineKey (prompt-engine), HandWrittenPromptKey (hand-written), QuestionDenyKey (question-deny), BatchingNudgeKey (batching-nudge), DenyNoticeKey (deny-notice), CreelTrustKey (creel-trust), SubagentPassageKey (subagent-passage) and HeddleFileKeyPrefix (heddle-file/), each with a comment. Delete the duplicated constants from claudeengine/manifest.go and codexengine/manifest.go and use the shuttleengine ones there. Keep codex's sandboxKey where it is. Both engine files already import shuttleengine, and a search of internal/ found none of these names in use."
    origin: lens:code-affected-set
  - id: F2
    severity: BLOCKING
    class: consistency
    location: internal/shuttleengine/claudeengine/capabilities.go:35
    summary: "The diff declares localInstructionFileName for CLAUDE.local.md while InstructionFiles in the same package still repeats that literal and CLAUDE.md"
    fix: "In claudeengine/capabilities.go make InstructionFiles return []string{instructionFileName, localInstructionFileName}. Both constants are package claudeengine (usersetup.go and manifest.go)."
    origin: lens:code-affected-set
  - id: F3
    severity: BLOCKING
    class: consistency
    location: internal/heddleengine/target.go:68
    summary: "The new Engine values on the claude-file and codex-file rows repeat the claude and codex literals the prompt rows already spell, so each engine name is a repeated literal in the table"
    fix: "In heddleengine/target.go declare unexported constants claudeEngineName and codexEngineName in a const block, and use them as the Engine value of every targetTable row that names an engine (claude-file, codex-file, claude-prompt, codex-prompt)."
    origin: handler
  - id: F4
    severity: BLOCKING
    class: consistency
    location: internal/shuttlecli/manifest.go:113
    summary: "The way forward for a missing item, with the path internal/shuttleengine/codexengine, is spelled in the verb and again in the parity test's missingItemWayForward"
    fix: "Declare an exported constant MissingItemWayForward in internal/shuttleparity/parity.go with the text of missingItemWayForward. Build the verb's refusal in shuttlecli/manifest.go from it, keeping the 'and run no Codex bench of this seat until the verb passes' tail. Delete missingItemWayForward from shuttleparity/fixture_test.go and use the constant in seats_test.go and producers_test.go."
    origin: handler
  - id: F5
    severity: MEDIUM
    class: design
    location: internal/shuttleparity/fixture_test.go#newParityFixture
    summary: "The parity fixture writes no repository CLAUDE.md and no gate refuse_raw list, so dropping Codex's delivery of either does not fail the parity test, which the acceptance criterion says it must"
    fix: "In newParityFixture write a repository CLAUDE.md at the anchor, so the project_doc_fallback_filenames delivery is compared. Also exercise the pointer delivery with a CLAUDE.md that codexengine's claudeFileIsUnread reports unread, such as a root CLAUDE.md beside a root AGENTS.md above a sub-folder anchor (Location.AnchorRel). Write a gate config layer with a non-empty refuse_raw so the refuse-raw guard row is in both manifests. Unverified: that every seatTables builder still builds with a sub-folder anchor, which other keys a gate config layer must hold to load (the builders' gateTiers reads it too), and that the parity tests fail once each delivery is removed."
    origin: lens:code-tests
  - id: F6
    severity: MEDIUM
    class: design
    location: cmd/lym/main.go:182
    summary: "No test fails if the installed passage reader drops or swaps FileEntries, because the conversion lives in a closure installed only outside tests"
    fix: "Move the closure body into a named function of package main with the shuttleengine.PassageReader signature, install that function, and add a tier0 test over a temporary Bolt directory whose heddle.json holds one prompt entry and one file entry, asserting each lands in Standing.Passages and Standing.FileEntries with its slug and engine. Unverified: that heddleengine's locked read works from the cmd/lym test binary without spawning git, and that the test fails once the conversion is broken."
    origin: lens:code-tests
  - id: F7
    severity: MEDIUM
    class: design
    location: internal/shuttlecli/manifest.go#currentWorktreeReport
    summary: "The verb's production wiring is untested, so building the engines with shuttleengines.New, which runs plugin hooks and the sandbox probe D10 forbids, passes every test"
    fix: "Move the engine construction of currentWorktreeReport into a named function of shuttlecli that returns the set from NewWithSeams, call it from currentWorktreeReport, and add a tier0 test over a temporary anchor with an installed plugin holding a session-start hook and codex.yaml sandbox_mode auto: Prepare of the codex engine must list that plugin context omitted with shuttleengine.ErrHookUnrun's text and a workspace-write sandbox setting. The fixture in internal/shuttleengines/codexlaunch_test.go shows the files a Codex Prepare needs. Unverified: that the test fails without spawning anything once the wiring is broken."
    origin: lens:code-tests
  - id: F8
    severity: MEDIUM
    class: design
    location: internal/shuttleengine/claudeengine/manifest_test.go#TestPrepare_WritesTheManifest
    summary: "Claude's instruction-source keying is tested only with the anchor as repository root; the root-relative key of a sub-folder anchor and the no-repository case have no row"
    fix: "Add two rows to TestPrepare_WritesTheManifest: one with the anchor in a sub-folder of the repository, asserting the keys CLAUDE.md for the root file and sub/CLAUDE.md for the anchor's; one with no .git at or above the anchor, asserting the anchor's CLAUDE.md is the only instruction-source besides heddle file entries, the global file being absent. The rows need engineWithAnchor's anchor to be movable, which was not checked; and that each row fails once the keying is broken is unverified."
    origin: lens:code-tests
  - id: F9
    severity: LOW
    class: design
    location: cmd/lym/main.go:188
    summary: "A failed second store read for FileEntries discards the passages already read, so the session launches with no standing passages"
    fix: "In the passage reader, when renderer.FileEntries fails, log it with logger.Warn (already imported in main.go), naming `lym heddle list` as the way to inspect the store, and return the Standing with the converted passages and no FileEntries instead of an error."
    origin: lens:code-correctness
  - id: F10
    severity: LOW
    class: scope
    location: pattern/PATTERN-engine-parity.md:55
    summary: "Card 9 asks the background for lym shuttle manifest and its bounds, but it states only that no lasting copy is kept"
    fix: "Under the '## lym shuttle manifest' heading add the bounds the verb's Long states: it starts no session and runs no plugin hook or sandbox probe; it writes nothing outside its temporary directory but the Codex home a Codex Prepare readies; plugin contexts are listed unrun and only a run's record says whether one was delivered; the developer-instructions size check leaves out plugin contexts, so a seat it passes can still be refused at a real launch."
    origin: lens:code-affected-set
  - id: F11
    severity: LOW
    class: consistency
    location: internal/shuttleengine/codexengine/manifest.go#directoriesDownTo
    summary: "directoriesDownTo is copied verbatim into both engines, though both must walk the same directories for their instruction-source keys to match"
    fix: "Move the function to internal/shuttleengine/manifest.go as exported DirectoriesDownTo with its doc comment, delete both engine copies and call the shared one."
    origin: handler
  - id: F12
    severity: LOW
    class: design
    location: internal/shuttleengine/claudeengine/manifest_test.go
    summary: "No test of either engine pins that a manifest that cannot be written refuses the launch and names its path"
    fix: "In each engine's Prepare tests add a case that creates a directory at <runDir>/manifest.json before Prepare and asserts an error naming that path (a row or subtest of TestPrepare_WritesTheManifest in claudeengine and codexengine). Unverified: that a directory there makes state.WriteJSON fail, and that the case fails once the error is swallowed."
    origin: lens:code-tests
  - id: F13
    severity: LOW
    class: design
    location: internal/shuttleparity/seats_test.go#TestSeats_CodexManifestHoldsClaudes
    summary: "The parity test never asserts the reference manifests hold anything, so a channel the fixture or Claude stops producing leaves parity silently"
    fix: "In TestSeats_CodexManifestHoldsClaudes collect the channels of every seat's Claude manifest and, after the subtests, assert each compared channel appears at least once: prompt-engine, edit-directive, standing-passage, instruction-source, skill-load, skill-listing, plugin-context, guard, batching-nudge and notice. The subtests are not parallel, so the collection needs no lock. Unverified: that the assertion fails once a channel is dropped."
    origin: lens:code-tests
  - id: F14
    severity: LOW
    class: design
    location: internal/shuttleparity/seats_test.go#TestSeats_CodexManifestHoldsClaudes
    summary: "Nothing fails if buildBurlerTables stops building the assistant or fanned burler seats"
    fix: "In TestSeats_CodexManifestHoldsClaudes assert that the built seats include, for both the solo and the fanned profile, the assistant seat, and that the fanned profile's seats set ForkSubagents. Read the seat names from the built catalog's naming (seatengine.SeatRole over the burler role prefixes) when writing them; the exact names were not established here, nor that the assertion fails once the options are removed."
    origin: lens:code-tests
  - id: F15
    severity: LOW
    class: design
    location: internal/shuttleengine/manifest_test.go#TestRunner_Start_KeepsTheManifestCopy
    summary: "No row pins that a launch failing before its run record is saved leaves no manifest copy"
    fix: "Add a row whose Prepare writes a record and whose strand registration fails through the fake reed, asserting Start errors and no manifests directory exists. Unverified: that fakeReed can fail AddStrand, and that the row fails once copyManifest moves above the registration."
    origin: lens:code-tests
---

Reviewed `git diff 299da4d9b1abffee64afc39f5e55dac56797c028..HEAD` against the decision record and the plan.
The branch builds D1 and D10, and the declared `PATTERN-engine-parity` change landed.
The blocking findings are all breaks of `PATTERN-code-conventions`' named-constant rule.
No build or test was run in this round.
The board entry was not read: `lym board get` found no task under the slug tried.

### [BLOCKING] Manifest keys declared once per engine

**Location:** `internal/shuttleengine/codexengine/manifest.go:18`, `internal/shuttleengine/claudeengine/manifest.go:23`
**Issue:** The comparison matches by key, so a key edited in one engine alone makes the item read as missing.
`WebsterForkDenyKey` is already shared this way; the other keys are not.

### [BLOCKING] CLAUDE.local.md spelled twice in claudeengine

**Location:** `internal/shuttleengine/claudeengine/capabilities.go:35`
**Issue:** The new `localInstructionFileName` constant leaves the older literal in place.

### [BLOCKING] Engine names repeated in heddle's target table

**Location:** `internal/heddleengine/target.go:68`
**Issue:** `claude` and `codex` are each spelled on two rows once the file rows gain `Engine`.

### [BLOCKING] Missing-item way forward spelled twice

**Location:** `internal/shuttlecli/manifest.go:113`, `internal/shuttleparity/fixture_test.go`
**Issue:** The same sentence and package path are written in the verb and in the test, so a move of the package must find both.

### [MEDIUM] Parity fixture leaves two Codex deliveries unexercised

**Location:** `internal/shuttleparity/fixture_test.go#newParityFixture`
**Issue:** The file map holds `CLAUDE.local.md`, `AGENTS.override.md` and a global `CLAUDE.md`, but no repository `CLAUDE.md` and no gate config.
The Codex engine's own test covers the `CLAUDE.md` items; the acceptance criterion asks the parity test to fail.

### [MEDIUM] Production passage reader untested

**Location:** `cmd/lym/main.go:182`
**Issue:** The parity and engine tests install their own readers, and the real conversion into `Standing` runs only outside tests.

### [MEDIUM] Verb wiring untested

**Location:** `internal/shuttlecli/manifest.go#currentWorktreeReport`
**Issue:** `TestManifestCmd` stubs `manifestReport`, so D10's no-hook, no-probe bound is pinned for the parity test's engine set and not for the verb's.

### [MEDIUM] Claude instruction-source keys tested only at the repository root

**Location:** `internal/shuttleengine/claudeengine/manifest_test.go#TestPrepare_WritesTheManifest`
**Issue:** Card 3's root-relative keys below the root and its no-repository case have no row.

### [LOW] File-entry read failure drops the passages

**Location:** `cmd/lym/main.go:188`
**Issue:** `FileEntries` takes the Bolt lock a second time, and its error returns the zero `Standing`.
The file entries serve only the manifest, while the passages reach the session.

### [LOW] PATTERN background omits the verb's bounds

**Location:** `pattern/PATTERN-engine-parity.md:55`
**Issue:** Only the no-lasting-copy bound is stated.

### [LOW] Directory walk duplicated across engines

**Location:** `internal/shuttleengine/codexengine/manifest.go#directoriesDownTo`, `internal/shuttleengine/claudeengine/manifest.go#directoriesDownTo`
**Issue:** The two bodies are identical.

### [LOW] Manifest write failure untested

**Location:** `internal/shuttleengine/claudeengine/manifest_test.go`
**Issue:** Cards 3 and 4 say a write failure refuses the launch with the path; no case drives it.

### [LOW] Reference manifests never asserted non-empty

**Location:** `internal/shuttleparity/seats_test.go#TestSeats_CodexManifestHoldsClaudes`
**Issue:** `Compare` over an empty reference manifest reports nothing.

### [LOW] Burler assistant and fanned seats not pinned

**Location:** `internal/shuttleparity/seats_test.go#TestSeats_CodexManifestHoldsClaudes`
**Issue:** The literal scan is static, so it passes whether or not `Build` reaches the assistant seat.

### [LOW] No-copy-on-failed-launch unpinned

**Location:** `internal/shuttleengine/manifest_test.go#TestRunner_Start_KeepsTheManifestCopy`
**Issue:** Every row starts successfully.

## Rejected

- code-correctness 2, `FindRoot` errors other than no-repository: every error `dotgit.Read` returns wraps `ErrNotRepository` (`internal/dotgit/dotgit.go`), so the fallback takes only that case.
- code-correctness 3, no fan in `lenses.yaml`: fan names resolve from the embedded template, so reaching an empty set takes a hub that removes every fan; the builder then reports its error by name.
