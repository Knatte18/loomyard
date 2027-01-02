---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    origin: lens:code-correctness
    location: lymnet/farmcaller/nugetfreshness.go#newestInput
    summary: "Only the nearest file of each shared name is compared, so a version raised in an outer Directory.Packages.props goes unseen when the inner one imports it in the unquoted GetPathOfFileAbove form."
    fix: "In lymnet/farmcaller/nugetfreshness.go, let newestInput also compare the age of every file named in sharedBuildFiles in the project's directory and in each directory above it. Widen settingsFilesAbove into one function that takes the names to look for, and call it with nugetConfigNames and sharedBuildFiles together. An outer file MSBuild does not read then costs one restore at most, since stampRestored reads the same newestInput. Leave rootBuildFiles as it is, since referencedProjects and the lock comparison read its items. Then correct the texts that say otherwise: the doc comment of newestInput, and in lymnet/farmcaller/doc.go the sentence that names the nearest Directory.Build.props, Directory.Build.targets and Directory.Packages.props."
  - id: F2
    severity: MEDIUM
    class: design
    origin: lens:code-correctness
    location: lymnet/farmcaller/nugetconfiguration.go#resetLocks
    summary: "A lock file written back after a failed restore gets the present time, so an out-of-date lock file whose fit only MSBuild can tell reads as current on the next call."
    fix: "Keep each lock file's modification time beside its content in restoreFileState (readRestoreFiles fills it in readLock), and in resetLocks set that time with os.Chtimes after the os.WriteFile that writes the content back. Return a failed Chtimes as the write's error is returned. Both callers, runRestore and resetRestore, take before from readRestoreFiles, so both then keep the time."
  - id: F3
    severity: MEDIUM
    class: design
    origin: lens:code-affected-set
    location: lymnet/farmcaller/nugetconfiguration.go#propertiesOfDotnetCommands
    summary: "The call's own arguments and targets stand raw in RunCommand.Words but are parsed as shell text, so a semicolon, ampersand, bar, space or quote in one cuts a property or hides those after it."
    fix: "Let RunCommand in lymnet/farmcaller/dependencies.go say how many of its last Words are raw, in a new field that farmCommands in internal/gatecli/farmlanguage.go sets to the number of call.targets and run.args it appends. In propertiesOfDotnetCommands, pass only the words before those to shellWords, then read each raw word as one word of the last command of that text, with its characters unchanged; that command must not be ended before the raw words are read. Words itself stays as it is, so namedBuildFiles and uvcommand.go read what they read now. commandsKey joins Words alone, which still tells two calls apart unless they differ only in where a raw word starts."
  - id: F4
    severity: MEDIUM
    class: design
    origin: lens:code-correctness
    location: lymnet/farmcaller/nugetconfiguration.go#shellWords
    summary: "Two command forms whose configuration was read before are missed now: a dotnet command inside a quoted string, as in bash -c \"dotnet test -c Release\", and options after an unquoted $(...)."
    fix: "In propertiesOfDotnetCommands, when no dotnet command has started and a word's text holds white space, read that text as a shell line of its own and add what it gives to found. In shellWords, count the parentheses opened by an unquoted `$(` and write every character up to the matching `)` into the current word, so neither that parenthesis nor the spaces in it end a word or a command. A property that holds such a word is still left out, since propertyOption drops one with a dollar sign."
  - id: F5
    severity: MEDIUM
    class: design
    origin: handler
    location: lymnet/farmcaller/nugetconfiguration.go#propertyOption
    summary: "A property value that holds a semicolon inside quotation marks of its own is cut, so '-p:TargetFrameworks=\"net8.0;net10.0\"' restores with the value \"net8.0 and the rest is dropped."
    fix: "In propertyOption, split properties at a semicolon only outside double quotes, so a quoted value stays whole and is passed on with its quotes. In shellWords, treat a backslash before a double quote, outside single quotes, as that quote's escape: write the quote and do not open or close a quotation. Leave any other backslash as it is, since a Windows path holds them. Unverified: that MSBuild takes the quoted value from `dotnet restore` as it does from the command itself; I ran no dotnet."
  - id: F6
    severity: MEDIUM
    class: decision
    origin: lens:code-scope
    location: lymnet/farmcaller/nugetprojects.go#importedFile
    summary: "An import whose path holds an MSBuild property or a wildcard is dropped silently, so a package changed there still leaves the old restore result current, while the entry asks for the imported files and for a restore when in doubt."
    fix: "Choose one. Accept the gap: keep the bound that docs/languages/dotnet-hub.md and lymnet/farmcaller/doc.go state, and add to both that an import with a wildcard is not read either. Or build it: have readProject report that it met an import it cannot tell, and have hasCurrentResult and lockFileNamesAll treat such a project as not restored. The second needs a record that this gate call has restored the project, since otherwise the read after the restore reports it unrestored again, and it costs a restore on every farm run of such a project."
  - id: F7
    severity: MEDIUM
    class: decision
    origin: lens:code-scope
    location: lymnet/farmcaller/nugetlock.go#lockFileNamesAll
    summary: "A lock file whose fit only MSBuild can tell counts as whole when it is not older than its inputs, though after a checkout the ages tell nothing and the entry says to restore when in doubt."
    fix: "Choose one. Accept the gap: keep the age test, and say in docs/languages/dotnet-hub.md that a lock file beside a version from a property or a conditional reference is judged by its age. Or build it: return false for lockDoubtful, so the project is restored. The second needs another way to accept a project whose restore writes its result elsewhere, as under UseArtifactsOutput, because restoreProject today marks that one by stamping the lock file's time and checkLockFileHoldsWithItsResultElsewhere tests it."
  - id: F8
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: lymnet/farmcaller/nugetreferences.go#ownMentions
    summary: "A reference whose id holds a property or an item list counts as settled, so a right lock file is judged contradicted; under UseArtifactsOutput the run then ends unrestored after a restore that passed."
    fix: "In ownMentions, set settled to false for an id that holds any of the characters $, @, % or *, beside the conditions already there. agreementOf then answers lockDoubtful, and the stamped lock file is accepted by its age."
  - id: F9
    severity: LOW
    class: design
    origin: handler
    location: lymnet/farmcaller/nugetreferences.go#agreementOf
    summary: "A lock file is taken as matching whatever its age when the project has gained a target framework the lock file does not name, since only package references are compared."
    fix: "In agreementOf, before it answers lockMatches, compare the target frameworks the build files write out in TargetFramework and TargetFrameworks elements with the lock file's targets, leaving out targets that hold a slash. Answer lockDoubtful when a written-out framework is missing from the lock file, so the file's age decides. Skip a value that holds a dollar sign. projectPackageMentions already decodes each build file, so read the elements there."
  - id: F10
    severity: LOW
    class: consistency
    origin: lens:code-affected-set
    location: lymnet/farmcaller/nugetconfiguration.go#ConfiguredDependencies
    summary: "The way forward prints the restore options unquoted, so the advised command breaks at a space or a semicolon in a property."
    fix: "In ConfiguredDependencies, build the options of the error text with each option that holds white space, a semicolon or a double quote put in double quotes, with a backslash before each double quote in it. Pass the options to restoreFiles unchanged."
  - id: F11
    severity: NIT
    class: consistency
    origin: lens:code-affected-set
    location: lymnet/farmcaller/dependencies.go#WorktreeDependencies
    summary: "A new sentence in the doc comment parts \"So does a project with a lock file alone\" from the sentence about the UnrestoredError it refers to."
    fix: "Move the line \"A restore result is current when no file that decides the project's packages is newer.\" below the line \"Its lock file does not name the targeting packs that takes.\""
