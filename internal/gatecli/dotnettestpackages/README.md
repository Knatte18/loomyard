# NuGet test packages of the .NET fixture tests

`packages.lock.json` names the NuGet packages that the .NET fixture tests of `internal/gatecli` and `cmd/lym` restore
from the machine's global packages folder:
`Microsoft.NET.Test.Sdk` 17.14.1, `NUnit` 4.3.2, `NUnit3TestAdapter` 5.0.0,
`xunit` 2.9.3 and `xunit.runner.visualstudio` 4.0.2,
with every package a restore of them reads.
No project restores from it.
A farm run reads lock files in the worktree to learn which packages to send the farm.
The walk for them skips `testdata`, so the file lives here.

The `net8.0-lower-bounds` entry names `Microsoft.TestPlatform.ObjectModel` 17.12.0,
the lowest version `Microsoft.Testing.Extensions.VSTestBridge` admits.
A restore reads that version while it resolves, though 17.14.1 wins.

Change a version here when `dotnetPackageReferences` or `dotnetXunitPackageReferences`
in `internal/gatecli/dotnetfixture_integration_test.go` changes.
