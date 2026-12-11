// pullrequest.go closes a torn-down pair's open pull request,
// so a run that never landed leaves nothing on GitHub that looks like pending work.

package pairteardown

import (
	"context"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// closePullRequestTimeout bounds the GitHub calls of one pair's pull request close,
// so a teardown never hangs on the network.
const closePullRequestTimeout = 30 * time.Second

// tornDownPullRequestComment is the comment a pull request is closed with when its pair is torn down before it landed.
const tornDownPullRequestComment = "lym closed this pull request: the run's pair was torn down before it landed"

// closePairPullRequest closes the open pull request the pair's run recorded, if any.
// A gone task worktree has no record to read, so only a warning is logged.
// Every failure is logged as a warning naming the slug, and none stops the teardown.
func (t *Teardown) closePairPullRequest(slug string) {
	gone, err := t.gone(slug)
	if err != nil {
		logger.Warn("pairteardown: could not tell whether the task worktree is gone, so its pull request is left alone", "slug", slug, "cause", err)
		return
	}
	openClient := func(originURL string) (pullrequest.API, error) {
		client, err := pullrequest.Open(originURL)
		if err != nil {
			return nil, err
		}
		return client, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), closePullRequestTimeout)
	defer cancel()
	if gone {
		// An unreadable config or pair leaves the branch unnamed; the warning still goes out.
		taskBranch := ""
		cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(t.prime))
		if err != nil {
			logger.Warn("pairteardown: could not read the fabric config to name the task branch", "slug", slug, "cause", err)
		} else if taskBranch, err = fabricengine.NewTopology(cfg).PairTaskBranchOrOrigin(t.prime, slug); err != nil {
			logger.Warn("pairteardown: could not read the pair to name the task branch", "slug", slug, "cause", err)
		}
		closeOpenPullRequest(ctx, slug, taskBranch, true, pullrequest.Record{}, false, false, openClient, "")
		return
	}

	task, err := t.taskLocation(slug)
	if err != nil {
		logger.Warn("pairteardown: could not resolve the task worktree, so its pull request is left alone", "slug", slug, "cause", err)
		return
	}
	rec, found, err := pullrequest.ReadRecord(shedrun.PullRequestRecord(task, shedrun.SelfRunID), shedrun.PullRequestRecordLock(task, shedrun.SelfRunID))
	if err != nil {
		logger.Warn("pairteardown: could not read the pull request record, so its pull request is left alone", "slug", slug, "cause", err)
		return
	}
	if !found {
		return
	}
	fabric, err := fabricengine.Open(task)
	if err != nil {
		logger.Warn("pairteardown: could not open the pair, so its pull request is left alone", "slug", slug, "url", rec.URL, "cause", err)
		return
	}
	originURL, err := fabric.OriginURL()
	if err != nil {
		logger.Warn("pairteardown: could not read the pair's origin URL, so its pull request is left alone", "slug", slug, "url", rec.URL, "cause", err)
		return
	}
	closeOpenPullRequest(ctx, slug, "", false, rec, true, tenting.Inside(), openClient, originURL)
}

// closeOpenPullRequest closes the pull request rec records when GitHub reports it open.
// It leaves one comment saying the pair was torn down before it landed.
// A merged or closed pull request is left as it is, so a landed run keeps its merged pull request.
// A tented caller closes nothing, since no process inside a tent may write on GitHub:
// an open pull request stays open, and a warning names the operator's close from a host shell.
// A gone task worktree has no record to read, so it logs a warning naming slug and taskBranch and calls nothing;
// no record calls nothing.
// Any failure of the client, the status read or the close is logged as a warning naming the pull request's URL.
// The function returns and the teardown continues.
func closeOpenPullRequest(ctx context.Context, slug, taskBranch string, gone bool, rec pullrequest.Record, found, tented bool, api func(originURL string) (pullrequest.API, error), originURL string) {
	if gone {
		logger.Warn("pairteardown: the task worktree is gone, so a pull request from its task branch, if the run opened one, may stay open", "slug", slug, "branch", taskBranch)
		return
	}
	if !found {
		return
	}
	client, err := api(originURL)
	if err != nil {
		logger.Warn("pairteardown: could not open the GitHub client, so the run's pull request stays open", "slug", slug, "url", rec.URL, "cause", err)
		return
	}
	status, err := client.Status(ctx, rec.Number)
	if err != nil {
		logger.Warn("pairteardown: could not read the run's pull request, so it stays open", "slug", slug, "url", rec.URL, "cause", err)
		return
	}
	if status.State != pullrequest.StateOpen {
		return
	}
	if tented {
		logger.Warn("pairteardown: closing the run's pull request is a GitHub write, which no process inside a tent may do, so it stays open; way forward: the operator closes it from a host shell with gh pr close and its URL", "slug", slug, "url", rec.URL)
		return
	}
	if err := client.Close(ctx, rec.Number, tornDownPullRequestComment); err != nil {
		logger.Warn("pairteardown: could not close the run's pull request", "slug", slug, "url", rec.URL, "cause", err)
		return
	}
	logger.Info("pairteardown: closed the run's pull request", "slug", slug, "url", rec.URL)
}
