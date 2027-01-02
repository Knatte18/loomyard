// tempdoc.go holds the package documentation's section on a gate call's temporary files:
// where they go, when they are cleared and how a shortage of their space is reported.

// # Temporary files
//
// On Linux a call hands its tiers and builds a TMPDIR of the hub's own, a session directory of `internal/lymtemp`.
// The path is the same at every call, since `go test` keys its cached results on the variable.
// A call outside every hub takes the directory of its worktree.
// A TMPDIR that the hub's env config or a tier's env sets wins, and a farm run has a directory of its own.
//
// A killed build or test leaves its files there, such as a `go-build` directory.
// Every live call holds a shared lock, `temp.lock` in the hub's gate directory.
// A call that finds itself alone at its start or its end removes what ended processes left.
// It keeps an entry that a live process uses.
// While a process started under the directory outlives its call, it also keeps every entry as new as that process.
// Bound: while the hub's calls overlap without a pause, nothing is removed.
// Bound: a process that sets a TMPDIR of its own leaves its files where that points.
// Bound: a build started outside such a call keeps the inherited directory.
// Red-first's and the format step's builds are such, and what a killed one leaves there stays.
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
