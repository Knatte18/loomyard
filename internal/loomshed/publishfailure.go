// publishfailure.go renders Weaver's run record as the Plan-Review rubric's note.

package loomshed

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// RunRecordNote renders the run record under anchorPath as markdown for the Plan-Review rubric.
// It returns `none` when there is no record or it holds no begun batch.
// The note names each begun batch with its status and card ids.
// It also lists the done cards and states that a done card is frozen.
// A record that cannot be read is logged at Warn.
// It then renders a fixed note that the frozen cards are unknown,
// so the reviewer is never told that nothing is frozen, and a rubric read never fails on it.
func RunRecordNote(anchorPath string) string {
	st, err := weaverengine.RunState(weaverengine.StateDeps{AnchorRoot: anchorPath})
	if err != nil {
		logger.Warn("loomshed: the run record could not be read for the plan review", "anchorPath", anchorPath, "error", err)
		return "The implementer's run record could not be read, so which cards are frozen is unknown; the plan gate reports the read error."
	}
	if st == nil || len(st.Batches) == 0 {
		return "none"
	}

	numbers := make([]int, 0, len(st.Batches))
	for number, batch := range st.Batches {
		if batch != nil {
			numbers = append(numbers, number)
		}
	}
	sort.Ints(numbers)

	var begun, done []string
	for _, number := range numbers {
		batch := st.Batches[number]
		cards := batch.Cards
		if len(cards) == 0 {
			cards = []string{fmt.Sprintf("%02d-%s", number, batch.Slug)}
		}
		status := "in flight"
		if batch.Terminal {
			status = batch.Status
		}
		begun = append(begun, fmt.Sprintf("- batch %d (%s): %s", number, status, strings.Join(cards, ", ")))
		if batch.Terminal && batch.Status == runplan.DigestStatusDone {
			done = append(done, cards...)
		}
	}

	var b strings.Builder
	b.WriteString(weaverengine.Title + " has begun these batches:\n\n")
	b.WriteString(strings.Join(begun, "\n"))
	if len(done) > 0 {
		fmt.Fprintf(&b, "\n\nDone cards: %s", strings.Join(done, ", "))
	}
	b.WriteString("\n\nA done card is frozen: its work has landed, and the plan gate refuses an edit to it.\nA finding against a done card lands as a follow-up card after the last begun batch, with its Card Index line in `00-overview.md`.")
	return b.String()
}
