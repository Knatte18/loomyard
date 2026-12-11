// prreview_test.go covers the PR-Review row against a fake pull-request API and a temp record.
// It pins the mode decision, the push, finding or opening the pull request, and the record it keeps.
// It also pins the failures it halts or returns on.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// scriptedCall is one scripted answer of a fakePullRequestAPI method.
type scriptedCall struct {
	ref    pullrequest.Ref
	found  bool
	status pullrequest.Status
	sha    string
	err    error
}

// fakePullRequestAPI is a pullrequest.API that records every call with its arguments.
// It answers each method from a list of scripted results, one per call, and the last result repeats.
// A method with no script answers the zero result.
type fakePullRequestAPI struct {
	mu      sync.Mutex
	calls   []string
	scripts map[string][]scriptedCall
	used    map[string]int
	// statusCalls counts the Status calls, which the once-a-minute poll bound is read from.
	statusCalls int
	// onCall, when set, is told each method's name as it is called.
	onCall func(method string)
	// title and body are the text the pull request holds on this fake's GitHub.
	// A successful Create or Edit sets them, and a test may preset them.
	title string
	body  string
}

var _ pullrequest.API = (*fakePullRequestAPI)(nil)

func (f *fakePullRequestAPI) next(method, record string) scriptedCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, method+" "+record)
	if f.onCall != nil {
		f.onCall(method)
	}
	if method == "Status" {
		f.statusCalls++
	}
	script := f.scripts[method]
	if len(script) == 0 {
		return scriptedCall{}
	}
	if f.used == nil {
		f.used = map[string]int{}
	}
	i := min(f.used[method], len(script)-1)
	f.used[method]++
	return script[i]
}

func (f *fakePullRequestAPI) FindOpen(_ context.Context, head, base string) (pullrequest.Ref, bool, error) {
	s := f.next("FindOpen", head+" "+base)
	return s.ref, s.found, s.err
}

func (f *fakePullRequestAPI) Create(_ context.Context, head, base, title, body string) (pullrequest.Ref, error) {
	s := f.next("Create", fmt.Sprintf("%s %s|%s|%s", head, base, title, body))
	if s.err == nil {
		f.hold(title, body)
	}
	return s.ref, s.err
}

func (f *fakePullRequestAPI) Edit(_ context.Context, number int, title, body string) error {
	s := f.next("Edit", fmt.Sprintf("%d|%s|%s", number, title, body))
	if s.err == nil {
		f.hold(title, body)
	}
	return s.err
}

// Status answers the scripted status, with the title and body the fake holds where the script sets none.
func (f *fakePullRequestAPI) Status(_ context.Context, number int) (pullrequest.Status, error) {
	s := f.next("Status", fmt.Sprint(number))
	f.mu.Lock()
	defer f.mu.Unlock()
	status := s.status
	if status.Title == "" {
		status.Title = f.title
	}
	if status.Body == "" {
		status.Body = f.body
	}
	return status, s.err
}

// hold sets the text the pull request holds on this fake's GitHub.
func (f *fakePullRequestAPI) hold(title, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.title, f.body = title, body
}

func (f *fakePullRequestAPI) Close(_ context.Context, number int, comment string) error {
	return f.next("Close", fmt.Sprintf("%d %s", number, comment)).err
}

func (f *fakePullRequestAPI) Merge(_ context.Context, number int, expectedHead string, squash bool, title, message string) (string, error) {
	s := f.next("Merge", fmt.Sprintf("%d|%s|%v|%s|%s", number, expectedHead, squash, title, message))
	return s.sha, s.err
}

func (f *fakePullRequestAPI) Reopen(_ context.Context, number int) error {
	return f.next("Reopen", fmt.Sprint(number)).err
}

func (f *fakePullRequestAPI) SetDraft(_ context.Context, number int, draft bool) error {
	return f.next("SetDraft", fmt.Sprintf("%d %v", number, draft)).err
}

func (f *fakePullRequestAPI) Comment(_ context.Context, number int, body string) error {
	return f.next("Comment", fmt.Sprintf("%d %s", number, body)).err
}

// RequiresPullRequest answers the scripted call's found as whether the branch's rules require a pull request.
func (f *fakePullRequestAPI) RequiresPullRequest(_ context.Context, branch string) (bool, error) {
	s := f.next("RequiresPullRequest", branch)
	return s.found, s.err
}

// RequiredChecks records the call and answers no checks.
func (f *fakePullRequestAPI) RequiredChecks(_ context.Context, base, head string) ([]pullrequest.Check, error) {
	f.next("RequiredChecks", base+" "+head)
	return nil, nil
}

