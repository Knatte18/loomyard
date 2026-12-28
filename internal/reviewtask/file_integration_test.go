// file_integration_test.go drives File on a real hub whose origin holds a colleague's branches.
// GitHub is faked.

package reviewtask_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/reviewtask"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFile(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	clone := t.TempDir()
	gitkit.MustRun(t, clone, "git", "clone", "--quiet", h.CodeBare, ".")
	for _, branch := range []string{"hanf/login", "feature/no-pull-request", "held"} {
		gitkit.MustRun(t, clone, "git", "push", "--quiet", "origin", "HEAD:refs/heads/"+branch)
	}
	gitkit.Git(t, h.PrimeWorktree(), "branch", "held")

	board, err := boardengine.OpenHub(h.Path)
	if err != nil {
		t.Fatalf("OpenHub() error = %v", err)
	}
	deps := reviewtask.HubDeps(h.Location, board)
	deps.Standing.Heads = func() (reviewtask.HeadReader, error) {
		return scriptedHeads{
			7: {State: reviewtask.StateOpen, Branch: "hanf/login", Title: "Add login", Description: "Adds the form.\n\n# Notes", URL: "https://github.com/owner/repo/pull/7"},
			8: {State: reviewtask.StateOpen, Branch: "main", FromFork: true, Repository: "someone/repo"},
			9: {State: reviewtask.StateClosed, Branch: "old/branch"},
		}, nil
	}

	for _, tt := range []struct {
		name string
		req  reviewtask.Request
		want boardengine.Task
		// wantBody are lines the task's body holds.
		wantBody []string
	}{
		{
			name:     "APullRequestUnderAProfileAndAModel",
			req:      reviewtask.Request{Target: "7", Profile: "light", Model: "opus[high]"},
			want:     boardengine.Task{Slug: "login", Title: "Review #7: Add login", OriginBranch: "hanf/login", ReviewPullRequest: 7, Profile: "light"},
			wantBody: []string{"## Pull request #7: Add login", "> Adds the form.", "> # Notes"},
		},
		{
			name:     "ABranchWithNoPullRequestUnderASlugOfItsOwn",
			req:      reviewtask.Request{Target: "feature/no-pull-request", Slug: "colleague"},
			want:     boardengine.Task{Slug: "colleague", Title: "Review feature/no-pull-request", OriginBranch: "feature/no-pull-request"},
			wantBody: []string{"Review the branch `feature/no-pull-request` with the operator: the diff from its merge base with the default branch to its tip."},
		},
	} {
		filed, err := reviewtask.File(t.Context(), tt.req, deps)
		if err != nil {
			t.Fatalf("%s: File() error = %v", tt.name, err)
		}
		task, found, err := board.GetTask(filed.Slug)
		if err != nil || !found {
			t.Fatalf("%s: GetTask(%s) = found %v, %v; want the filed task", tt.name, filed.Slug, found, err)
		}
		if task.Slug != tt.want.Slug || task.Title != tt.want.Title || task.OriginBranch != tt.want.OriginBranch || task.ReviewPullRequest != tt.want.ReviewPullRequest || task.Profile != tt.want.Profile {
			t.Errorf("%s: filed task = %+v; want %+v", tt.name, task, tt.want)
		}
		if task.Recipe != "sampler" || !boardengine.Queued(task) {
			t.Errorf("%s: recipe = %q, queued %v; want a released sampler task", tt.name, task.Recipe, boardengine.Queued(task))
		}
		for _, line := range tt.wantBody {
			if !strings.Contains(task.Body, line+"\n") {
				t.Errorf("%s: body = %q; want the line %q", tt.name, task.Body, line)
			}
		}
	}

	for _, tt := range []struct {
		name string
		req  reviewtask.Request
		want string
	}{
		{"AProfileTheHubLacks", reviewtask.Request{Target: "hanf/login", Profile: "careful"}, `unknown run profile "careful"`},
		{"ANameAfterRefsHeadsIsABranchEvenWhenAllDigits", reviewtask.Request{Target: "refs/heads/7"}, `origin holds no branch "7"`},
		{"ASlugTheBoardHolds", reviewtask.Request{Target: "7"}, "already holds an entry login"},
		{"AFork", reviewtask.Request{Target: "8"}, "comes from the fork someone/repo"},
		{"AClosedPullRequest", reviewtask.Request{Target: "9"}, "pass the branch name old/branch"},
		{"ABranchOriginLacks", reviewtask.Request{Target: "feature/absent"}, `origin holds no branch "feature/absent"`},
		{"ABranchTheHubHoldsLocally", reviewtask.Request{Target: "held"}, "already has a local branch held"},
		{"ASlugThatNamesNoEntry", reviewtask.Request{Target: "hanf/login", Slug: "a/b"}, "pass one with --slug"},
		{"AModelSpecThatDoesNotParse", reviewtask.Request{Target: "hanf/login", Model: "opus[[bad"}, "does not parse"},
	} {
		if _, err := reviewtask.File(t.Context(), tt.req, deps); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: File() error = %v; want one saying %q", tt.name, err, tt.want)
		}
	}
	tasks, err := boardengine.ReadTasks(h.BoardDir())
	if err != nil {
		t.Fatalf("ReadTasks() error = %v", err)
	}
	if reviews := len(tasks); reviews != 2 {
		t.Errorf("board entries after the refusals = %d; want the two filed reviews alone", reviews)
	}

	const takenSlug, takenTitle, takenBody = "taken", "Rework the login form", "The operator's own draft."
	overtaken := deps
	// Origin is asked after the board was read, so an entry filed there is filed beside the review.
	overtaken.Standing.OnOrigin = func(string) (bool, error) {
		_, err := board.UpsertTask(map[string]any{
			"slug": takenSlug, "title": takenTitle, "brief": "New form", "kind": boardengine.KindTask, "labels": []string{"enhancement"}, "body": takenBody,
		})
		return true, err
	}
	filed, err := reviewtask.File(t.Context(), reviewtask.Request{Target: "hanf/login", Slug: takenSlug}, overtaken)
	var stale *boardengine.StaleEntryError
	if !errors.As(err, &stale) || stale.Slug != takenSlug {
		t.Errorf("ASlugTakenWhileOriginIsAsked: File() = %+v, %v; want a refusal naming the entry %s", filed, err, takenSlug)
	}
	draft, found, err := board.GetTask(takenSlug)
	if err != nil || !found {
		t.Fatalf("ASlugTakenWhileOriginIsAsked: GetTask(%s) = found %v, %v; want the operator's entry", takenSlug, found, err)
	}
	if draft.Title != takenTitle || draft.Body != takenBody || boardengine.Queued(draft) {
		t.Errorf("ASlugTakenWhileOriginIsAsked: entry = title %q, body %q, queued %v; want %q, %q and still a draft",
			draft.Title, draft.Body, boardengine.Queued(draft), takenTitle, takenBody)
	}

	standing := reviewtask.HubStanding(h.Location)
	standing.Heads = func() (reviewtask.HeadReader, error) {
		return scriptedHeads{1: {State: reviewtask.StateOpen}, 2: {State: reviewtask.StateClosed}, 3: {State: reviewtask.StateMerged}}, nil
	}
	for _, tt := range []struct {
		name    string
		branch  string
		number  int
		want    bool
		wantErr bool
	}{
		{name: "OriginHoldsTheBranchOfAClosedPullRequest", branch: "hanf/login", number: 2, want: true},
		{name: "ABranchAloneGoneFromOrigin", branch: "feature/absent"},
		{name: "AGoneBranchWhosePullRequestIsOpen", branch: "feature/absent", number: 1, want: true},
		{name: "AGoneBranchWhosePullRequestClosed", branch: "feature/absent", number: 2},
		{name: "AGoneBranchWhosePullRequestMerged", branch: "feature/absent", number: 3},
		{name: "AnUnreadablePullRequestIsNoAnswer", branch: "feature/absent", number: 4, wantErr: true},
	} {
		got, err := standing.Stands(t.Context(), tt.branch, tt.number)
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("%s: Stands(%q, %d) = %v, %v; want %v, error %v", tt.name, tt.branch, tt.number, got, err, tt.want, tt.wantErr)
		}
	}

	unreadable := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	gitkit.Git(t, unreadable.PrimeWorktree(), "remote", "set-url", "origin", filepath.Join(t.TempDir(), "no-such-origin"))
	if got, err := reviewtask.HubStanding(unreadable.Location).Stands(t.Context(), "hanf/login", 0); got || err == nil {
		t.Errorf("AnUnreadableOriginIsNoAnswer: Stands() = %v, %v; want false and an error", got, err)
	}
}
