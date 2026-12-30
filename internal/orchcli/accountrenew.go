// accountrenew.go moves a live orch to another account when its setting calls for it.
// A move that fails puts the run's account record back.

package orchcli

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// renewOrchAccount relaunches the live orch strand with a resume when the account its run launched under must move.
// Without always it moves only a run that fails the check against the orch's setting, or whose move never launched;
// with always it moves whenever the setting resolves to another account now.
// The resume carries the session's transcript to the new account.
// It returns the relaunch's prompt source, empty when it relaunched nothing.
// A renewal that fails leaves the orch running on its account and adds a warning to report.
// A relaunch that fails with the orch still on its old account puts the run's account record back,
// so the next check finds the orch where it runs.
func (c *orchCLI) renewOrchAccount(strand reedengine.StrandStatus, always bool, report *BeamUpReport) (string, error) {
	renewal := c.renewRunAccount(strand.GUID, always, "the orch runs on as it is", report)
	if !renewal.Moved {
		return "", nil
	}
	st, err := orchengine.LoadState(c.paths)
	if err != nil {
		return "", c.restoreRunAccount(strand.GUID, renewal, err)
	}
	// A refresh or distill gives the same process a new session, which only the orch state records.
	if st.Strand != strand.GUID || st.SessionID == "" {
		st.SessionID = renewal.SessionID
	}
	st.RunDir = renewal.RunDir
	logger.Info("orch: relaunching the orch on another account", "strandGUID", strand.GUID, "account", renewal.Account.Number, "reason", renewal.Reason)
	_, source, err := c.relaunchStrand(st, strand, true, launchNote{}, false, report)
	if err != nil {
		return "", c.restoreRunAccount(strand.GUID, renewal, err)
	}
	return source, nil
}

// renewRunAccount renews the account the run of the strand guid launched under.
// A receiver with no renewal wired moves nothing.
// A renewal that fails moves nothing and adds a warning to report, where onFailure says what then happens to the orch.
func (c *orchCLI) renewRunAccount(guid string, always bool, onFailure string, report *BeamUpReport) shuttleengine.RunAccountRenewal {
	if c.renewAccount == nil {
		return shuttleengine.RunAccountRenewal{}
	}
	renewal, err := c.renewAccount(guid, always)
	if err != nil {
		logger.Warn("orch: the orch's account was not renewed", "strandGUID", guid, "cause", err)
		report.Warnings = append(report.Warnings, fmt.Sprintf("the orch's account was not checked against its setting (%v), so %s; way forward: fix the cause it names, then run `lym beam start`", err, onFailure))
		return shuttleengine.RunAccountRenewal{}
	}
	return renewal
}

// restoreRunAccount puts back the account record renewal moved, unless the strand guid no longer runs.
// A listing that fails leaves that open, so the record goes back then too.
// It returns cause, joined with any failure of the listing or the restore.
func (c *orchCLI) restoreRunAccount(guid string, renewal shuttleengine.RunAccountRenewal, cause error) error {
	strands, listErr := c.strands.Strands()
	if listErr == nil {
		if strand, listed := trackedStrand(strands, guid); !listed || !strand.Live {
			return cause
		}
	}
	var restoreErr error
	if renewal.Restore != nil {
		restoreErr = renewal.Restore()
	}
	return errors.Join(cause, listErr, restoreErr)
}
