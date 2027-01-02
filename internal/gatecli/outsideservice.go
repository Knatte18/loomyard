// outsideservice.go tells a run whose tests an outside service kept from a verdict from one that judged the code.

package gatecli

import (
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/noverdict"
)

// outsideServiceFault returns the reason of a run whose every failed test an outside service kept from a verdict.
// The reason names those tests and what each said of the service.
// Its cause is a service that was down when any of them met one, and a used-up quota otherwise.
// It returns none for a run with any other failure.
// It returns none for one that was stopped, left a stray file, kept an edited file or had a test binary end early.
func outsideServiceFault(result tierResult) []gateslot.Unjudged {
	stopped := result.record.TimedOut || result.processCapped || result.memoryStopped
	changed := result.strayLine != "" || result.editedLine != ""
	unexplained := len(result.buildErrors) > 0 || len(result.cutShort) > 0
	if result.record.ExitCode == 0 || stopped || changed || unexplained || len(result.failures) == 0 {
		return nil
	}
	log := string(result.log)
	cause := gateslot.CauseQuotaUsedUp
	var named []string
	for _, failure := range result.failures {
		test, _, _ := strings.Cut(failure.test, "/")
		noticed, detail, ok := noverdict.Find(log, test)
		if test == "" || !ok {
			return nil
		}
		if noticed == noverdict.ServiceDown {
			cause = gateslot.CauseServiceDown
		}
		// The closing line that names the reason is read up to its first semicolon.
		entry := strings.ReplaceAll(test+": "+detail, ";", ",")
		if !slices.Contains(named, entry) {
			named = append(named, entry)
		}
	}
	return []gateslot.Unjudged{{Cause: cause, Named: strings.Join(named, ", ")}}
}