func TestPRReview_Call(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	githubOrigin := Origin{URL: "https://github.com/acme/widgets.git", Upstream: true}
	localOrigin := Origin{}
	open := scriptedCall{status: pullrequest.Status{State: pullrequest.StateOpen}}
	created := scriptedCall{ref: pullrequest.Ref{Number: 7, URL: "https://github.com/acme/widgets/pull/7"}}
	closed := scriptedCall{status: pullrequest.Status{State: pullrequest.StateClosed}}
	const (
		wantCreateCall  = "Create task main|Change title|" + wantPRBody
		wantEditSeven   = "Edit 7|Change title|" + wantPRBody
		localNoReason   = "no pull request: beam.pull_request for this landing is review and the task pair has no origin remote"
		taskHead        = "head-new"
		recordedGated   = "head-old"
		recordedURLSeen = "https://github.com/acme/widgets/pull/7"
	)
	// mergedAtHead ends the wait of a row whose task head is taskHead: the pull request is merged at that head.
	mergedAtHead := scriptedCall{status: pullrequest.Status{State: pullrequest.StateMerged, HeadSHA: taskHead}}

	tests := []struct {
		name string
		// mode is beam.pull_request for the landing run, as the Mode seam reads it.
		mode string
		// modeErr makes the Mode seam fail.
		modeErr error
		origin  Origin
		record  *pullrequest.Record
		dirty   []string
		scripts map[string][]scriptedCall
		pushErr error
		// taskEmpty makes the task branch hold no commit beyond its parent.
		taskEmpty bool
		// taskErr makes the TaskHasCommits seam fail.
		taskErr error
		// verdict is what Deps.DriftVerdict answers; empty leaves the seam nil.
		verdict string
		// tented runs the row inside a tent.
		tented bool

		wantOutcome shedengine.Outcome
		wantHalt    bool
		// wantHaltKind is the halt kind the row must record; empty leaves it unchecked.
		wantHaltKind HaltKind
		wantReason   []string
		// wantNotInReason are substrings the reason must not hold.
		wantNotInReason []string
		wantErr         bool
		// wantErrText is a substring the returned error must hold.
		wantErrText string
		wantCalls   []string
		wantPushes  int
		wantRecord  *pullrequest.Record
		// wantNoRecord asserts the record's file is gone; a case with neither it nor wantRecord leaves the record unchecked.
		wantNoRecord bool
		// commitErr is what the CommitRecord seam fails with.
		commitErr error
		// wantCommits is how many times the row commits the record.
		wantCommits int
	}{
		{
			name: "OffReadsTheParentRulesAndIsDone", mode: "off", origin: githubOrigin,
			wantOutcome: shedengine.Done,
			wantCalls:   []string{"RequiresPullRequest main"},
		},
		{
			name: "OffWithAParentRuleRequiringAPullRequestOpensOne", mode: "off", origin: githubOrigin, wantCommits: 2,
			scripts:     map[string][]scriptedCall{"RequiresPullRequest": {{found: true}}, "Create": {created}, "Status": {mergedAtHead}},
			wantOutcome: shedengine.Done, wantPushes: 1,
			wantCalls:  []string{"RequiresPullRequest main", "FindOpen task main", wantCreateCall, "Status 7"},
			wantRecord: &pullrequest.Record{Number: 7, URL: recordedURLSeen, Base: "main", Head: "task", GatedHead: taskHead},
		},
		{
			name: "AnUnreadableParentRuleReadsAsNoRuleAndIsDone", mode: "off", origin: githubOrigin,
			scripts:     map[string][]scriptedCall{"RequiresPullRequest": {{err: githubErrorResponse(http.StatusNotFound, "Not Found")}}},
			wantOutcome: shedengine.Done,
			wantCalls:   []string{"RequiresPullRequest main"},
		},
		{
			name: "AnUnreadableParentRuleWithARecordedPullRequestHaltsAndKeepsThePullRequest", mode: "off", origin: githubOrigin,
			record:      &pullrequest.Record{Number: 7},
			scripts:     map[string][]scriptedCall{"RequiresPullRequest": {{err: githubErrorResponse(http.StatusNotFound, "Not Found")}}},
			wantOutcome: shedengine.Stuck, wantHalt: true,
			wantReason: []string{"read GitHub's rules for the parent branch", "Not Found", "lym loom resume"},
			wantCalls:  []string{"RequiresPullRequest main"},
			wantRecord: &pullrequest.Record{Number: 7},
		},
		{
			name: "AnUnresolvableTokenOnTheParentRuleReadReadsAsNoRuleAndIsDone", mode: "off", origin: githubOrigin,
			scripts:     map[string][]scriptedCall{"RequiresPullRequest": {{err: &url.Error{Op: "Get", URL: "https://api.github.com", Err: githubclient.ErrTokenUnresolvable}}}},
			wantOutcome: shedengine.Done,
			wantCalls:   []string{"RequiresPullRequest main"},
		},
		{
			name: "ATransientParentRuleReadIsAnError", mode: "off", origin: githubOrigin,
			scripts: map[string][]scriptedCall{"RequiresPullRequest": {{err: context.DeadlineExceeded}}},
			wantErr: true, wantErrText: "read GitHub's rules for the parent branch",
			wantCalls: []string{"RequiresPullRequest main"},
		},
		{
			name: "AnEmptyTaskBranchUnderOffDoesNotReadTheParentRules", mode: "off", origin: githubOrigin, taskEmpty: true,
			wantOutcome: shedengine.Done,
		},
		{
			name: "ALocalOriginUnderOffDoesNotReadTheParentRules", mode: "off", origin: localOrigin,
			wantOutcome: shedengine.Done,
		},
		{
			name: "NoClosesTheRecordedOpenPullRequestAndRemovesTheRecord", mode: "review", origin: localOrigin, wantCommits: 1,
			record:      &pullrequest.Record{Number: 7},
			scripts:     map[string][]scriptedCall{"Status": {open}},
			wantOutcome: shedengine.Done, wantNoRecord: true,
			wantCalls: []string{"Status 7", "Close 7 lym closed this pull request: " + localNoReason},
		},
		{
			name: "NoLeavesAMergedPullRequestAndRemovesTheRecord", mode: "off", origin: githubOrigin, wantCommits: 1,
			record:      &pullrequest.Record{Number: 7},
			scripts:     map[string][]scriptedCall{"Status": {{status: pullrequest.Status{State: pullrequest.StateMerged}}}},
			wantOutcome: shedengine.Done, wantNoRecord: true,
			wantCalls: []string{"RequiresPullRequest main", "Status 7"},
		},
		{
			name: "AFailedModeLookupHaltsNamingTheErrorAndTheFix", modeErr: errors.New("bad yaml"), origin: githubOrigin,
			wantOutcome: shedengine.Stuck, wantHalt: true,
			wantReason: []string{"beam.pull_request for this landing could not be read", "bad yaml", "lym config beam --set pull_request=", "in the prime's worktree", "run_settings", "lym loom resume"},
		},
		{
			name: "MergeWithALocalOriginHaltsWithItsWayForward", mode: "trail", origin: localOrigin,
			wantOutcome: shedengine.Stuck, wantHalt: true,
			wantReason:      []string{"lym loom resume"},
			wantNotInReason: []string{"lym batten cancel"},
		},
		{
			name: "AMergeModeLeavesThePullRequestToFinalizeWithNoPushOrGitHubCall", mode: "trail", origin: githubOrigin,
			wantOutcome: shedengine.Done, wantNoRecord: true,
		},
		{
			name: "FirstYesPushesCreatesAndRecordsThePullRequest", mode: "review", origin: githubOrigin, wantCommits: 2,
			scripts:     map[string][]scriptedCall{"Create": {created}, "Status": {mergedAtHead}},
			wantOutcome: shedengine.Done, wantPushes: 1,
			wantCalls:  []string{"FindOpen task main", wantCreateCall, "Status 7"},
			wantRecord: &pullrequest.Record{Number: 7, URL: recordedURLSeen, Base: "main", Head: "task", GatedHead: taskHead},
		},
		{
			name: "ReentryEditsTheRecordedPullRequestKeepsItsGatedHeadAndTheContinueFlag", mode: "review", origin: githubOrigin, wantCommits: 2,
			record:      &pullrequest.Record{Number: 7, URL: recordedURLSeen, GatedHead: recordedGated, Continue: true},
			dirty:       []string{"wip.go"},
			scripts:     map[string][]scriptedCall{"Status": {open, {status: pullrequest.Status{State: pullrequest.StateMerged, HeadSHA: recordedGated}}}},
			wantOutcome: shedengine.Stuck, wantHalt: true,
			wantReason: []string{"uncommitted changes: wip.go"},
			wantCalls:  []string{"Status 7", wantEditSeven, "Status 7"},
			wantRecord: &pullrequest.Record{Number: 7, URL: recordedURLSeen, Base: "main", Head: "task", GatedHead: recordedGated, Continue: true},
		},
		{
			name: "ReentryOnADraftMarksItReadyForReviewBeforeTheEdit", mode: "review", origin: githubOrigin, wantCommits: 2,
			record:      &pullrequest.Record{Number: 7, URL: recordedURLSeen, GatedHead: recordedGated},
			dirty:       []string{"wip.go"},
			scripts:     map[string][]scriptedCall{"Status": {{status: pullrequest.Status{State: pullrequest.StateOpen, Draft: true}}, {status: pullrequest.Status{State: pullrequest.StateMerged, HeadSHA: recordedGated}}}},
			wantOutcome: shedengine.Stuck, wantHalt: true,
			wantReason: []string{"uncommitted changes: wip.go"},
			wantCalls:  []string{"Status 7", "SetDraft 7 false", wantEditSeven, "Status 7"},
		},
		{
			name: "ReentryRefreshesTheBodyWithTheRegressionCheckOnce", mode: "review", origin: githubOrigin, verdict: testVerdict, wantCommits: 2,
			record:      &pullrequest.Record{Number: 7, URL: recordedURLSeen, GatedHead: recordedGated},
			dirty:       []string{"wip.go"},
			scripts:     map[string][]scriptedCall{"Status": {open, {status: pullrequest.Status{State: pullrequest.StateMerged, HeadSHA: recordedGated}}}},
			wantOutcome: shedengine.Stuck, wantHalt: true,
			wantReason: []string{"uncommitted changes: wip.go"},
			wantCalls:  []string{"Status 7", "Edit 7|Change title|" + wantPRBodyWithVerdict, "Status 7"},
		},
		{
			name: "YesWithNoneRecordedButOneOpenReusesIt", mode: "review", origin: githubOrigin, wantCommits: 2,
			scripts:     map[string][]scriptedCall{"FindOpen": {{ref: pullrequest.Ref{Number: 9, URL: "u9"}, found: true}}, "Status": {mergedAtHead}},
			wantOutcome: shedengine.Done, wantPushes: 1,
			wantCalls:  []string{"FindOpen task main", "Edit 9|Change title|" + wantPRBody, "Status 9"},
			wantRecord: &pullrequest.Record{Number: 9, URL: "u9", Base: "main", Head: "task", GatedHead: taskHead},
		},
		{
			name: "ReviewEndedAtTheGatedHeadKeepsTheRecordAndWaitsOnlyToJudgeIt", mode: "review", origin: githubOrigin,
			record:      &pullrequest.Record{Number: 7, ReviewEnded: true, GatedHead: taskHead},
			scripts:     map[string][]scriptedCall{"Status": {closed}},
			wantOutcome: shedengine.Done, wantPushes: 1,
			wantCalls:  []string{"Status 7"},
			wantRecord: &pullrequest.Record{Number: 7, ReviewEnded: true, GatedHead: taskHead},
		},
		{
			name: "ReviewEndedPastTheGatedHeadOpensANewPullRequest", mode: "review", origin: githubOrigin, wantCommits: 3,
			record:      &pullrequest.Record{Number: 7, ReviewEnded: true, GatedHead: recordedGated},
			scripts:     map[string][]scriptedCall{"Create": {{ref: pullrequest.Ref{Number: 8, URL: "u8"}}}, "Status": {mergedAtHead}},
			wantOutcome: shedengine.Done, wantPushes: 1,
			wantCalls:  []string{"FindOpen task main", wantCreateCall, "Status 8"},
			wantRecord: &pullrequest.Record{Number: 8, URL: "u8", Base: "main", Head: "task", GatedHead: taskHead},
		},
		{
			name: "NonTransientPushFailureHaltsNamingFabricPush", mode: "review", origin: githubOrigin,
			pushErr:     errors.New("rejected"),
			wantOutcome: shedengine.Stuck, wantHalt: true, wantPushes: 1,
			wantReason: []string{"rejected", "lym fabric push", "lym loom resume"},
		},
		{
			name: "TransientPushFailureIsAnError", mode: "review", origin: githubOrigin,
			pushErr: context.DeadlineExceeded,
			wantErr: true, wantPushes: 1,
		},
		{
			name: "UnresolvableTokenWrappedInAURLErrorHaltsNamingGhAuthLogin", mode: "review", origin: githubOrigin,
			scripts:     map[string][]scriptedCall{"FindOpen": {{err: &url.Error{Op: "Get", URL: "https://api.github.com", Err: githubclient.ErrTokenUnresolvable}}}},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantPushes: 1,
			wantCalls:  []string{"FindOpen task main"},
			wantReason: []string{"gh auth login --hostname github.com", "lym loom resume"},
		},
		{
			name: "EmptyTaskBranchUnderOnIsDoneWithNoPushAndNoGitHubCall", mode: "review", origin: githubOrigin, taskEmpty: true,
			wantOutcome: shedengine.Done, wantNoRecord: true,
		},
		{
			name: "EmptyTaskBranchClosesTheRecordedOpenPullRequestAndRemovesTheRecord", mode: "review", origin: githubOrigin, taskEmpty: true, wantCommits: 1,
			record:      &pullrequest.Record{Number: 7},
			scripts:     map[string][]scriptedCall{"Status": {open}},
			wantOutcome: shedengine.Done, wantNoRecord: true,
			wantCalls: []string{"Status 7", "Close 7 lym closed this pull request: " + emptyBranchReason},
		},
		{
			name: "FailingTaskCommitReadIsAnErrorNamingItWithNoPushAndNoGitHubCall", mode: "review", origin: githubOrigin,
			taskErr: errors.New("rev-list failed"),
			wantErr: true, wantErrText: "read whether the task branch has commits beyond its parent",
		},
		{
			name: "RejectedTokenWrappedInAURLErrorHaltsNamingTheToken", mode: "review", origin: githubOrigin,
			scripts:     map[string][]scriptedCall{"FindOpen": {{err: &url.Error{Op: "Get", URL: "https://api.github.com", Err: fmt.Errorf("%w: the token from GH_TOKEN (401)", githubclient.ErrTokenRejected)}}}},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantPushes: 1,
			wantCalls:  []string{"FindOpen task main"},
			wantReason: []string{"GH_TOKEN, GITHUB_TOKEN", "lym loom resume"},
		},
		{
			name: "UnauthorizedResponseHaltsNamingTheToken", mode: "review", origin: githubOrigin,
			scripts:     map[string][]scriptedCall{"FindOpen": {{err: githubErrorResponse(http.StatusUnauthorized, "Bad credentials")}}},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantPushes: 1,
			wantCalls:  []string{"FindOpen task main"},
			wantReason: []string{"Bad credentials", "GH_TOKEN", "can reach the repository", "lym loom resume"},
		},
		{
			name: "ForbiddenResponseHaltsNamingTheToken", mode: "review", origin: githubOrigin,
			scripts:     map[string][]scriptedCall{"FindOpen": {{err: githubErrorResponse(http.StatusForbidden, "Resource not accessible")}}},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantPushes: 1,
			wantCalls:  []string{"FindOpen task main"},
			wantReason: []string{"Resource not accessible", "GH_TOKEN", "lym loom resume"},
		},
		{
			name: "UnprocessableResponseHaltsSayingWhatA422MeansAndNotNamingTheToken", mode: "review", origin: githubOrigin,
			scripts:     map[string][]scriptedCall{"Create": {{err: githubErrorResponse(http.StatusUnprocessableEntity, "No commits between main and task")}}},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantPushes: 1,
			wantCalls:       []string{"FindOpen task main", wantCreateCall},
			wantReason:      []string{"No commits between main and task", "(422)", "accepted the token but not the request", "lym loom resume"},
			wantNotInReason: []string{"GH_TOKEN"},
		},
		{
			name: "NotFoundHaltsNamingGitHubsMessageAndNotTheToken", mode: "review", origin: githubOrigin,
			scripts:     map[string][]scriptedCall{"FindOpen": {{err: githubErrorResponse(http.StatusNotFound, "Not Found")}}},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantPushes: 1,
			wantCalls:       []string{"FindOpen task main"},
			wantReason:      []string{"Not Found", "fix what GitHub's message names", "lym loom resume"},
			wantNotInReason: []string{"GH_TOKEN"},
		},
		{
			name: "TransientGitHubErrorIsAnError", mode: "review", origin: githubOrigin,
			scripts: map[string][]scriptedCall{"FindOpen": {{err: context.DeadlineExceeded}}},
			wantErr: true, wantPushes: 1,
			wantCalls: []string{"FindOpen task main"},
		},
		{
			name: "AFailingCommitOfTheNewRecordIsAnErrorNamingIt", mode: "review", origin: githubOrigin,
			scripts:   map[string][]scriptedCall{"Create": {created}},
			commitErr: errors.New("push stopped"),
			wantErr:   true, wantErrText: "commit the pull request record", wantPushes: 1, wantCommits: 1,
			wantCalls: []string{"FindOpen task main", wantCreateCall},
		},
		{
			name: "AFailingCommitOfTheRecordRemovalIsAnErrorNamingIt", mode: "review", origin: localOrigin,
			record:    &pullrequest.Record{Number: 7},
			scripts:   map[string][]scriptedCall{"Status": {open}},
			commitErr: errors.New("push stopped"),
			wantErr:   true, wantErrText: "commit the pull request record", wantCommits: 1,
			wantCalls: []string{"Status 7", "Close 7 lym closed this pull request: " + localNoReason},
		},
		{
			name: "ATentedYesHaltsBeforeThePushAndEveryGitHubCall", mode: "review", origin: githubOrigin, tented: true,
			wantOutcome: shedengine.Stuck, wantHalt: true, wantHaltKind: HaltTented,
			wantReason:   []string{"inside a tent", "lym loom step --until-stop", "host shell", "/wt/task"},
			wantNoRecord: true,
		},
		{
			name: "ATentedNoHaltsBeforeClosingTheRecordedPullRequestAndKeepsTheRecord", mode: "review", origin: localOrigin, tented: true,
			record:      &pullrequest.Record{Number: 7},
			scripts:     map[string][]scriptedCall{"Status": {open}},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantHaltKind: HaltTented,
			wantReason: []string{"lym loom step --until-stop"},
			wantCalls:  []string{"Status 7"},
			wantRecord: &pullrequest.Record{Number: 7},
		},
		{
			name: "ATentedNoWithAMergedPullRequestRemovesTheRecordWithNoHalt", mode: "review", origin: localOrigin, tented: true, wantCommits: 1,
			record:      &pullrequest.Record{Number: 7},
			scripts:     map[string][]scriptedCall{"Status": {{status: pullrequest.Status{State: pullrequest.StateMerged}}}},
			wantOutcome: shedengine.Done, wantNoRecord: true,
			wantCalls: []string{"Status 7"},
		},
		{
			name: "ATentedMergeModeLeavesThePullRequestToFinalizeWithNoHalt", mode: "trail", origin: githubOrigin, tented: true,
			wantOutcome: shedengine.Done, wantNoRecord: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newPRReviewFixture(t, tt.mode, tt.modeErr, tt.origin, tt.record, tt.scripts, tt.pushErr)
			fx.dirty = tt.dirty
			fx.commits.err = tt.commitErr
			fx.deps.PullRequest.TaskHasCommits = func() (bool, error) { return !tt.taskEmpty, tt.taskErr }
			if tt.verdict != "" {
				fx.deps.DriftVerdict = func() (string, error) { return tt.verdict, nil }
			}
			fx.deps.Tented = func() bool { return tt.tented }

			outcome, pointer, err := NewPRReview("PR-Review", fx.deps).Call(context.Background())

			if (err != nil) != tt.wantErr {
				t.Fatalf("Call() error = %v; want error %v", err, tt.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), tt.wantErrText) {
				t.Errorf("Call() error = %q; want it to hold %q", err, tt.wantErrText)
			}
			if err == nil {
				if outcome != tt.wantOutcome || pointer.Halt != tt.wantHalt {
					t.Errorf("Call() = %q, halt %v; want %q, halt %v (reason %q)", outcome, pointer.Halt, tt.wantOutcome, tt.wantHalt, pointer.Reason)
				}
				if tt.wantHaltKind != "" && pointer.HaltKind != string(tt.wantHaltKind) {
					t.Errorf("Call() halt kind = %q; want %q", pointer.HaltKind, tt.wantHaltKind)
				}
				for _, want := range tt.wantReason {
					if !strings.Contains(pointer.Reason, want) {
						t.Errorf("Call() reason %q lacks %q", pointer.Reason, want)
					}
				}
				for _, unwanted := range tt.wantNotInReason {
					if strings.Contains(pointer.Reason, unwanted) {
						t.Errorf("Call() reason %q holds %q", pointer.Reason, unwanted)
					}
				}
			}
			if diff := cmp.Diff(tt.wantCalls, fx.api.calls); diff != "" {
				t.Errorf("GitHub calls mismatch (-want +got):\n%s", diff)
			}
			if fx.pushes != tt.wantPushes {
				t.Errorf("Call() pushed %d times; want %d", fx.pushes, tt.wantPushes)
			}
			if fx.commits.calls != tt.wantCommits {
				t.Errorf("Call() committed the record %d times; want %d", fx.commits.calls, tt.wantCommits)
			}
			got, found, rerr := pullrequest.ReadRecord(fx.deps.PullRequest.RecordPath, fx.deps.PullRequest.RecordLockPath)
			if rerr != nil {
				t.Fatalf("ReadRecord() error = %v", rerr)
			}
			if tt.wantRecord == nil {
				if tt.wantNoRecord && found {
					t.Errorf("Call() left the record %+v; want none", got)
				}
				return
			}
			if !found {
				t.Fatalf("Call() left no record; want %+v", *tt.wantRecord)
			}
			if diff := cmp.Diff(*tt.wantRecord, got, recordComparison(*tt.wantRecord)...); diff != "" {
				t.Errorf("record mismatch (-want +got):\n%s", diff)
			}
		})
	}

	t.Run("NilSeamIsAnErrorNamingIt", func(t *testing.T) {
		t.Parallel()
		unsetters := map[string]func(d *Deps){
			"PullRequest.RecordPath":      func(d *Deps) { d.PullRequest.RecordPath = "" },
			"PullRequest.RecordLockPath":  func(d *Deps) { d.PullRequest.RecordLockPath = "" },
			"PullRequest.Mode":            func(d *Deps) { d.PullRequest.Mode = nil },
			"PullRequest.Origin":          func(d *Deps) { d.PullRequest.Origin = nil },
			"PullRequest.API":             func(d *Deps) { d.PullRequest.API = nil },
			"PullRequest.PushTask":        func(d *Deps) { d.PullRequest.PushTask = nil },
			"PullRequest.CommitsMissing":  func(d *Deps) { d.PullRequest.CommitsMissing = nil },
			"PullRequest.TaskHasCommits":  func(d *Deps) { d.PullRequest.TaskHasCommits = nil },
			"PullRequest.DirtyPaths":      func(d *Deps) { d.PullRequest.DirtyPaths = nil },
			"PullRequest.MailAgent":       func(d *Deps) { d.PullRequest.MailAgent = nil },
			"PullRequest.Sessions":        func(d *Deps) { d.PullRequest.Sessions = nil },
			"PullRequest.SessionLive":     func(d *Deps) { d.PullRequest.SessionLive = nil },
			"PullRequest.RegisterSession": func(d *Deps) { d.PullRequest.RegisterSession = nil },
			"PullRequest.PauseCovered":    func(d *Deps) { d.PullRequest.PauseCovered = nil },
			"PullRequest.Now":             func(d *Deps) { d.PullRequest.Now = nil },
			"PullRequest.Sleep":           func(d *Deps) { d.PullRequest.Sleep = nil },
			"PullRequest.RecordChanges":   func(d *Deps) { d.PullRequest.RecordChanges = nil },
			"PullRequest.CommitRecord":    func(d *Deps) { d.PullRequest.CommitRecord = nil },
			"TaskHead":                    func(d *Deps) { d.TaskHead = nil },
		}
		for field, unset := range unsetters {
			fx := newPRReviewFixture(t, "review", nil, githubOrigin, nil, nil, nil)
			unset(&fx.deps)

			_, _, err := NewPRReview("PR-Review", fx.deps).Call(context.Background())

			if err == nil || !strings.Contains(err.Error(), "Deps."+field) {
				t.Errorf("Call() with %s unset = %v; want an error naming Deps.%s", field, err, field)
			}
		}
	})

	t.Run("OptionalSeamsLeftUnsetRunTheRow", func(t *testing.T) {
		t.Parallel()
		for _, name := range []string{"BeamRecord", "DropBeamRecord"} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				fx := newPRReviewFixture(t, "review", nil, githubOrigin, nil, map[string][]scriptedCall{"Create": {created}, "Status": {mergedAtHead}}, nil)
				reflect.ValueOf(&fx.deps.PullRequest).Elem().FieldByName(name).SetZero()

				if _, _, err := NewPRReview("PR-Review", fx.deps).Call(context.Background()); err != nil {
					t.Errorf("Call() with %s unset error = %v; want none", name, err)
				}
			})
		}
	})

	t.Run("CreditOffOpensThePullRequestWithTheDescriptionBodyAlone", func(t *testing.T) {
		t.Parallel()
		fx := newPRReviewFixture(t, "review", nil, githubOrigin, nil, map[string][]scriptedCall{"Create": {created}, "Status": {mergedAtHead}}, nil)
		fx.deps.Config.Credit = false

		if _, _, err := NewPRReview("PR-Review", fx.deps).Call(context.Background()); err != nil {
			t.Fatalf("Call() error = %v", err)
		}

		want := []string{"FindOpen task main", "Create task main|Change title|Change body", "Status 7"}
		if diff := cmp.Diff(want, fx.api.calls); diff != "" {
			t.Errorf("GitHub calls mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("RegressionCheckFollowsTheDescriptionBodyBeforeTheCredit", func(t *testing.T) {
		t.Parallel()
		fx := newPRReviewFixture(t, "review", nil, githubOrigin, nil, map[string][]scriptedCall{"Create": {created}, "Status": {mergedAtHead}}, nil)
		fx.deps.DriftVerdict = func() (string, error) { return testVerdict, nil }

		if _, _, err := NewPRReview("PR-Review", fx.deps).Call(context.Background()); err != nil {
			t.Fatalf("Call() error = %v", err)
		}

		want := []string{"FindOpen task main", "Create task main|Change title|Change body\n\n" + testVerdict + "\n\nCreated using\n - LoomYard\n - Claude <c@x>", "Status 7"}
		if diff := cmp.Diff(want, fx.api.calls); diff != "" {
			t.Errorf("GitHub calls mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("FailingCreditOrRegressionReadIsAnErrorWithNoPullRequestCall", func(t *testing.T) {
		t.Parallel()
		readErr := errors.New("unreadable")
		breaks := map[string]func(d *Deps){
			"EnginesRun":   func(d *Deps) { d.EnginesRun = func() ([]string, error) { return nil, readErr } },
			"DriftVerdict": func(d *Deps) { d.DriftVerdict = func() (string, error) { return "", readErr } },
		}
		for seam, breakSeam := range breaks {
			fx := newPRReviewFixture(t, "review", nil, githubOrigin, nil, nil, nil)
			breakSeam(&fx.deps)

			_, _, err := NewPRReview("PR-Review", fx.deps).Call(context.Background())

			if !errors.Is(err, readErr) {
				t.Errorf("Call() with %s failing: error = %v; want one wrapping %v", seam, err, readErr)
			}
			if len(fx.api.calls) != 0 {
				t.Errorf("Call() with %s failing made GitHub calls %v; want none", seam, fx.api.calls)
			}
		}
	})

	t.Run("ContextCancelledBeforeTheParentRuleReadIsAnErrorWrappingTheCancel", func(t *testing.T) {
		t.Parallel()
		fx := newPRReviewFixture(t, "off", nil, githubOrigin, nil, map[string][]scriptedCall{"RequiresPullRequest": {{err: errors.New("rules unreadable")}}}, nil)
		ctx, cancel := context.WithCancel(context.Background())
		fx.deps.PullRequest.Origin = func() (Origin, error) {
			cancel()
			return githubOrigin, nil
		}

		outcome, _, err := NewPRReview("PR-Review", fx.deps).Call(ctx)

		if !errors.Is(err, context.Canceled) || outcome != "" {
			t.Errorf("Call() = %q, %v; want an empty outcome and an error wrapping context.Canceled", outcome, err)
		}
		if diff := cmp.Diff([]string{"RequiresPullRequest main"}, fx.api.calls); diff != "" {
			t.Errorf("GitHub calls mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("CancelledContextIsAnError", func(t *testing.T) {
		t.Parallel()
		fx := newPRReviewFixture(t, "review", nil, githubOrigin, nil, nil, nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		outcome, _, err := NewPRReview("PR-Review", fx.deps).Call(ctx)

		if !errors.Is(err, context.Canceled) || outcome != "" {
			t.Errorf("Call() = %q, %v; want an empty outcome and an error wrapping context.Canceled", outcome, err)
		}
	})
}

// emptyBranchReason is the resolver's reason for an on landing whose task branch holds no commit beyond its parent.
const emptyBranchReason = "no pull request: beam.pull_request for this landing is review, but the task branch has no commits beyond its parent, so the landing is empty"

// githubErrorResponse is the error go-github returns for a response GitHub answered with status and message.
func githubErrorResponse(status int, message string) *github.ErrorResponse {
	return &github.ErrorResponse{Response: &http.Response{StatusCode: status}, Message: message}
}

// prReviewFixture is the Deps a PR-Review test runs under, with the fake API, the push count and the dirty paths it reads back.
type prReviewFixture struct {
	deps   Deps
	api    *fakePullRequestAPI
	pushes int
	// commits counts the calls of the CommitRecord seam and holds the error it fails with.
	commits *commitRecorder
	// dirty is what the task worktree's uncommitted-paths seam reports.
	dirty []string
}

// prReviewFixtureNow is the instant every fake clock of the PR-Review tests starts at.
var prReviewFixtureNow = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

// wantPRBody is the pull request body prReviewTestDeps yields.
// It is the description's trimmed body, a blank line, and the credit block of the one engine that ran.
const wantPRBody = "Change body\n\nCreated using\n - LoomYard\n - Claude <c@x>"

// wantPRBodyWithVerdict is the pull request body prReviewTestDeps yields with testVerdict in it.
// testVerdict sits between the description's body and the credit block.
const wantPRBodyWithVerdict = "Change body\n\n" + testVerdict + "\n\nCreated using\n - LoomYard\n - Claude <c@x>"

// testVerdict is a regression check section a test tells through Deps.DriftVerdict or DescribeInputs.DriftVerdict.
const testVerdict = "## Regression check\n\n- Scope: full.\n- Compare: passed at `abc`.\n- Accepted drift: none."

// prReviewTestDeps builds a Deps over a temp record path.
// Its change description is titled "Change title", and its body is "\nChange body\n".
// The credit is on, and claude is the one engine that ran.
// Every PullRequest seam is filled.
// The sessions run in a fresh session world.
// The PR-Review model-spec is claude:fixture-model.
// A mail to the session fails the test: the mail goes through creel, which this package cannot reach.
// The origin is a GitHub one, beam.pull_request is review, the task head is "head-new", and the worktree is clean.
// No pause covers the run, and the clock moves only when the wait sleeps.
// A test replaces the seams it scripts.
func prReviewTestDeps(t *testing.T, api *fakePullRequestAPI) Deps {
	t.Helper()
	dir := t.TempDir()
	description := filepath.Join(dir, "summary.md")
	if err := os.WriteFile(description, []byte("# Change title\n\nChange body\n"), 0o644); err != nil {
		t.Fatalf("write description: %v", err)
	}
	now := prReviewFixtureNow
	deps := Deps{
		Slug:            "the-slug",
		WorktreeRoot:    "/wt/task",
		TaskBranch:      "task",
		ParentBranch:    "main",
		DescriptionPath: description,
		StencilsDir:     stencilkit.Seed(t),
		ParentName:      "parent-session",
		Config: Config{
			PRReviewer:     "claude:fixture-model",
			Credit:         true,
			CreditHeading:  "Created using",
			CreditLoomYard: "LoomYard",
			CreditEngines:  map[string]string{"claude": "Claude <c@x>"},
		},
		EnginesRun: func() ([]string, error) { return []string{"claude"}, nil },
		TaskHead:   func() (string, error) { return "head-new", nil },
		GateTiers:  func(string) ([]int, error) { return []int{0, 1}, nil },
		Lock:       ParentLockDeps{Store: &parentlock.Store{Dir: filepath.Join(dir, "parent-lock")}},
		PullRequest: PullRequestDeps{
			RecordPath:     filepath.Join(dir, "pull-request.json"),
			RecordLockPath: filepath.Join(dir, "pull-request.lock"),
			Mode:           func() (string, error) { return "review", nil },
			Origin:         func() (Origin, error) { return Origin{URL: "https://github.com/acme/widgets.git", Upstream: true}, nil },
			API:            func(string) (pullrequest.API, error) { return api, nil },
			PushTask:       func() error { return nil },
			CommitsMissing: func(string, string) ([]string, error) { return nil, nil },
			TaskHasCommits: func() (bool, error) { return true, nil },
			DirtyPaths:     func() ([]string, error) { return nil, nil },
			MailAgent: func(strand, line string) error {
				t.Errorf("MailAgent(%q, %q) called; want no mail from a test of this package", strand, line)
				return errors.New("landingshed test: no creel to mail through")
			},
			PauseCovered: func() (bool, error) { return false, nil },
			Now:          func() time.Time { return now },
			Sleep: func(_ context.Context, d time.Duration) error {
				now = now.Add(d)
				return nil
			},
			RecordChanges: func() (<-chan struct{}, func()) { return nil, func() {} },
			CommitRecord:  func() error { return nil },
		},
	}
	newPRSessionWorld(t, recordingStartStop).fill(&deps)
	return deps
}

// newPRReviewFixture builds a prReviewTestDeps Deps with the given mode, mode error, origin and push result.
// record, when set, is written before the row runs; the task head reads "head-new".
func newPRReviewFixture(t *testing.T, mode string, modeErr error, origin Origin, record *pullrequest.Record, scripts map[string][]scriptedCall, pushErr error) *prReviewFixture {
	t.Helper()
	fx := &prReviewFixture{api: &fakePullRequestAPI{scripts: scripts}, commits: &commitRecorder{}}
	fx.deps = prReviewTestDeps(t, fx.api)
	pr := &fx.deps.PullRequest
	pr.CommitRecord = fx.commits.commit
	pr.Mode = func() (string, error) { return mode, modeErr }
	pr.Origin = func() (Origin, error) { return origin, nil }
	pr.DirtyPaths = func() ([]string, error) { return fx.dirty, nil }
	pr.PushTask = func() error {
		fx.pushes++
		return pushErr
	}
	if record != nil {
		if err := pullrequest.WriteRecord(pr.RecordPath, pr.RecordLockPath, *record); err != nil {
			t.Fatalf("write record: %v", err)
		}
	}
	return fx
}
