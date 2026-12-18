// waiting.go holds how intake names the issues that wait for the operator's vetting:
// the flood threshold above which no agent starts, and the summary that names such issues by count and first numbers.

package intakeagent

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	// FloodThreshold is the most issues waiting for the operator's vetting that one intake start takes.
	// A listing with more of them starts no agent, so a flood of outside issues costs one notice and no agent run.
	FloodThreshold = 20
	// WaitingNamedFirst is how many waiting issue numbers a summary names before it gives the rest as a count.
	WaitingNamedFirst = 5
)

// WaitingSummary names the issues numbered numbers, in their order, as GitHub issue references.
// Up to WaitingNamedFirst of them it names each, as "#3, #7";
// with more it gives their count and the first of them, as "21 issues, the first #1, #2, #3, #4, #5".
func WaitingSummary(numbers []int) string {
	shown := numbers[:min(len(numbers), WaitingNamedFirst)]
	refs := make([]string, len(shown))
	for i, number := range shown {
		refs[i] = "#" + strconv.Itoa(number)
	}
	named := strings.Join(refs, ", ")
	if len(numbers) <= WaitingNamedFirst {
		return named
	}
	return fmt.Sprintf("%d issues, the first %s", len(numbers), named)
}