---

The diff builds both fixes the entry asks for, and its `Root-Cause:` trailer names the defects it removes.
One gap blocks it: an outer shared build file can still change a version unseen.

**Tests.** `lym gate test` passed: tier0 ran 27810 tests with none failed, and the guard tests of tier0 and tier1 passed.
It ran no other tier1 test, so `TestARealRestoreNamesAndFetchesWhatARunsCommandsNeed`, which holds the new checks with the real `dotnet`, was not run in this round.
I ran no `dotnet` myself, so every finding rests on reading the code.

**Focus entries.**

- Inputs compared: F1 and F6.
  A referenced project is judged on its own files.
  When it alone is out of date it is restored alone, and its packages are named beside those of the project that references it.
  A removed import leaves the old, larger set of packages named, so I raise nothing on it.
- Lock agreement: F7, F8 and F9.
  Conditions on enclosing elements, `Choose`, `Target`, imports, global references, `Update` and `Remove` all give the doubtful answer.
- Restore and stamping: F2 and F8.
  The paths in the dgspec file are absolute like the keys of `before`, and a covered project is stamped with its own newest input.
- Command forms: F3, F4 and F5.
- Tests: each stale case of the entry has a row or a check that the old code would fail, and so has the `-p:` case.
  The changed fixture still checks that the project outside the solution is left out.
- Docs: they agree with the code except where F1, F6 and F7 say so.

### [BLOCKING] An outer shared build file is not compared

**Location:** `lymnet/farmcaller/nugetfreshness.go#newestInput`
**Issue:** The entry asks to compare the restore result with "each" of the three `Directory.*` files "above the project".
`rootBuildFiles` takes only the nearest of each name, and an outer one counts only when the nearer one's import of it can be read.
`fileAboveImport` in `nugetprojects.go` matches that import only with quoted arguments and a slash after the dots.
`$([MSBuild]::GetPathOfFileAbove(Directory.Packages.props, $(MSBuildThisFileDirectory)..))` does not match, holds a `$`, and is dropped by `importedFile`.
To my knowledge that unquoted form is the one NuGet's guide to central versions shows; I did not look it up here.
A version raised in the outer file then leaves the old result current, and the old package is sent: the fault the task is to remove.

