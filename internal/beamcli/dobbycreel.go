// dobbycreel.go fills the dobby's creel seams that read or ask the agents of its runs:
// their open questions, and the dobby's own nudge and the reading of what came of it.

package beamcli

import (
	"context"

	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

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
