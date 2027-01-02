// leanquotes.go holds the quotes that bear out the run profile lean, and the board's check of them.

package boardengine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/runprofile"
)

// LeanQuotesKey is the JSON key of Task.LeanQuotes, in `board.json` and in the JSON payloads that set it.
const LeanQuotesKey = "lean_quotes"

// maxLeanChanges is how many changes an entry on the profile lean may ask for, each with a quote of its own.
const maxLeanChanges = 2

// leanWayForward ends each refusal of the profile lean.
const leanWayForward = "way forward: set its profile to " + runprofile.LightProfile +
	"; `lym board entry-types` says when a task may take " + runprofile.LeanProfile + " and how its " + LeanQuotesKey + " read"

// LeanQuote quotes one change an entry asks for, both texts word for word from the entry's body.
type LeanQuote struct {
	// Where is the words that name the file and the function to change.
	Where string `json:"where"`
	// What is the words that say what the code shall do there.
	What string `json:"what"`
}

// trimLeanQuotes returns quotes with the space around each text removed, nil for none.
func trimLeanQuotes(quotes []LeanQuote) []LeanQuote {
	var trimmed []LeanQuote
	for _, quote := range quotes {
		trimmed = append(trimmed, LeanQuote{Where: strings.TrimSpace(quote.Where), What: strings.TrimSpace(quote.What)})
	}
	return trimmed
}

// checkLeanPatch refuses a patch that moves existing onto the profile lean and gives no quotes of its own.
// Quotes an earlier write left on the entry do not count, since they answered for the task as it was then.
func checkLeanPatch(existing Task, fields map[string]any) error {
	profile, _ := fields["profile"].(string)
	if _, given := fields[LeanQuotesKey]; given || profile != runprofile.LeanProfile || existing.Profile == runprofile.LeanProfile {
		return nil
	}
	return fmt.Errorf("entry %q cannot take profile %s: the write gives no %s; %s", existing.Slug, runprofile.LeanProfile, LeanQuotesKey, leanWayForward)
}

// checkLeanQuotes returns the first refusal, in after's order, of the write that turns loaded into after.
// It refuses an entry on the profile lean whose quotes or touches do not bear the choice out.
// An entry whose profile, body, touches and quotes the write leaves alone is not judged.
func checkLeanQuotes(loaded, after []Task) error {
	before := tasksBySlug(loaded)
	for _, task := range after {
		if task.Profile != runprofile.LeanProfile {
			continue
		}
		prior := before[task.Slug]
		if prior.Profile == task.Profile && prior.Body == task.Body &&
			slices.Equal(prior.Touches, task.Touches) && slices.Equal(prior.LeanQuotes, task.LeanQuotes) {
			continue
		}
		if fault := leanFault(task); fault != "" {
			return fmt.Errorf("entry %q cannot take profile %s: %s; %s", task.Slug, runprofile.LeanProfile, fault, leanWayForward)
		}
	}
	return nil
}

// leanFault says why the quotes and touches of task do not bear out the profile lean, "" when they do.
func leanFault(task Task) string {
	switch {
	case len(task.LeanQuotes) == 0:
		return "it carries no " + LeanQuotesKey
	case len(task.LeanQuotes) > maxLeanChanges:
		return fmt.Sprintf("its %s name %d changes, and such a task asks for at most %d", LeanQuotesKey, len(task.LeanQuotes), maxLeanChanges)
	case !slices.ContainsFunc(task.Touches, namesFile):
		return "its " + TouchesKey + " name no file"
	}
	for i, quote := range task.LeanQuotes {
		for _, text := range []struct{ key, words string }{{"where", quote.Where}, {"what", quote.What}} {
			if text.words == "" {
				return fmt.Sprintf("quote %d of its %s has no %q", i+1, LeanQuotesKey, text.key)
			}
			if !strings.Contains(task.Body, text.words) {
				return fmt.Sprintf("its body does not hold word for word the %q of quote %d of its %s, %q", text.key, i+1, LeanQuotesKey, text.words)
			}
		}
	}
	return ""
}
