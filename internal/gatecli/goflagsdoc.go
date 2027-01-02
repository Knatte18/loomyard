// goflagsdoc.go holds the package documentation's sections on what a tier's GOFLAGS bring:
// the `-trimpath` line and the test result cache.

// # Trimpath
//
// A hub's tiers set `-trimpath` in their GOFLAGS so a fresh worktree reuses the build cache.
// Under it `runtime.Caller` reports module-relative file paths,
// so a test that locates its repository from one fails, though a raw `go test` passes.
// When a tier's last GOFLAGS entry enables it, the verb prints a line naming the tier and its GOFLAGS value.
// The line gives the way forward, locating the repository from the working directory or `go.mod`.
// The line opens the tier's log and goes to stderr just before the tier's summary line.
// Only a tier whose language row takes Go's extras gets the line, though every tier gets the flag.
//
// # Test result cache
//
// A tier command runs with `gateslot.TestCacheOffFlag`, `-count=1`, first in its GOFLAGS,
// so `go test` keeps no test result cache and the green record carries a pass over an unchanged tree.
// A tier with `gate.tiers.<tier>.test_cache` true runs with `gateslot.TierCacheKeyFlag` first instead.
// `go test` then reuses a package's result while its test binary and flags are unchanged,
// and the files and environment variables its tests read are too; it also skips linking that binary.
// The flag differs per tier, so tiers that share a test binary keep separate cache entries.
// A run that must start its tests runs with `-count=1` all the same.
// That is a run of a tier with `gate.tiers.<tier>.carry` false or `gate.tiers.<tier>.manual` true, or of the billed tier.
// So is every run of a --no-carry or --copies call, guard steps included.
// So is every run of a call whose gate key sets `gate.gates.<key>.reuse` to false.
// A slot holder's child inherits a GOFLAGS that opens with `-count=1`.
// So a caching run of a tier whose `gate.tiers.<tier>.env` sets no GOFLAGS drops each `-count=1` that opens the value,
// and a gate call from a card's `**Verify:**` line or a drift step caches too.
// Any other `-count` in GOFLAGS, the tier env's own included, or one in the words after `--`, still wins.
//
// A tier that `gate.tiers.<tier>.covers` a caching tier runs that tier's tests in their own cache entry.
// The split looks at the packages its `{test_targets}` keeps and at the tiers the run executes.
// A package whose tests belong to one covered caching tier alone runs first under that tier's own command and env.
// The exception is a split that would leave the tier's own command no package.
// `go test` then reuses the result a run of the covered tier kept, and the tier's own command takes the other packages.
// A test function without `tiergate.Require`, or `tiercheck.Require` in the network module, counts for every tier,
// so its package stays with the tier's own command.
// The split needs a covered command that takes targets and `{args}`, and the same counter as the tier.
// A run that must start its tests splits off nothing, nor does a run on the farm, whose commands share one env.
// An invocation whose packages would all go to covered tiers runs unsplit under the tier's own command.
// Anything else that command runs, such as a `go vet` step, then still runs over those packages.
package gatecli
