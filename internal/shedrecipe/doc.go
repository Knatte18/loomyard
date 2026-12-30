// Package shedrecipe owns the engine registry:
// the mapping from engine name to shedengine.ShedProducer constructor.
// Each recipe row's Engine field resolves against it.
//
// An engine is handed the absolute paths it operates on and derives none of its own,
// so it runs identically inside a lym hub and in a bare directory that is not a git repository.
//
// Env is the told bundle: the caller-filled roots and injected seams every entry may read from.
// Config is the portable per-row half: the recipe row's own static, already-decoded configuration,
// which never contains an absolute path.
//
// # Adding an engine or a recipe row
//
// Every producer is registered in the one registry map and reached through Lookup.
// A recipe row's value is looked up by key, and a row never gets an Env field of its own:
//
//   - A plain value is a `module.key`, read through Env.Setting.
//   - An executable value is a `module.key`, read through Env.ExecutableSetting,
//     over the template and the board default layer.
//   - A review segment's resolved value is a SegmentSettings field.
//   - A row's `entry_gate` reads two sources and no other: a `module.key` operand through Env.Setting,
//     and a `budget.<Segment>` operand as that segment's resolved MaxBounces.
//
// A side action added to a recipe is a Command row over config keys.
// Its command comes from the template and the board default layer only.
//
// A row that config leaves out is left out by its `entry_gate`, never by a switch inside the producer.
// A row whose off reads more than one config key, such as PR-Review's, decides it in its own call.
// Neither is ever done by a recipe rewrite.
// Review holds these rules.
//
// # The loom engine sets
//
// The engines of a loom recipe's rows are named by these identifiers.
// They are LoomRecordEngines, LoomRecordWriteEngine, LoomSeedEngine, LoomBuildEngines and LoomFinalizeEngine.
// A loom recipe declares `contract: loom`, and is checked against them.
// The `lym loom` verbs serve loom runs only.
// A verb for some loom recipes refuses on the others by the recipe's rows, never by its name.
// A seed row writes a missing record from the board entry's stored record, beside or in place of the record row.
//
// # A run's sessions before it starts
//
// StartsWithoutSession and SessionModelKey tell what each row of an unstarted run's recipe launches.
// A row of the first kind passes at a run's start with no agent session.
// An EngineAheadCheck row is of that kind only for a run with no unlanded dependency.
// A row of the second launches one writer session, whose model-spec the returned setting holds.
// A row of neither may launch sessions whose model no one setting names.
//
// # The Implementer row
//
// The Implementer entry builds the Weaver row, behind the guard pass the guards element of its "gates" list asks for.
// contracts/specs/implementer-spec.md pins what the row takes in and delivers.
//
// # The Block row
//
// The Block entry builds the row a recipe's block row becomes once its sub-recipe is expanded into it.
// Whether the block runs is the row's entry gate, built from a block gate check.
// BlockGates is the closed table of those checks, reached only through LookupBlockGate and BlockGateNames.
// A new check is a row of the table, never code per recipe.
//
// # The review segment rows
//
// The Bouncer, BurlerReview and BurlerFix rows take the optional key "role_prefix",
// and the two Burler rows also "color_segment".
// A Constructor is handed its row's RowIdentity, the row's name and its recipe segment: value.
// Env.Segments holds one SegmentSettings per review segment, which the segment's three rows share.
//
// A value that is not shared by a whole segment is a setting the row names in its Config.
// A key ending in "_setting" holds a `module.key` reference, split at the first dot and read through Env.Setting.
// Every setting a row names is read when the row is built,
// and a malformed reference, a nil Env.Setting, a lookup error or a wrong-shaped value refuses before any row runs.
// The lookup answers only template keys of registered config modules, a guard-category key included.
// Only rows of the recipes embedded in the binary name settings,
// so a key that a local layer cannot override is never read from one.
//
// # The Ahead-Check row
//
// The AheadCheck entry's "_setting" keys are checked when the row is built and read at every call,
// so a setting changed while the row yields on an unapproved snapshot plan counts at its next pass.
// They name the check session's model-spec, the setting whose value or first entry serves when it is empty,
// and the snapshot wait in minutes.
//
// The DependencyAwait entry builds the Ahead-Await and Dependency-Await rows, each naming its phase.
// It merges the parent over Env.Landing, with no gate and no fixer.
// The after-plan row's re-align takes the drift capture again over Env.Drift,
// and runs the plan gate over Env.PlanIndex and the ahead-align fixer over Env.Landing.
// The row's realign_cap_setting key names the setting of its re-align cap.
//
// # The Drift rows
//
// The DriftBaseline, DriftAwait, DriftExpect and DriftVerify entries build regression rows over Env.Drift.
// A caller leaves the Seats, Now and GateFindingsFile fields of Env.Drift unset; the entries fill them.
// None has a switch of its own: the recipe leaves a row out through its `entry_gate`,
// and `drift.enabled` counts again at every pass, so a resume passes a row already entered.
//
// # The red-first gate
//
// The `red-first` gate holds the handoff of a run whose board entry is labelled `bug`.
// It holds until a test the diff adds or changes fails on the merge base.
// For a bug no test can reach, a decision titled `No test seam` passes it instead.
// The parent or the run relay's answerer may record it.
// A decision titled `No bug fixed` passes it too, for a change that only adds tests pinning existing behaviour.
// A diff from the merge base that changes only prose, every path a `.md` file, passes with no decision.
// The check judges each test by the red-first kind of its own language's row.
// Tests of a row that names the kind none pass it, since the check cannot judge them.
// A diff that adds no test holds the run without spending an attempt.
// One whose tests the check cannot tell is unjudged instead, and passes.
// The hold lasts until a new commit or that record, so its entry is MayHold.
// An entry without the label passes at once.
//
// # The followup gate
//
// The `followup` gate holds the handoff of a run whose board entry has an open follow-up note the run has not written.
// It checks that the run wrote the note, and never judges the text.
// A note the operator has closed or removed passes, and so does an entry with no such note.
// Each row that writes the landing's change description names it, so no recipe lands past an unwritten note.
//
// # The gate fixer element
//
// An element of a "gates" list may carry the optional key "fixer", a `<module>.<key>` setting read through Env.Setting.
// The setting holds a model-spec; an empty value turns the fixer off.
// Only the DarnWrite, PlanWrite, DiscussionWrite and Implementer entries read it.
// A row whose element names a fixer runs the gate spec that Env.GateFixer returns for its finished one.
// A nil Env.GateFixer leaves the row's gates as written.
// The element carrying "fixer" may also carry "guards", a gate key whose call is the row's guard pass.
// The pass runs each time the element passes, and its failure goes to the fixer alone.
// A hub whose gate.yaml declares no such key runs no guard pass.
package shedrecipe