### [MEDIUM] A failed restore makes an old lock file look new

**Location:** `lymnet/farmcaller/nugetconfiguration.go#resetLocks`
**Issue:** The diff lets a lock file's age decide when the project's text does not tell whether it fits.
After a failed restore that rewrote the lock file, `resetLocks` writes the old content back with `os.WriteFile`, so its time is now.
The next gate call finds the lock file newer than every input, takes it as whole and sends the old packages.
It needs a version from a property or a conditional reference, and a restore that failed after changing the lock file.
The comment in `runRestore` says NuGet does the latter.

### [MEDIUM] The call's own arguments are parsed as shell text

**Location:** `lymnet/farmcaller/nugetconfiguration.go#propertiesOfDotnetCommands`
**Issue:** `farmCommands` appends `call.targets` and `run.args` to `Words` unquoted, while the command itself is rendered from quoted ones in `internal/gatecli/tiers.go`.
The new parser joins all words and reads shell punctuation in them.
With `lym gate test -- '-p:Note=1;RunSlowTests=true'`, the command ends at the semicolon and `RunSlowTests=true` is lost.
With `-- --filter 'A|B' -c Release`, the configuration is lost, which the removed `commandConfigurations` found.

### [MEDIUM] Nested commands and command substitutions hide options

**Location:** `lymnet/farmcaller/nugetconfiguration.go#shellWords`
**Issue:** `bash -c "dotnet test App.csproj -c Release"` gives one word for the quoted text, whose base name is not `dotnet`, so nothing is read.
In `dotnet test -p:V=$(cat v) -c Release`, the closing parenthesis ends the command before `-c`.
The removed code trimmed quotes word by word and read `Release` in both.

### [MEDIUM] A quoted list in a property value is cut

**Location:** `lymnet/farmcaller/nugetconfiguration.go#propertyOption`
**Issue:** `propertyOption` splits at every semicolon and drops each part without an equals sign.
`'-p:TargetFrameworks="net8.0;net10.0"'` becomes `-p:TargetFrameworks="net8.0`, with an unclosed quote.
The form `-p:TargetFrameworks=\"net8.0;net10.0\"` is cut too, since `shellWords` knows no backslash.
The restore then runs with another value than the command, so it can miss packages or fail where the command would pass.

### [MEDIUM] An import that only MSBuild can tell is skipped

**Location:** `lymnet/farmcaller/nugetprojects.go#importedFile`
**Issue:** The entry says to compare with "the files the project imports" and "When in doubt, run the restore."
An import such as `$(RepoRoot)eng/Versions.props` is dropped with no trace, so a version raised there is still not sent.
The docs state this as a bound that the entry does not give.
Restoring every time has a real cost, so the choice is the parent's.

### [MEDIUM] A doubtful lock file is judged by its age

**Location:** `lymnet/farmcaller/nugetlock.go#lockFileNamesAll`
**Issue:** For a version from a property or a conditional reference, the lock file counts when no input is newer.
After a checkout, all these files are written together, as the comment in `dependencies_test.go` itself says.
An out-of-date lock file that was committed so can then be taken as whole, and the entry says to restore when in doubt.

### [LOW] A reference with a property in its id contradicts a right lock file

**Location:** `lymnet/farmcaller/nugetreferences.go#ownMentions`
**Issue:** `<PackageReference Include="$(PkgName)" Version="1.0.0" />` is looked up in the lock file under the id `$(pkgname)`, which is never there.
With the result beside the project this costs one restore.
Under `UseArtifactsOutput` the restore passes, the lock file is still contradicted, and the run ends in an `UnrestoredError` that advises the same restore.

### [LOW] An added target framework is not noticed

**Location:** `lymnet/farmcaller/nugetreferences.go#agreementOf`
**Issue:** A project on `net10.0` with a fitting lock file gains `net8.0` in its `TargetFrameworks`.
Its restore result is older than the project file, but every package reference still matches, so the old lock file is taken as whole whatever its age.
It names no package of `net8.0` and none of its targeting packs.

### [LOW] The advised restore command is not quoted

**Location:** `lymnet/farmcaller/nugetconfiguration.go#ConfiguredDependencies`
**Issue:** For the new test's own property, the message advises `dotnet restore -p:Note=a b;RunSlowTests=true`, which a shell splits at the space and at the semicolon.

### [NIT] A sentence stands in the wrong place

**Location:** `lymnet/farmcaller/dependencies.go#WorktreeDependencies`
**Issue:** "So does a project with a lock file alone" now follows the sentence on when a result is current, so it no longer reads as naming a cause of the `*UnrestoredError`.

## Rejected

- `referencingFirst` and `restoredWith` as unrequested scope (lens code-scope, F3): one edit of a shared file now makes every project below it out of date, so the traced change brings the cost these two limit.
- `-p=X=1` and `--property=X=1` not being read (lens code-correctness, C7): nobody established that the `dotnet` command line accepts an equals sign there.
