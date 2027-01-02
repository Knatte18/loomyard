// dobbycreel.go fills the dobby's creel seams that read or ask the agents of its runs:
// their open questions, and the dobby's own nudge and the reading of what came of it.
// It also fills the seam that reads whether the dobby's orch answers its mail,
// and the ones that post to the hub's Slack program and read the posts other senders left there.
// It fills the seam that keeps the hub's message daemon up too.

package beamcli

import (
	"context"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

// dobbyMailDaemon returns a check that the hub's message daemon answers, which starts it when none does.
// It signs with the program name of the dobby of worktree, whose beam slug is slug.
func dobbyMailDaemon(worktree *lymcwd.Location, slug string) func() error {
	return func() error {
		client, err := creelcli.NewScopedProgramClient(worktree, slug, dobbyProgram)
		if err != nil {
			return err
		}
		return client.EnsureService()
	}
}

// slackProgramPost returns a post of one line to the hub's Slack program, `<shortname>:SLACK`.
// The post goes under the program name of the dobby of worktree, whose beam slug is slug.
// The line is for the channel of that dobby's orch.
func slackProgramPost(prime, worktree *lymcwd.Location, slug string) func(context.Context, string) error {
	return func(_ context.Context, line string) error {
		relay, err := slackProgramName(prime)
		if err != nil {
			return err
		}
		client, err := creelcli.NewScopedProgramClient(worktree, slug, dobbyProgram)
		if err != nil {
			return err
		}
		_, err = client.Post(relay, line)
		return err
	}
}

// slackProgramPosts returns the read of the posts to the hub's Slack program stored at or after a time.
// It signs with the program name of the dobby of worktree, whose beam slug is slug.
// It leaves out every dobby's posts, which each dobby records itself.
func slackProgramPosts(prime, worktree *lymcwd.Location, slug string) func(time.Time) ([]dobbyengine.RelayPost, error) {
	return func(since time.Time) ([]dobbyengine.RelayPost, error) {
		relay, err := slackProgramName(prime)
		if err != nil {
			return nil, err
		}
		client, err := creelcli.NewScopedProgramClient(worktree, slug, dobbyProgram)
		if err != nil {
			return nil, err
		}
		entries, err := client.Log(creelengine.LogFilter{To: relay, Since: since})
		if err != nil {
			return nil, err
		}
		var posts []dobbyengine.RelayPost
		for _, entry := range entries {
			if _, program, err := agentname.ParseProgram(entry.From); !entry.RecordsPost() || (err == nil && program == dobbyProgram) {
				continue
			}
			posts = append(posts, dobbyengine.RelayPost{Subject: entry.Subject, At: entry.At})
		}
		return posts, nil
	}
}

// slackProgramName returns the creel name of the Slack program of the hub whose prime is prime, `<shortname>:SLACK`.
func slackProgramName(prime *lymcwd.Location) (string, error) {
	geometry, err := hubgeom.SlackGeometry(prime.HubPath)
	if err != nil {
		return "", err
	}
	return agentname.FormatProgram(geometry.Shortname, slackengine.SlackProgram)
}

// dobbyQuestions returns the read of the open questions the agents of a run asked.
// It signs with the program name of the dobby of worktree, whose beam slug is slug.
func dobbyQuestions(worktree *lymcwd.Location, slug string) func(context.Context, string) ([]dobbyengine.QuestionReading, error) {
	return func(_ context.Context, run string) ([]dobbyengine.QuestionReading, error) {
		client, err := creelcli.NewScopedProgramClient(worktree, slug, dobbyProgram)
		if err != nil {
			return nil, err
		}
		open, err := client.OpenQuestions()
		if err != nil {
			return nil, err
		}
		return agentQuestions(open, run), nil
	}
}

// dobbyOrchReading returns the read of how the orch stands that takes the mail of the dobby of worktree.
// It signs with the program name of that dobby, whose beam slug is slug.
func dobbyOrchReading(worktree *lymcwd.Location, slug string) func(context.Context) (dobbyengine.OrchReading, error) {
	return func(context.Context) (dobbyengine.OrchReading, error) {
		destination, err := orchroute.Destination(worktree, orchcli.OrchLive)
		if err != nil {
			return dobbyengine.OrchReading{}, err
		}
		home, err := orchroute.WorktreeOrPrime(worktree, destination.Worktree)
		if err != nil {
			return dobbyengine.OrchReading{}, err
		}
		reading := dobbyengine.OrchReading{Worktree: home.WorktreeName}
		if reading.Live, err = orchcli.OrchLive(home); err != nil || !reading.Live {
			return reading, err
		}
		// A turn that cannot be read counts as one in progress, so an orch at work is not taken for an idle one.
		if reading.TurnRunning, err = orchcli.OrchTurnRunning(home); err != nil {
			reading.TurnRunning = true
			logger.Debug("beamcli: whether the orch is in a turn is unreadable", "worktree", home.WorktreeName, "error", err)
		}
		strand, recorded, err := orchroute.StrandOf(home)
		if err != nil || !recorded {
			return reading, err
		}
		client, err := creelcli.NewScopedProgramClient(worktree, slug, dobbyProgram)
		if err != nil {
			return reading, err
		}
		reading.UnreadSince, err = client.UnreadSince(strand)
		return reading, err
	}
}

// dobbyNudge returns the send of the nudge of the dobby of worktree, whose beam slug is slug, to an agent of a run.
// The nudge is a question tagged with the run.
func dobbyNudge(worktree *lymcwd.Location, slug string) func(context.Context, string, string, string) (int64, error) {
	return func(_ context.Context, run, agent, text string) (int64, error) {
		client, err := creelcli.NewScopedProgramClient(worktree, slug, dobbyProgram)
		if err != nil {
			return 0, err
		}
		return client.Ask(agent, text, creelengine.PostTags{Run: run})
	}
}

// dobbyNudgeReply returns the read of what came of a nudge the dobby of worktree, whose beam slug is slug, sent.
// A reply reads as replied with its text;
// a nudge recorded unanswered or returned reads as unanswered.
func dobbyNudgeReply(worktree *lymcwd.Location, slug string) func(context.Context, int64) (dobbyengine.NudgeReading, error) {
	return func(_ context.Context, id int64) (dobbyengine.NudgeReading, error) {
		client, err := creelcli.NewScopedProgramClient(worktree, slug, dobbyProgram)
		if err != nil {
			return dobbyengine.NudgeReading{}, err
		}
		outcome, message, err := client.ReplyOutcome(id)
		if err != nil {
			return dobbyengine.NudgeReading{}, err
		}
		switch outcome {
		case creelengine.OutcomeReply:
			reading := dobbyengine.NudgeReading{Replied: true}
			if message != nil {
				reading.Reply = message.Body
			}
			return reading, nil
		case creelengine.OutcomeUnanswered, creelengine.OutcomeReturned:
			return dobbyengine.NudgeReading{Unanswered: true}, nil
		}
		return dobbyengine.NudgeReading{}, nil
	}
}

// agentQuestions returns the questions of open that an agent of the run slug asked.
// An orch strand's question is its own and no agent's.
func agentQuestions(open []creelengine.OpenQuestion, slug string) []dobbyengine.QuestionReading {
	var asked []dobbyengine.QuestionReading
	for _, question := range open {
		if agentname.TaskSlug(question.From) == slug && !creelengine.IsOrchStrand(question.From) {
			asked = append(asked, dobbyengine.QuestionReading{ID: question.ID, From: question.From, Asked: question.Posted})
		}
	}
	return asked
}
