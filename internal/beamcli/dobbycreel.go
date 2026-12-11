// dobbycreel.go fills the dobby's creel seams that read or ask the agents of its runs:
// their open questions, and the dobby's own nudge and the reading of what came of it.
// It also fills the seams that post to the hub's Slack program and read the posts other senders left there.

package beamcli

import (
	"context"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

// slackProgramPost returns a post of one line to the hub's Slack program, `<shortname>:SLACK`.
// The post goes under the program name of the dobby of worktree, whose beam slug is slug.
// The relay routes the line to that dobby's orch's channel.
// The Slack geometry resolves at each post, so a hub it fails for loses the post and never its dobby.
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

// slackProgramPosts returns the read of the posts to the hub's Slack program stored at or after a time, from creel's log.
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

// dobbyNudge returns the send of the nudge of the dobby of worktree, whose beam slug is slug, to an agent of a run.
// The nudge is a question tagged with the run, so creel chases an agent that reads it and leaves it unanswered,
// and the run's teardown drops it unread.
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
// A reply reads as replied with its text; a nudge creel recorded unanswered or returned reads as unanswered.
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
