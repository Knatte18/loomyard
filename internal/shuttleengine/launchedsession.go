// launchedsession.go writes a session that a relaunch launched into the run's record.

package shuttleengine

import "github.com/Knatte18/loomyard/internal/reedengine"

// promptOffsetChoice is what happens to the record's prompt offset when a launched session is recorded.
type promptOffsetChoice int

const (
	// keepPromptOffset leaves it, so a handle that attaches later still counts the API errors from before the launch.
	keepPromptOffset promptOffsetChoice = iota
	// movePromptOffset moves it to the launch, so nothing from before the launch is read again.
	movePromptOffset
)

// launchedSession is what a relaunch of a run's session gives the run's record.
type launchedSession struct {
	launch Launch
	// resumed is whether the launch continues the run's session; any other launch starts a new one.
	resumed bool
	// transcriptCopied is whether the resume copied the session's transcript.
	transcriptCopied bool
	// eventsOffset is the events file's size at the launch.
	eventsOffset int64
	promptOffset promptOffsetChoice
	// newStrand is the strand the session was launched in, nil when the run keeps its own.
	newStrand *reedengine.Strand
}

// recordLaunchedSession writes launched into the run's record, as a session that has not started yet.
// A resumed session keeps the ids the run had before it, and a new one drops them with the time the old one started.
// A record a stop made terminal is left as it is, and stopped reports it.
func (run *Run) recordLaunchedSession(launched launchedSession) (stopped bool, err error) {
	// Read before the record moves past the events that name these ids.
	var earlier []string
	if launched.resumed {
		earlier = run.sessions().without(launched.launch.SessionID)
	}
	return run.updateRelaunchRecord(func(rs *RunState) {
		if launched.newStrand != nil {
			rs.StrandGUID, rs.StrandName = launched.newStrand.GUID, launched.newStrand.Name
		}
		rs.SessionID, rs.EarlierSessionIDs = launched.launch.SessionID, earlier
		if !launched.resumed {
			rs.SessionStartedAt = ""
		}
		rs.PromptLine = launched.launch.PromptLine
		rs.Started = false
		rs.RecordsSessionStarts = launched.launch.RecordsSessionStarts
		rs.TranscriptCopied = launched.transcriptCopied
		rs.LaunchOffset = launched.eventsOffset
		if launched.promptOffset == movePromptOffset {
			rs.PromptOffset = launched.eventsOffset
		}
	})
}
