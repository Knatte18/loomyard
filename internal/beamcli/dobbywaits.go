// dobbywaits.go fills the seams of a dobby's wait reminders and of the user notes of rows worked at the machine.

package beamcli

import (
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

// waitReminderDeps fills the wait reminder seams of the dobby of worktree over the hub of prime.
// slug is that dobby's beam slug.
// Only the wait rows the operator alone ends, and ends with a text reply, get reminders.
// A row the operator works at the machine gets a user note instead.
// The Slack geometry resolves at each read, so a hub it fails for loses its reminders and never its dobby.
func waitReminderDeps(prime, worktree *lymcwd.Location, slug, pauseRecordPath string, dirs configengine.Dirs) dobbyengine.WaitReminderDeps {
	return dobbyengine.WaitReminderDeps{
		Rows:     []string{loomshed.NamePRReview},
		NoteRows: map[string]string{loomshed.NameSamplerSession: "work the session in the run's own window and end it with `lym loom sampler-done`"},
		LatestResume: func(slug string) (time.Time, error) {
			record, err := pauserecord.Read(pauseRecordPath)
			if err != nil {
				return time.Time{}, err
			}
			entry, _ := record.LatestResumed(slug)
			return entry.ResumedAt, nil
		},
		Away: func() (bool, error) { return orchAway(prime, slug) },
		Interval: func() (time.Duration, error) {
			config, err := slackengine.LoadConfig(dirs)
			return time.Duration(config.RemindAfterMin) * time.Minute, err
		},
		Post:       slackProgramPost(prime, worktree, slug),
		RelayPosts: slackProgramPosts(prime, worktree, slug),
	}
}
