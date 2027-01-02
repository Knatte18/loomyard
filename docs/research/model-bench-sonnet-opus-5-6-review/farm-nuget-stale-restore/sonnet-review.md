---
verdict: APPROVED
findings:
  - id: F1
    severity: MEDIUM
    class: design
    location: lymnet/farmcaller/nugetconfiguration.go#propertiesOfDotnetCommands
    summary: "Command forms the removed commandConfigurations read are now missed, so packages under their configuration or property are not sent"
    fix: "In lymnet/farmcaller/nugetconfiguration.go make propertiesOfDotnetCommands and shellWords read three forms. (1) A quoted command string, as in sh -c \"dotnet test -c Release\": shellWords returns it as one word, so while no dotnet command has started, a word that holds white space is split and read as a shell line of its own (recurse, append what it finds). (2) A command substitution, as in dotnet test -p:V=$(cat v) -c Release: the ) ends the dotnet command today and -c Release is lost, so shellWords must keep $( up to its matching ) inside the one word (that word holds $ and is dropped) and end no command there. Do (1) so that $(dotnet test -c Release) is still read. (3) A tier command written on several lines: RunCommand.Words comes from strings.Fields, so the newline is gone and two dotnet commands merge into one option set, where a later -c overrides an earlier one. A word equal to dotnet after a command has started must close that command's options and start a new set. Extend the command words in checkPackagesDecidedOutsideTheProjectAreNamed (lymnet/farmcaller/nugetrestore_integration_test.go, a tier1 test) with the quoted form; that the extended check fails without the fix is unverified."
    origin: lens:code-correctness
  - id: F2
    severity: MEDIUM
    class: design
    location: lymnet/farmcaller/nugetconfiguration.go#resetLocks
    summary: "Writing a lock file back gives it a new time, so a stale doubtful lock file reads as current after a failed restore"
    fix: "Keep each lock file's modification time in restoreFileState beside its content (readLock in readRestoreFiles stats the file), and have resetLocks restore that time with os.Chtimes after os.WriteFile. restoreFileState.locks is read only in nugetconfiguration.go, and resetLocks is called from there and from runRestore in nugetrestore.go. Without this, runRestore's failure path leaves a lock file newer than the edited input that made it stale, the assets file records an error, and lockFileNamesAll then accepts the lock through newerThanInputs with no restore."
    origin: lens:code-correctness
  - id: F3
    severity: MEDIUM
    class: decision
    location: lymnet/farmcaller/nugetlock.go:194
    summary: "A lock file whose agreement is doubtful counts by age alone, so a stale one in a fresh checkout is sent with no restore"
    fix: "The entry says to take a lock file as whole only when its direct packages match the references, and to run the restore when in doubt. lockFileNamesAll instead trusts newerThanInputs for lockDoubtful, and a checkout sets times by the order it writes files, which says nothing of whether the lock is up to date. Choose one. (a) Accept the gap and say so in docs/languages/dotnet-hub.md, beside the sentence on lock files: where only MSBuild can tell, a lock file that is not older than the files deciding the packages counts, also in a fresh checkout. (b) Restore whenever the agreement is doubtful and no current restore result lies beside the project. That needs a further record that a restore brought the lock file in step where its result is written elsewhere, as under UseArtifactsOutput, since stampRestored on the lock file is that record today; without it restoreProject would succeed and the next WorktreeDependencies would still report the project unrestored."
    origin: lens:code-scope
  - id: F4
    severity: LOW
    class: design
    location: lymnet/farmcaller/nugetreferences.go#agreementOf
    summary: "A reference that names its package through a property or an item list answers lockContradicted, whatever a restore writes"
    fix: "In agreementOf in lymnet/farmcaller/nugetreferences.go, return lockDoubtful before any comparison when a mention's id holds $, @, % or *. Today Include=\"$(PackageName)\" Version=\"1.0.0\" is settled under the id $(packagename), which no lock file names, and Update=\"@(PackageReference)\" leaves the literal reference settled at its old version. Both give lockContradicted for a lock file a restore just wrote. Where the restore writes its result elsewhere, restoreProject in nugetrestore.go stamps the lock and returns nil, and the next WorktreeDependencies reports the project unrestored again."
    origin: lens:code-correctness
  - id: F5
    severity: LOW
    class: design
    location: lymnet/farmcaller/nugetconfiguration.go#propertyOption
    summary: "A property value holding ; is cut at it, so the restore gets another value than the command passes"
    fix: "In propertyOption, do not drop a segment that holds no =. Such a segment continues the value before it, so append it to that property with its ;. Still drop a property whose value, continuations included, holds $ or a backtick. Today -p:DefineConstants=\"A;B\" restores with DefineConstants=A. shellWords also reads no backslash escape, so -p:DefineConstants=\\\"A;B\\\" keeps the backslashes: treat a backslash before a quotation mark as a literal quotation mark there. How MSBuild itself splits such a value is unverified."
    origin: lens:code-correctness
  - id: F6
    severity: LOW
    class: design
    location: lymnet/farmcaller/nugetconfiguration.go:179
    summary: "The way forward of a failed property restore prints the options unquoted, so a shell splits them at ; and spaces"
    fix: "In ConfiguredDependencies, quote each option for the shell in the text after dotnet restore (single quotes, with ' inside written as '\\''). The joined string written today is pasted as dotnet restore -p:A=1;B=2, which restores with A alone and then runs B=2."
    origin: lens:code-affected-set
  - id: F7
    severity: LOW
    class: decision
    location: lymnet/farmcaller/nugetprojects.go#importedFile
    summary: "An imported file whose path holds an MSBuild property is left out of the age comparison, so its change runs no restore"
    fix: "The entry asks to compare the restore result with the files the project imports. Choose one. (a) Accept the bound that docs/languages/dotnet-hub.md already states. (b) Build it, for example by having dotnet msbuild report the files a project reads, as restoreProject already queries a property through msbuild; that a query gives the import list is unverified."
    origin: lens:code-scope
  - id: F8
    severity: LOW
    class: decision
    location: lymnet/farmcaller/nugetfreshness.go#newestInput
    summary: "A deciding file that was removed goes unseen, so a result made with it reads as current"
    fix: "Removing the nearest Directory.Packages.props, so that an older one above applies, or removing a nuget.config or an import, leaves every remaining input older than project.assets.json. Choose one. (a) Accept the gap and name removal beside the bound in docs/languages/dotnet-hub.md and the package doc in lymnet/farmcaller/doc.go. (b) Record the set of deciding files when a restore is stamped and treat a missing one as out of date; no such record exists today, and one would have to be added."
    origin: lens:code-correctness
