// deployrecord.go holds the hub's record of the operator's deploys from Slack:
// the one answer that may still be confirmed, the confirmation that last used one up,
// and the released deploys whose result is still to be posted.

package slackengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/state"
)

// deployRecord is the hub's record of the operator's deploys from Slack.
type deployRecord struct {
	// Offer is the last answer that named a commit to confirm, nil when none may be confirmed.
	Offer *deployOffer `json:"offer,omitempty"`
	// Released are the released deploys whose result is not posted yet.
	Released []releasedDeploy `json:"released,omitempty"`
	// Used is the last confirmation that used up an answer, nil before the first one.
	Used *usedConfirmation `json:"used,omitempty"`
}

// usedConfirmation is the Slack message that confirmed an answer.
type usedConfirmation struct {
	// Channel is the id of the channel the message was written in, and TS the timestamp Slack gave it.
	Channel string `json:"channel"`
	TS      string `json:"ts"`
}

// deployOffer is one answer that told the operator what would be deployed.
type deployOffer struct {
	// Commit is the full id of the commit the answer named.
	Commit string `json:"commit"`
	// PostedTS is the timestamp Slack gave the answer, and PostedAt this machine's time of it.
	PostedTS string    `json:"posted_ts"`
	PostedAt time.Time `json:"posted_at"`
}

// releasedDeploy is one deploy the operator released from Slack.
type releasedDeploy struct {
	// Action is the slug of the board action that runs the deploy.
	Action string `json:"action"`
	// Channel is the id of the channel the result is posted to.
	Channel string `json:"channel"`
}

// readDeployRecord reads the deploy record at path, and reads a missing file as an empty record.
func readDeployRecord(path string) (deployRecord, error) {
	record, _, err := state.ReadJSON[deployRecord](path, recordLockPath(path))
	if err != nil {
		return deployRecord{}, fmt.Errorf("slack: read the deploy record %s: %w", path, err)
	}
	return record, nil
}

// updateDeployRecord applies change to the deploy record at path under the record's lock.
func updateDeployRecord(path string, change func(*deployRecord)) error {
	err := state.UpdateJSON(path, recordLockPath(path), func(current deployRecord, _ bool) (deployRecord, error) {
		change(&current)
		return current, nil
	})
	if err != nil {
		return fmt.Errorf("slack: write the deploy record %s: %w", path, err)
	}
	return nil
}
