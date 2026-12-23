// Package farmlive holds the farm tests that need a built `lym`:
// those that install or push a release, whose `lym` is probed before it replaces another,
// and those of what a run does around its commands.
// It holds tests alone, and no production code imports it.
//
// Its tests matter when a release goes out, so they run in tier5, apart from every other package's tests.
// The production deploy that signs a release runs that tier before it installs anything,
// and it runs by hand with `lym gate test --tier 5`.
// A task's gate runs it only when the change touches the farm, release or peer code they test.
// The tier's watched paths in the hub's gate config name that code.
package farmlive
