// Package farmlive holds the farm tests that need a built `lym`:
// those that install or push a release, whose `lym` is probed before it replaces another,
// and those of what a run does around its commands.
// It holds tests alone.
//
// Its tests matter when a release goes out, so they run in tier5, apart from every other package's tests.
// That tier runs before the production deploy that signs a release installs anything,
// and by hand with `lym gate test --tier 5`.
// In a task's gate it runs only when the change touches the farm, release or peer code they test,
// which the tier's watched paths in the hub's gate config name.
package farmlive
