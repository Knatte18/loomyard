// tempdoc.go holds the package documentation's section on a gate call's temporary files:
// where they go, when they are cleared and how a shortage of their space is reported.

// # Temporary files
//
// On Linux a call hands its tiers and builds a TMPDIR of the hub's own, a session directory of `internal/lymtemp`.
// The path is the same at every call, since `go test` keys its cached results on the variable.
// A call outside every hub takes the directory of its worktree.
// A TMPDIR that the hub's env config or a tier's env sets wins, and a farm run has a directory of its own.
//
// A build or check that holds a gate slot outside such a call gets the same directory, through `gateslot.HolderEnv`.
// Red-first's and the format step's builds are such.
// The dev deploy that builds a hardener sandbox's lym gets it too, though it holds no slot.
//
// A killed build or test leaves its files there, such as a `go-build` directory.
// Each call removes what ended processes left, at its start and at its end, also while other calls run.
// `temp.lock` in the hub's gate directory keeps two calls from clearing at once.
// A call keeps an entry that a live process uses.
// It also keeps one that holds a file changed no earlier than the oldest live process started under the directory.
// On Linux a file's status change counts too, so a copy that keeps older modification times stays.
// A call renames each entry before it removes it, so a process that starts meanwhile makes its own under the old name.
// It removes nothing outside that directory.
// Bound: an entry left while an older process still runs stays until a call that starts or ends after that process has.
// Bound: a process that starts between the check of an entry and its rename can lose what it puts there.
// Bound: a process that sets a TMPDIR of its own leaves its files where that points.
// Bound: a build that an agent or the operator starts by hand keeps the inherited directory.
// So does a build inside a deploy or action command, since processes of that command may live on.
// So does a formatting program, which holds no slot,
// and a rename check of `language.rename_checks`, which runs with no slot.
// What a killed one of these leaves there stays.
//
// The call reads the free space of the directory's filesystem all through its runs.
// A run that fails on this machine judged no code when that space fell under a floor while it ran.
// The same holds for one that passed on the farm and failed in a part that ran on this machine:
// the tests the farm skipped, or a budget rerun that came here.
// A failure on the farm still counts.
// The floor is 4096 MB, or a third of the filesystem when that is less.
// The closing line then names the space, and a landing halts on it with no fixer.
// Bound: a test that fails for the code's own fault reads the same way until there is space again.
// Bound: a run that fails for want of space with more than that free is read as a failure of the code.
// Bound: the readings of a run that is rerun on local slots after a farm attempt cover that attempt and its wait.
// So do those of a budget rerun that came here from the farm, and of the tests that run here beside a farm attempt.
// Bound: the readings of skipped tests that run here after a farm attempt cover their wait for slots.
// Bound: a build that fails inside a budget rerun or a rerun of skipped tests records no shortage,
// so the tiers it blocks read as a failure of the code.
// Bound: the directory read is never one that a tier's env sets.
package gatecli