---

The change builds what the entry asks for: the three stale-result cases and the `-p:` case are each read by new code.
No `PATTERN` violation was found.
The weak points are command forms the new shell reader misses, and the places where a file's age stands in for a restore.

`lym gate test` passed on the diff scope, tier0 and its guard tests, with no failures.
`TestARealRestoreNamesAndFetchesWhatARunsCommandsNeed`, which holds the `-p:` and property-file checks against the real `dotnet`, is a tier1 test of `lymnet/farmcaller` that this call did not run.

On the tests, by reading: the new `TestWorktreeDependencies` rows for an older restore result and a lock file at another version fail without the change,
and so does the `-p:` check of the real-restore test.
The changed row in `internal/gatecli/farmchoice_test.go` still checks what its name says.

On referenced projects: a referencing project's restore result is not compared with their inputs.
Each referenced project is judged and restored on its own and the packages are joined, and no case was found where that misses a package.

### [MEDIUM] The new shell reader misses command forms that were read before

**Location:** `lymnet/farmcaller/nugetconfiguration.go`, `propertiesOfDotnetCommands` and `shellWords`

**Issue:** `sh -c "dotnet test -c Release"` is one word, whose base name is not `dotnet`, so nothing is read.
The `)` of `$(...)` ends the command, so options after it are lost.
Dotnet commands on separate lines merge into one option set.
The removed `commandConfigurations` read the configuration in all three.

### [MEDIUM] A written-back lock file reads as newer than its inputs

**Location:** `lymnet/farmcaller/nugetconfiguration.go`, `resetLocks`

**Issue:** `os.WriteFile` restores the content but not the time.
After a failed restore, a doubtful lock file that was out of date passes `newerThanInputs` and no restore runs.

### [MEDIUM] A doubtful lock file is judged by age alone

**Location:** `lymnet/farmcaller/nugetlock.go:194`

**Issue:** With a version given by a property, raised in `Directory.Build.props` and not yet in the lock file,
a fresh checkout with no `obj` accepts the lock file when git wrote it after the props file.

### [LOW] A package id given by a property contradicts every lock file

**Location:** `lymnet/farmcaller/nugetreferences.go`, `agreementOf`

**Issue:** The literal text of the id is compared with the lock file's names, although only MSBuild can tell it.

### [LOW] A property value holding a semicolon is cut

**Location:** `lymnet/farmcaller/nugetconfiguration.go`, `propertyOption`

**Issue:** The value is split at `;` and every part without `=` is dropped.

### [LOW] The printed restore command is not safe to paste

**Location:** `lymnet/farmcaller/nugetconfiguration.go:179`

**Issue:** The options are joined with spaces and not quoted.

### [LOW] An import with a property in its path is not compared

**Location:** `lymnet/farmcaller/nugetprojects.go`, `importedFile`

**Issue:** The entry names imported files, and the diff documents this part of them as a bound.

### [LOW] A removed deciding file goes unseen

**Location:** `lymnet/farmcaller/nugetfreshness.go`, `newestInput`

**Issue:** Only files that exist are compared by age.
