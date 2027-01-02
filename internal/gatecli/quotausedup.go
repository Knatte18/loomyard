// quotausedup.go tells a run whose tests met a used-up quota of an outside service from one that judged the code.

package gatecli

import (
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/quotanotice"
)

// quotaUsedUp returns the reason of a run in which every failed test printed that a quota was used up.
// The reason names those tests and what each said of the quota.
// It returns none for a run with any other failure.
// It returns none for one that was stopped, left a stray file, kept an edited file or had a test binary end early.
func quotaUsedUp(result tierResult) []gateslot.Unjudged {
	stopped := result.record.TimedOut || result.processCapped || result.memoryStopped
	changed := result.strayLine != "" || result.editedLine != ""
	unexplained := len(result.buildErrors) > 0 || len(result.cutShort) > 0
	if result.record.ExitCode == 0 || stopped || changed || unexplained || len(result.failures) == 0 {
		return nil
	}
	log := string(result.log)
	var named []string
	for _, failure := range result.failures {
		test, _, _ := strings.Cut(failure.test, "/")
		quota, noticed := quotanotice.Find(log, test)
		if test == "" || !noticed {
			return nil
		}
		// The closing line that names the reason is read up to its first semicolon.
		entry := strings.ReplaceAll(test+": "+quota, ";", ",")
		if !slices.Contains(named, entry) {
			named = append(named, entry)
		}
	}
	return []gateslot.Unjudged{{Cause: gateslot.CauseQuotaUsedUp, Named: strings.Join(named, ", ")}}
}
