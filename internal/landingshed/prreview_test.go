// prreview_test.go covers the PR-Review row against a fake pull-request API and a temp record.
// It pins the mode decision, the push, finding or opening the pull request, and the record it keeps.
// It also pins the failures it halts or returns on.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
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
// It answers each method but RequiredChecks from a list of scripted results, one per call, and the last result repeats.
// A method with no script answers the zero result, though Status still returns the title and body the fake holds.
type fakePullRequestAPI struct {
	mu      sync.Mutex
	calls   []string
	scripts map[string][]scriptedCall
	used    map[string]int
	// onCall, when set, is told each method's name as it is called.
	onCall func(method string)
	// title and body are the text the pull request holds on this fake's GitHub.
	// A successful Create or Edit sets them,
	// and a test may preset them.
	title string
	body  string
}

var _ pullrequest.API = (*fakePullRequestAPI)(nil)

// next records a call of method with the arguments in record, and returns the scripted result that answers it.
func (f *fakePullRequestAPI) next(method, record string) scriptedCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, method+" "+record)
	if f.onCall != nil {
		f.onCall(method)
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

// Create answers the scripted ref, and a successful call sets the title and body the fake holds.
func (f *fakePullRequestAPI) Create(_ context.Context, head, base string, text pullrequest.Text) (pullrequest.Ref, error) {
	s := f.next("Create", fmt.Sprintf("%s %s|%s|%s", head, base, text.Title(), text.Body()))
	if s.err == nil {
		f.hold(text.Title(), text.Body())
	}
	return s.ref, s.err
}

// Edit answers the scripted error, and a successful call sets the title and body the fake holds.
func (f *fakePullRequestAPI) Edit(_ context.Context, number int, text pullrequest.Text) error {
	s := f.next("Edit", fmt.Sprintf("%d|%s|%s", number, text.Title(), text.Body()))
	if s.err == nil {
		f.hold(text.Title(), text.Body())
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

func (f *fakePullRequestAPI) Merge(_ context.Context, number int, expectedHead string, squash bool, text pullrequest.Text) (string, error) {
	s := f.next("Merge", fmt.Sprintf("%d|%s|%v|%s|%s", number, expectedHead, squash, text.Title(), text.Body()))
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
		// description replaces the body of the change description, and an empty one keeps the fixture's.
		description string

		wantOutcome shedengine.Outcome
		wantHalt    bool
		wantReason  []string
		wantErr     bool
		wantCalls   []string
		wantPushes  int
		wantRecord  *pullrequest.Record
		// wantNoRecord asserts the record's file is gone;
		// a case with neither it nor wantRecord leaves the record unchecked.
		wantNoRecord bool
		// commitErr is what the CommitRecord seam fails with.
		commitErr error
		// wantCommits is how many times the row commits the record.
		wantCommits int
	}{
		{
			name: "OffWithAParentRuleRequiringAPullRequestOpensOne", mode: "off", origin: githubOrigin, wantCommits: 2,
			scripts:     map[string][]scriptedCall{"RequiresPullRequest": {{found: true}}, "Create": {created}, "Status": {mergedAtHead}},
			wantOutcome: shedengine.Done, wantPushes: 1,
			wantCalls:  []string{"RequiresPullRequest main", "FindOpen task main", wantCreateCall, "Status 7"},
			wantRecord: &pullrequest.Record{Number: 7, URL: recordedURLSeen, Base: "main", Head: "task", GatedHead: taskHead},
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
			name: "NoClosesTheRecordedOpenPullRequestAndRemovesTheRecord", mode: "review", origin: localOrigin, wantCommits: 1,
			record:      &pullrequest.Record{Number: 7},
			scripts:     map[string][]scriptedCall{"Status": {open}},
			wantOutcome: shedengine.Done, wantNoRecord: true,
			wantCalls: []string{"Status 7", "Close 7 lym closed this pull request: " + localNoReason},
		},
		{
			name: "AFailedModeLookupHaltsNamingTheErrorAndTheFix", modeErr: errors.New("bad yaml"), origin: githubOrigin,
			wantOutcome: shedengine.Stuck, wantHalt: true,
			wantReason: []string{"beam.pull_request for this landing could not be read", "bad yaml", "lym config beam --set pull_request=", "in the prime's worktree", "run_settings", "lym loom resume"},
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
			name: "ADescriptionWithATokenHaltsAndLeavesTheOpenPullRequestAsItIs", mode: "review", origin: githubOrigin,
			record:      &pullrequest.Record{Number: 7, URL: recordedURLSeen, GatedHead: recordedGated},
			dirty:       []string{"wip.go"},
			scripts:     map[string][]scriptedCall{"Status": {open, {status: pullrequest.Status{State: pullrequest.StateMerged, HeadSHA: recordedGated}}}},
			description: "The command printed " + madeUpToken,
			wantOutcome: shedengine.Stuck, wantHalt: true,
			wantReason: []string{"GitHub token", "line 1 of the body", "lym loom resume"},
			wantRecord: &pullrequest.Record{Number: 7, URL: recordedURLSeen, GatedHead: recordedGated},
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
			name: "AFailingCommitOfTheNewRecordIsAnErrorNamingIt", mode: "review", origin: githubOrigin,
			scripts:   map[string][]scriptedCall{"Create": {created}},
			commitErr: errors.New("push stopped"),
			wantErr:   true, wantPushes: 1, wantCommits: 1,
			wantCalls: []string{"FindOpen task main", wantCreateCall},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newPRReviewFixture(t, tt.mode, tt.modeErr, tt.origin, tt.record, tt.scripts, tt.pushErr)
			fx.dirty = tt.dirty
			fx.commits.err = tt.commitErr
			if tt.description != "" {
				writeSummary(t, fx.deps.DescriptionPath, "Change title", tt.description)
			}

			outcome, pointer, err := NewPRReview("PR-Review", fx.deps).Call(context.Background())

			if (err != nil) != tt.wantErr {
				t.Fatalf("Call() error = %v; want error %v", err, tt.wantErr)
			}
			if err == nil {
				if outcome != tt.wantOutcome || pointer.Halt != tt.wantHalt {
					t.Errorf("Call() = %q, halt %v; want %q, halt %v (reason %q)", outcome, pointer.Halt, tt.wantOutcome, tt.wantHalt, pointer.Reason)
				}
				for _, want := range tt.wantReason {
					if !strings.Contains(pointer.Reason, want) {
						t.Errorf("Call() reason %q lacks %q", pointer.Reason, want)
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
}

// githubErrorResponse returns the error for a response GitHub answered with status and message.
func githubErrorResponse(status int, message string) *github.ErrorResponse {
	return &github.ErrorResponse{Response: &http.Response{StatusCode: status}, Message: message}
}

// prReviewFixture is the Deps a PR-Review test runs under,
// with the fake API, the push count and the dirty paths it reads back.
type prReviewFixture struct {
	deps   Deps
	api    *fakePullRequestAPI
	pushes int
	// commits counts the calls of the CommitRecord seam and holds the error it fails with.
	commits *commitRecorder
	// dirty is what the task worktree's uncommitted-paths seam reports.
	dirty []string
}

// madeUpToken has the shape of a GitHub token and opens nothing.
const madeUpToken = "ghp_" + "aB3dE5fG7hJ9kL1mN2pQ4rS6tU8vW0xY1zA2"

// prReviewFixtureNow is the instant every fake clock of the PR-Review tests starts at.
var prReviewFixtureNow = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

// wantPRBody is the pull request body expected under the default test Deps.
// It is the description's trimmed body, a blank line, and the credit block of the one engine that ran.
const wantPRBody = "Change body\n\nCreated using\n - LoomYard\n - Claude <c@x>"

// prReviewTestDeps builds a Deps over a temp record path.
// Its change description is titled "Change title", and its body is "\nChange body\n".
// The credit is on, and claude is the one engine that ran.
// Every PullRequest seam is filled.
// The sessions run in a fresh session world.
// The PR-Review model-spec is claude:fixture-model.
// A mail to the session fails the test, since this package cannot deliver one.
// The origin is a GitHub one, beam.pull_request is review, the task head is "head-new", and the worktree is clean.
// No pause covers the run, and the clock moves only when the wait sleeps.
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
		ReadParentTips: func(bool) (fabriclayout.ParentTips, error) {
			return fabriclayout.ParentTips{}, nil
		},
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
	newPRSessionWorld(t).fill(&deps)
	return deps
}

// newPRReviewFixture builds a fixture whose test Deps have the given mode, mode error, origin and push result.
// record, when set, is written before the row runs;
// the task head reads "head-new".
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
