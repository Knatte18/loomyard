// Package samplerengine owns the sampler recipe's hub-wide configuration.
//
// `sampler.yaml` is a hub-wide config module.
// `sampler.agent` is the model-spec of the sampler agent's interactive session.
// `sampler.code_review` says whether the Code-Review perch runs on a sampler run.
// `sampler.land` says whether a run describes its change and lands it.
// lym answers it itself and reads no written value: off in the pair of a task that reviews a branch, on anywhere else.
// Another author's branch is not the run's to land.
// No other key is a guard.
// A task's `run_settings` or a profile block may set them in the local layer.
// LoadConfig loads the file strictly and validates the `sampler.agent` model-spec at load time.
// A hub with no `sampler.yaml` loads the template's values.
//
// Record is the Sampler-Session row's state in one never-tracked JSON file in the run's scratch directory:
// the session the row last recorded, and the done flag `lym loom sampler-done` writes.
// The flag is a DoneStamp, the entry stamp EntryStamp counted when it was written,
// so a flag from an earlier entry into the row is ignored.
// EntryStamp counts how often a run's history shows it entering the row from another row;
// a halt, a failure with no history entry and a resume leave it unchanged,
// and every return by a goto from another row raises it.
// ReadRecord and UpdateRecord read and write the file under its lock and keep any key they do not declare.
//
// SessionSpec builds the spec the sampler agent's interactive session starts under.
// The session is unawaited, publishes nothing, and opens on the `sampler-template-agent` stencil.
// The agent reads the decision record as the task's brief and starts its first step at once.
// It works through the brief with the operator in the task worktree.
// The agent writes and commits code, so the spec also renders the implementer PATTERN directive.
// The spec renders it from the PATTERN overview at the task worktree's anchor, or at its root when the anchor holds none.
// It also carries the hub's language skills the caller passes, which the agent loads before it edits code.
//
// The package is told every path it reads and imports no resolver.
package samplerengine
