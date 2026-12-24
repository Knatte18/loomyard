// envelope.go writes the success and failure envelopes of the mutating verbs.
// Each carries "mutations", always an array, and "partial", always a bool, true when an error meets a non-empty record.
// The read-only verbs do not use these envelopes, since there is no record to report.

package fabriccli

import (
	"io"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/output"
)

// okWithRecord emits a success envelope carrying rec's accumulated mutations alongside the caller's fields.
// It sets fields["mutations"] from rec and fields["partial"] to false.
// It overrides any caller-supplied "ok", "mutations" or "partial" key.
func okWithRecord(w io.Writer, rec fabriclayout.Mutations, fields map[string]any) int {
	fields["mutations"] = rec.Entries()
	fields["partial"] = false
	return output.Ok(w, fields)
}

// errWithRecord emits a failure envelope carrying rec's accumulated mutations and the flattened err string.
// It carries no fields of the verb's own.
func errWithRecord(w io.Writer, rec fabriclayout.Mutations, err error) int {
	return errWithRecordFields(w, rec, err, nil)
}

// errWithRecordFields emits a failure envelope carrying rec's accumulated mutations and the flattened err string.
// It also carries the caller's own fields.
// When err carries a gate refusal, it adds a "refusal" object with exactly four keys: check, what, target and reason.
// It sets fields["mutations"] and fields["partial"], the latter true when rec is non-empty, since err is non-nil here.
// It overrides any caller-supplied "ok", "error", "mutations" or "partial" key.
//
// A full per-item report in fields, such as per-pair outcomes, reaches the output on failure as on success:
// a caller told only that one pair failed cannot tell which.
// A nil fields map yields the envelope with the mutations and partial keys and no field of the verb's own.
func errWithRecordFields(w io.Writer, rec fabriclayout.Mutations, err error, fields map[string]any) int {
	if fields == nil {
		fields = map[string]any{}
	}
	fields["mutations"] = rec.Entries()
	fields["partial"] = rec.Len() > 0
	if refusal, ok := fabricengine.RefusalOf(err); ok {
		fields["refusal"] = map[string]any{
			"check":  string(refusal.Check),
			"what":   refusal.What,
			"target": refusal.Target,
			"reason": refusal.Reason,
		}
	}
	return output.ErrFields(w, err.Error(), fields)
}

// errConflictsWithRecord emits the failure envelope a merge verb returns when the engine reports conflicts.
// That is a nil engine error with MergeResult.Conflicts non-empty.
// The envelope's "mutations" come from rec, and its "conflicts" are conflicts, which is never null.
// Its "partial" is false even when rec is non-empty, because partial needs an error and the engine returned none.
//
// The error text is fixed and names the full sequence: resolve, merge-stage, then continue.
// --continue checks the git index, so an error text that skips merge-stage leaves conflicts unresolved.
// For a conflict under a wired junction name, plain git add cannot substitute for merge-stage.
//
// warnings adds a "warnings" string array only when non-empty,
// so a nil or empty slice leaves the envelope unchanged.
func errConflictsWithRecord(w io.Writer, rec fabriclayout.Mutations, conflicts []string, warnings []string) int {
	fields := map[string]any{
		"mutations": rec.Entries(),
		"partial":   false,
		"conflicts": conflicts,
	}
	if len(warnings) > 0 {
		fields["warnings"] = warnings
	}
	return output.ErrFields(w, `merge produced conflicts; resolve each listed path, mark it resolved with "lym fabric merge-stage <path>...", then run "lym fabric merge --continue"`, fields)
}
