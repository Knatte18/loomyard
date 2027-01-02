# Verdict: farm-nuget-stale-restore

| Review | Id | Severity given | Kind | Impact | Holds | Match | Problem in one line |
|---|---|---|---|---|---|---|---|
| A | F1 | BLOCKING | defect | medium | valid | B F7 (part: same dropped import, without the outer shared file) | An outer `Directory.Packages.props` imported in the unquoted `GetPathOfFileAbove` form is not compared, so a version raised there goes unseen |
| A | F2 | MEDIUM | defect | medium | valid | B F2 (full) | A lock file written back after a failed restore gets the present time, so a stale doubtful one reads as current |
| A | F3 | MEDIUM | defect | medium | valid | none | The call's own raw arguments are parsed as shell text, so `;`, `&`, a bar or `)` in one hides later properties |
| A | F4 | MEDIUM | defect | medium | valid | B F1 (part: B adds commands on several lines) | A dotnet command in a quoted string, and options after `$(...)`, are no longer read |
| A | F5 | MEDIUM | defect | low | valid | B F5 (full) | A property value that holds a quoted semicolon is cut |
| A | F6 | MEDIUM | scope | medium | valid | B F7 (full) | An import whose path holds a property or a wildcard is dropped, so a version raised there goes unseen |
| A | F7 | MEDIUM | scope | medium | valid | B F3 (full) | A doubtful lock file is trusted by age, which tells nothing after a checkout |
| A | F8 | LOW | defect | low | valid | B F4 (full) | A reference whose id holds a property contradicts every lock file |
| A | F9 | LOW | defect | medium | valid | none | A lock file counts as whole when the project has gained a target framework it does not name |
| A | F10 | LOW | defect | low | valid | B F6 (full) | The advised restore command is printed unquoted |
| A | F11 | NIT | docs | low | valid | none | A new doc sentence parts "So does a project…" from the sentence it refers to |
| B | F1 | MEDIUM | defect | medium | valid | A F4 (part: no commands on several lines) | Quoted command strings, options after `$(...)` and commands on several lines are misread, which the old code read |
| B | F2 | MEDIUM | defect | medium | valid | A F2 (full) | A lock file written back after a failed restore reads as current |
| B | F3 | MEDIUM | scope | medium | valid | A F7 (full) | A doubtful lock file is trusted by age alone in a fresh checkout |
| B | F4 | LOW | defect | low | valid | A F8 (full) | A package id given by a property or an item list contradicts every lock file |
| B | F5 | LOW | defect | low | valid | A F5 (full) | A property value that holds a semicolon is cut |
| B | F6 | LOW | defect | low | valid | A F10 (full) | The advised restore command is printed unquoted |
| B | F7 | LOW | scope | medium | valid | A F6 (full), A F1 (part) | An import whose path holds an MSBuild property is left out of the age comparison |
| B | F8 | LOW | defect | low | valid | none (A's notes dismiss only a removed import, as naming a harmless larger set) | A removed deciding file goes unseen |

## Valid high and medium problems

**P1** medium, raised by A (F1); B F7 covers the dropped import in general.
Problem: a version raised in an outer `Directory.Packages.props` leaves the old restore result current when the inner file imports it as `$([MSBuild]::GetPathOfFileAbove(Directory.Packages.props, $(MSBuildThisFileDirectory)..))`.
Evidence: `rootBuildFiles` in `nugetprojects.go` takes the nearest file of each name; `fileAboveImport` (line 66) needs quoted arguments and a slash after the dots; `importedFile` (line 479) then drops the path for its `$`. From my own knowledge, NuGet's guide shows this unquoted form. The task asks for each such file above the project.
Cost if landed: repositories with nested central version files get the old package sent, and right code is red on the farm after each such edit with no restore.
Shown by: no gate or existing test; a later farm run fails with NU1301 and advises `--host local`, but does not name the cause.
Mending later: small; the red runs can be repeated.

**P2** medium, raised by both (A F2, B F2).
Problem: `resetLocks` restores the content of a lock file but not its time.
Evidence: `nugetconfiguration.go` line 357 and on uses `os.WriteFile` with no `Chtimes`; `runRestore` (`nugetrestore.go` line 109) calls it after a failed restore, and its comment says NuGet does rewrite the lock then; `lockFileNamesAll` accepts a doubtful lock through `newerThanInputs`.
Cost if landed: after a failed restore, such as with the feed down, the repeated call skips the restore and sends the old packages. It needs a lock file and a version from a property or a condition.
Shown by: nothing at the gate; the farm run fails later, away from the cause.
Mending later: small; the lock file's content is intact, and a restore mends its state.

**P3** medium, raised by A (F3).
Problem: raw arguments of the call are joined to the command and parsed as shell text.
Evidence: `farmCommands` in `internal/gatecli/farmlanguage.go` (line 139) appends `call.targets` and `run.args` unquoted, while `tiers.go` line 672 quotes them for the shell; `propertiesOfDotnetCommands` joins them with spaces, and `shellWords` ends a command at `;`, `&`, a bar or `)`.
Cost if landed: `-- --filter 'A|B' -c Release` loses the configuration, which the old code read, and `-- '-p:Note=1;RunSlowTests=true'` loses the second property. A package under that condition is not sent, and the run is red on the farm.
Shown by: no existing test, since the new one gives quoted words; a later farm run with such arguments and a conditional package.
Mending later: small to medium, as the raw words must be told apart across two packages; the runs can be repeated.

**P4** medium, raised by both (A F4, B F1).
Problem: command forms whose configuration was read before are now missed.
Evidence: in `nugetconfiguration.go`, `shellWords` (line 126) gives `bash -c "dotnet test -c Release"` its quoted part as one word, whose base name is not `dotnet`; the `)` of `$(...)` ends the command. `commandWords` uses `strings.Fields`, so newlines are lost and two commands merge into one option set, where the old `commandConfigurations` named each configuration.
Cost if landed: hubs with such a tier or build command lose packages of a configuration on every farm run where they had worked.
Shown by: no existing test; the first farm run of such a hub that needs a conditional package.
Mending later: small; the runs can be repeated.

**P5** medium, raised by both (A F6, B F7).
Problem: an import whose path holds an MSBuild property is dropped with no trace, and so is one with a wildcard.
Evidence: `importedFile` in `nugetprojects.go` returns false for a path with `$`, `*` or `?`, so `newestInput` never sees the file. The task asks for the files the project imports and for a restore when in doubt. `dotnet-hub.md` and `doc.go` state the property bound, but not the wildcard.
Cost if landed: a version raised in such a file, as `$(RepoRoot)eng/Versions.props`, is still not sent, unless the user has read the bound and restores by hand.
Shown by: nothing at the gate; a later farm run fails.
Mending later: medium, as it needs MSBuild's own list of imports or a record of restores; the runs can be repeated.

**P6** medium, raised by both (A F7, B F3).
Problem: a lock file whose fit only MSBuild can tell counts when it is not older than its inputs.
Evidence: the `lockDoubtful` case of `lockFileNamesAll` in `nugetlock.go` returns `newerThanInputs`; a checkout writes all these files at about one time, as the comment in `dependencies_test.go` says. The task asks for a restore when in doubt. `doc.go` and the landing summary state the choice, but the guide says only that a lock file counts when it fits.
Cost if landed: in a fresh worktree, a lock file committed out of date beside a property or conditional version is sent as whole, and the run is red on the farm.
Shown by: nothing at the gate; a later farm run fails.
Mending later: medium, since the lock file's time is also the record of a restore under `UseArtifactsOutput`; the runs can be repeated.

**P7** medium, raised by A (F9).
Problem: a lock file counts as whole, whatever its age, when the project has gained a target framework.
Evidence: `agreementOf` in `nugetreferences.go` (line 172) compares only package references, and `requestsDirectly` loops over the lock file's own targets; `packlessLock` checks those same targets against the SDK's. No code reads the project's `TargetFrameworks`.
Cost if landed: after `net8.0` is added to a locked `net10.0` project with no restore, its packages and targeting packs are not sent, and the run is red on the farm. It is rare per project, and the old code did the same.
Shown by: nothing at the gate; the first farm run after the edit fails.
Mending later: small; the runs can be repeated.

## False or unsure findings

None.

## Counts

A: 11 findings; valid high 0, medium 7, low 4; false 0; unsure 0.
B: 8 findings; valid high 0, medium 4, low 4; false 0; unsure 0.
