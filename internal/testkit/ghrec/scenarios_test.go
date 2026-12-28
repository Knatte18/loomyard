// scenarios_test.go holds the scenarios the package's recordings are made from, and what drives them.

package ghrec_test

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/testkit/ghrec"
)

// The text a scenario sets on the pull request before it sets the pull request's own text back.
const (
	scenarioTitle = "ghrec scenario title"
	scenarioBody  = "ghrec scenario body\n\nSet by a recording run, which sets the pull request's own text back at its end."
)

// restoreTimeout bounds setting the pull request's own text back, which outlives a cancelled scenario.
const restoreTimeout = time.Minute

// scenario drives a pullrequest client through the steps of one recording.
type scenario struct {
	// run drives client on pull request number, whose base branch is base, and returns what it read at each step.
	// It also returns the values it read that its recording holds as placeholders.
	run func(ctx context.Context, client *pullrequest.Client, number int, base string) ([]ghrec.Reading, ghrec.Bindings)
}

// scenarios are the package's scenarios by recording name.
var scenarios = map[string]scenario{
	"pull-request-edit": {run: editPullRequest},
}

// scenarioBindings returns the placeholders every recording holds for the pull request it was made on:
// number of owner/repo into base, and the text the scenario sets on it.
func scenarioBindings(owner, repo string, number int, base string) ghrec.Bindings {
	return ghrec.Bindings{
		"{owner}":  owner,
		"{repo}":   repo,
		"{number}": strconv.Itoa(number),
		"{base}":   base,
		"{title}":  scenarioTitle,
		"{body}":   scenarioBody,
	}
}

// recordedStatus is the part of a pull request's status that the recordings' readings hold.
type recordedStatus struct {
	State            pullrequest.State
	HeadSHA          string
	Approved         bool
	ChangesRequested bool
	Draft            bool
	MergeableState   string
	Title            string
	Body             string
}

// recorded returns the part of status a reading holds.
func recorded(status pullrequest.Status) recordedStatus {
	return recordedStatus{
		State:            status.State,
		HeadSHA:          status.HeadSHA,
		Approved:         status.Approved,
		ChangesRequested: status.ChangesRequested,
		Draft:            status.Draft,
		MergeableState:   status.MergeableState,
		Title:            status.Title,
		Body:             status.Body,
	}
}

// editPullRequest reads whether base's rules require a pull request, then the pull request's status.
// It sets the scenario's text on the pull request, reads its status again, and sets the pull request's own text back.
// It edits nothing when the first status read fails, or when that text holds a secret, since it then cannot set it back.
// Its recording holds the pull request's head commit, own title and own body as placeholders.
func editPullRequest(ctx context.Context, client *pullrequest.Client, number int, base string) (readings []ghrec.Reading, read ghrec.Bindings) {
	required, err := client.RequiresPullRequest(ctx, base)
	readings = append(readings, ghrec.NewReading("requires-pull-request", required, err))
	before, err := client.Status(ctx, number)
	readings = append(readings, ghrec.NewReading("status", recorded(before), err))
	if err != nil {
		return readings, nil
	}
	own, ownErr := pullrequest.NewText(before.Title, before.Body)
	scenarioText, scenarioErr := pullrequest.NewText(scenarioTitle, scenarioBody)
	if err := errors.Join(ownErr, scenarioErr); err != nil {
		return append(readings, ghrec.NewReading("edit", nil, err)), nil
	}
	defer func() {
		restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restoreTimeout)
		defer cancel()
		readings = append(readings, ghrec.NewReading("restore", nil, client.Edit(restoreCtx, number, own)))
	}()
	readings = append(readings, ghrec.NewReading("edit", nil, client.Edit(ctx, number, scenarioText)))
	after, err := client.Status(ctx, number)
	readings = append(readings, ghrec.NewReading("status-after-edit", recorded(after), err))
	return readings, ghrec.Bindings{"{head}": before.HeadSHA, "{pr-title}": before.Title, "{pr-body}": before.Body}
}
