// unwire.go holds the rule of what an unwire reports.

package fabriccore

import "github.com/Knatte18/loomyard/internal/fabriclayout"

// UnwireFacts is what an unwire did, or on a dry run found, and what it read of the weft side.
type UnwireFacts struct {
	// Applied is false for a dry run.
	Applied bool
	// JunctionsRemoved names the junctions removed, or on a dry run the ones scanned.
	JunctionsRemoved []string
	// ExcludeChanged reports whether an exclude line was stripped, or on a dry run would be.
	ExcludeChanged bool
	// WeftPresent and WeftLymPresent report whether the weft worktree and its `_lym` are there.
	WeftPresent, WeftLymPresent bool
}

// UnwireVerdict builds the result an unwire reports, without its mutation record.
func UnwireVerdict(facts UnwireFacts) fabriclayout.UnwireVerbResult {
	result := fabriclayout.UnwireVerbResult{
		Applied:          facts.Applied,
		JunctionsRemoved: facts.JunctionsRemoved,
		WeftContent:      "not_present",
		GitExclude:       "unchanged",
	}
	if facts.WeftPresent && facts.WeftLymPresent {
		result.WeftContent = "preserved"
	}
	if facts.ExcludeChanged {
		result.GitExclude = "reverted"
	}
	return result
}
