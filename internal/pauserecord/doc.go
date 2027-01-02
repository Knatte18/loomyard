// Package pauserecord owns the pause record: one JSON file that every reader of a pause consults.
//
// The record holds the live entries and the recently resumed ones.
// An entry covers the whole hub (`ScopeHub`) or one pair's slug, with at most one live entry per scope.
// A hub entry covers every slug, and a slug entry covers that slug only.
//
// Update is the only writer; it takes a write lock and replaces the file atomically.
// Read, ReadCoverage and the Record methods are the readers.
// A missing file reads as the empty record.
// A reader that cannot decode the record logs it and reads uncovered, so a corrupt file never freezes the hub.
// Every reader is told a Geometry and derives no path itself.
//
// `BoltHoldCaller` is the `Caller` of the slug entry a machine writes for one of its runs while a Bolt hold stands.
// Such an entry names no resume, since that machine lifts it once the hold clears.
// One whose `HoldReason` is set becomes a hold instead,
// and its refusal and held line name the resume of its slug as the step after the adopt's hold clears.
//
// An entry whose `HoldReason` is set is a hold of that one run, which the orch sets.
// It stands until a resume names its slug, or until a board entry it waits for has landed.
// A resume with no slug leaves it standing, and its refusals and held lines name the reason and that resume.
// A hold can name what lifts it in `HoldLift`: a board entry that is to land, a step of the operator, or a time.
// A hold whose entry lacks that key names nothing.
//
// An entry whose `LymReason` is set is one lym wrote on its own judgment, which no one chose.
// Coverage carries that reason only while every live entry covering the slug is such an entry,
// so a reader can tell a pause that stands with no one acting on it from a hold or a pause someone chose.
//
// An entry whose `Holder` is set belongs to a program that lifts it itself.
// Once that process no longer runs, a later process of the same program can take the entry over.
//
// SleepWatch detects machine sleep, and AwakeSince measures time net of sleeps and pauses,
// so an idle clock can measure awake, unpaused time.
// WokeWithin tells whether a sleep ended within a grace, so a notice can wait for the network to come back.
//
// WaitUncovered waits until no live entry covers a slug; it has no deadline of its own.
// A caller whose run holds a parent lock is exempt from slug entries, so only a hub entry holds it.
//
// NetworkContext is the entry to the gate that holds network calls while a pause covers the process.
// InstallGate installs a Gate for the whole process.
// The installed gate only waits and marks; it fails no call.
// With no gate installed, a call whose context carries none does nothing and reports zero.
// Admit takes an admission before a lock other processes wait on, so a pause never holds the lock's holder.
// The exemptions (`Gate.ExemptAll`, SetGateExemptAll, SetGateExempt) never reach a child, which installs its own gate.
//
// WithGate carries a gate of its own on a context,
// for work that shares a process whose installed gate is not its own, if it has one at all.
// NetworkContext and AdmitContext read the carried gate ahead of the installed one.
// The call waits under the carried gate's slug and is marked in flight there.
// Only that gate's admissions pass it.
// A wait at a carried gate ends when the context it was carried on ends,
// and the call then fails with that context's error.
// Cancelled work is therefore never left waiting on a pause.
//
// The package imports the standard library, `internal/fsx` and `internal/state` only.
// Update keeps every key of the file that the record types do not declare,
// so such a key survives a rewrite by an older binary.
package pauserecord
