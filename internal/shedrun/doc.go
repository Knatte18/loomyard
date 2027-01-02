// Package shedrun is the sole builder of the run-directory paths under the "shed" segment.
// It also declares the run-id vocabulary, including the reserved literal "self".
// It declares the seed.json contract too.
// That file records a run's chosen recipe, driver, and parameters at seed time.
//
// The recipe names a seed may hold are the closed vocabulary RecipeNames returns.
//
// "Seed" here names one thing only: the run-identity artefact this package reads and writes via ReadSeed and WriteSeed.
// It is not the status file.
//
// The literal "self" is an alias for the worktree's own slug:
// ResolveRunID turns it into that slug, and a run's directory is named by the slug.
//
// WriteSeed stamps `started_at`, the RFC 3339 UTC time the run was seeded, when the seed has none.
// It keeps a given stamp, so a re-written agreeing seed keeps its original stamp.
// It holds the seed's lock from its check for a seed through its write, so no writer replaces another's seed.
//
// A seed decodes with any key this binary does not know, and an agreeing WriteSeed leaves the file as it is.
// A run's parent is resolved at use from the pair's origin record alone.
//
// The package also declares the paths and record formats of a run's durable and ephemeral files.
// These cover the loop's files, the arbiter, the Go driver and its tackler, the settle records and the stop record.
// The stop record gives each stop the driver steps an identity, which every settle record of that stop carries.
// They also cover the batten-watched marker, the stencil pins, the wake and row-notice records and the usage directory.
// The hub's session history is covered too: the span of each finished agent session, by recipe, profile, row and role,
// and the median of those spans as the time a new session of the same key is expected to run.
// So are the hub's engine versions: the version of each engine's program that its sessions last moved onto.
// The paths of these two are told, since they lie outside every worktree.
// The kept directory is covered too, with the landing record and the index row a landed run keeps in it.
// Every record is read tolerantly, so an unknown key is kept and never refused.
//
// Every constructor that returns an absolute path joins onto a told *lymcwd.Location's AnchorPath().
// This follows the Cwd Resolution Invariant.
// The *Rel constructors and TreeRunFileRels return relative paths, and no constructor resolves a cwd or spawns git.
package shedrun
