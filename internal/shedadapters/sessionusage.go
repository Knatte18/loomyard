// sessionusage.go writes a session's usage record under a run's usage directory when the session ends:
// its tokens split by kind and model, priced from its transcripts when the engine reads them.
// It also builds the session-end hook that records each session of a run's worktree under the run's current row,
// and the launch estimate that reads the hub's session history that hook adds to.

package shedadapters

import (
	"path"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
)

// modelTally is one model's token counts within a session and the cost of its priced messages.
// unpriced is true once any of its messages with usage had no known price.
type modelTally struct {
	counts   shedrun.ModelUsage
	costUSD  float64
	unpriced bool
}

// RecordSessionUsage writes the usage record of the session that end describes into dir, the run's usage directory.
// row is the run row that spawned the session.
// With a TranscriptReader in reads, it locates the session by end.SessionID and reads it with its forks.
// It adds each message's four counts to its model's total and prices the message at its own model through reads.Pricer.
// A message whose model has no price, or no pricer at all, leaves the cost unknown.
// The record's model is the one most of the main transcript's messages ran on,
// or most of the forks' messages when the main transcript carries no usage,
// and its models list is set only when more than one model ran.
// Its counts and cost include the forks, and its forks list holds each fork transcript that carries usage apart:
// its own counts, cost and model, under the session's role with "-fork", or "-subagent" for a fresh subagent.
// A session with no role gives them the roles "fork" and "subagent".
// With no TranscriptReader, or when locating or reading any transcript fails, the counts come from end.Usage;
// each unknown when it is not split, and the cost is unknown.
// A locate or read failure is logged at Warn.
// A failed write is logged at Warn.
// It returns nothing and stops nothing.
func RecordSessionUsage(dir, row string, end shuttleengine.SessionEnd, reads shuttleengine.RecordReads) {
	record := shedrun.SessionUsageRecord{
		SessionID: end.SessionID,
		Row:       row,
		Role:      end.Role,
		Model:     end.Model,
		Engine:    end.Engine,
		Started:   formatUsageTime(end.StartedAt),
		Ended:     formatUsageTime(end.EndedAt),
	}
	if !fillFromTranscripts(&record, end, reads) {
		fillFromSessionUsage(&record, end.Usage)
	}
	if err := shedrun.WriteSessionUsage(dir, record); err != nil {
		logger.Warn("shedadapters: write the session usage record failed (non-fatal)", "dir", dir, "sessionID", end.SessionID, "error", err)
	}
}

// UsageRecorder returns the session-end hook of the run in l's worktree.
// Each ended session is recorded into the run's usage directory under the run's current row.
// The row is read from the run's status file when the session ends,
// and it is empty when the status is absent or unreadable.
// A session's transcripts are read with the capabilities readers holds for its engine;
// an engine with no entry is recorded from the counts shuttle read, its cost unknown.
// A session that ended done also adds its span to the hub's session history at historyPath.
// A session already recorded in the usage directory keeps the earlier of its two starts, in the record and in the span.
func UsageRecorder(l *lymcwd.Location, historyPath string, readers map[string]shuttleengine.RecordReads) func(shuttleengine.SessionEnd) {
	return func(end shuttleengine.SessionEnd) {
		row := currentRunRow(l)
		dir := shedrun.UsageDir(l)
		end.StartedAt = firstStart(dir, end)
		RecordSessionUsage(dir, row, end, readers[end.Engine])
		recordSessionSpan(l, historyPath, row, end)
	}
}

// firstStart returns the earlier of end's start and the start that dir's usage record of end's session holds.
// A recorded start that is absent or does not parse counts as none.
// A failed read is logged at Warn and gives end's start.
func firstStart(dir string, end shuttleengine.SessionEnd) time.Time {
	record, found, err := shedrun.ReadSessionUsage(dir, end.SessionID)
	if err != nil {
		logger.Warn("shedadapters: read the session's earlier usage record failed; its start is not kept", "sessionID", end.SessionID, "error", err)
		return end.StartedAt
	}
	if !found {
		return end.StartedAt
	}
	recorded, err := time.Parse(time.RFC3339, record.Started)
	if err != nil || (!end.StartedAt.IsZero() && !recorded.Before(end.StartedAt)) {
		return end.StartedAt
	}
	return recorded
}

// recordSessionSpan adds the span of the session end describes to the session history at historyPath.
// The span is keyed by the recipe and profile of the run in l's worktree, the row and the session's role.
// Only a session that ended done adds a span.
// A session stopped or ended early tells nothing of how long its work runs.
// A session with no row, no start or no end after its start adds none, nor does one in a worktree with no run record.
// A failed read or write is logged at Warn.
func recordSessionSpan(l *lymcwd.Location, historyPath, row string, end shuttleengine.SessionEnd) {
	if end.Outcome != shuttleengine.OutcomeDone || row == "" || end.StartedAt.IsZero() || !end.EndedAt.After(end.StartedAt) {
		return
	}
	run, found, err := shedrun.ReadRunUsageRecord(shedrun.UsageDir(l))
	if err != nil {
		logger.Warn("shedadapters: read the run record for the session history failed; adding no span", "sessionID", end.SessionID, "error", err)
		return
	}
	if !found {
		return
	}
	span := shedrun.SessionSpan{Recipe: run.Recipe, Profile: run.Profile, Row: row, Role: end.Role, Started: end.StartedAt.UTC(), Ended: end.EndedAt.UTC()}
	if err := shedrun.AppendSessionSpan(historyPath, span); err != nil {
		logger.Warn("shedadapters: add the session span to the session history failed (non-fatal)", "sessionID", end.SessionID, "error", err)
	}
}

// LaunchEstimator returns the launch estimate of the run in l's worktree:
// how long the session a fresh launch of a spec is expected to run.
// It is the median span of the finished sessions of the spec's role in the run's current row.
// Those sessions are the ones of the run's recipe and profile that the hub's session history at historyPath holds.
// It is zero, unknown, for a spec no row spawns, a worktree with no run record or no current row,
// and a key the history holds too few spans of.
// A failed read is logged at Warn and reads as unknown.
func LaunchEstimator(l *lymcwd.Location, historyPath string) func(shuttleengine.Spec) time.Duration {
	return func(spec shuttleengine.Spec) time.Duration {
		row := currentRunRow(l)
		if spec.RowName == "" || row == "" {
			return 0
		}
		run, found, err := shedrun.ReadRunUsageRecord(shedrun.UsageDir(l))
		if err != nil {
			logger.Warn("shedadapters: read the run record for the launch estimate failed; the estimate is unknown", "error", err)
			return 0
		}
		if !found {
			return 0
		}
		key := shedrun.SessionKey{Recipe: run.Recipe, Profile: run.Profile, Row: row, Role: spec.Role}
		expected, known, err := shedrun.ExpectedSessionTime(historyPath, key)
		if err != nil {
			logger.Warn("shedadapters: read the session history for the launch estimate failed; the estimate is unknown", "error", err)
			return 0
		}
		if !known {
			return 0
		}
		return expected
	}
}

// TrackSessionUsage tells runner the session-end hook and the launch estimate of the run in l's worktree,
// both over the hub's session history at historyPath.
// A session's transcripts are read with the capabilities readers holds for its engine.
func TrackSessionUsage(runner *shuttleengine.Runner, l *lymcwd.Location, historyPath string, readers map[string]shuttleengine.RecordReads) {
	runner.SetSessionEnd(UsageRecorder(l, historyPath, readers))
	runner.SetLaunchEstimate(LaunchEstimator(l, historyPath))
}

// currentRunRow returns the producer the run in l's worktree is at.
// It returns "" when the status file is absent or does not read;
// an unreadable status is logged at Warn.
func currentRunRow(l *lymcwd.Location) string {
	status, _, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(l, shedrun.SelfRunID), shedrun.StatusLock(l, shedrun.SelfRunID))
	if err != nil {
		logger.Warn("shedadapters: read the run status for the session usage row failed; recording an empty row", "error", err)
		return ""
	}
	return status.CurrentProducer
}

// formatUsageTime renders t as RFC 3339 UTC, and "" for the zero time.
func formatUsageTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// fillFromSessionUsage sets record's counts from usage, each nil unless the provider read them split;
// the cost is left unknown.
func fillFromSessionUsage(record *shedrun.SessionUsageRecord, usage shuttleengine.SessionUsage) {
	if !usage.SplitKnown {
		return
	}
	record.InputTokens, record.CacheWriteTokens, record.CacheReadTokens, record.OutputTokens = &usage.Input, &usage.CacheWrite, &usage.CacheRead, &usage.Output
}

// fillFromTranscripts sets record's counts, cost, model, models list and forks list from the session's transcripts.
// It reports false, leaving record untouched, when the engine reads no transcripts.
// It also reports false when the session cannot be located or read, or when no message carries usage.
func fillFromTranscripts(record *shedrun.SessionUsageRecord, end shuttleengine.SessionEnd, reads shuttleengine.RecordReads) bool {
	if reads.Transcripts == nil {
		return false
	}
	located, err := reads.Transcripts.LocateSessions(end.Worktree)
	if err != nil {
		logger.Warn("shedadapters: locate the session transcripts failed; taking the counts shuttle read", "sessionID", end.SessionID, "worktree", end.Worktree, "error", err)
		return false
	}
	var session shuttleengine.LocatedSession
	found := false
	for _, candidate := range located {
		if candidate.ID == end.SessionID || strings.TrimSuffix(candidate.ID, path.Ext(candidate.ID)) == end.SessionID {
			session, found = candidate, true
			break
		}
	}
	if !found {
		logger.Warn("shedadapters: no transcript found for the session; taking the counts shuttle read", "sessionID", end.SessionID, "worktree", end.Worktree)
		return false
	}
	read, err := reads.Transcripts.ReadSession(session)
	if err != nil {
		logger.Warn("shedadapters: read the session transcripts failed; taking the counts shuttle read", "sessionID", end.SessionID, "error", err)
		return false
	}

	sessionTallies, messages := tallyTranscript(read.Main, reads.Pricer)
	// Taken before the forks' messages join the count.
	model, mainHasUsage := dominantModel(messages)
	var forks []shedrun.ForkUsage
	for _, fork := range read.Forks {
		forkTallies, forkMessages := tallyTranscript(fork, reads.Pricer)
		if len(forkTallies) == 0 {
			continue
		}
		mergeTallies(sessionTallies, forkTallies)
		for forkModel, count := range forkMessages {
			messages[forkModel] += count
		}
		total, perModel := sumTallies(forkTallies)
		entry := shedrun.ForkUsage{
			ID:               fork.ID,
			Role:             shedrun.SubagentRole(end.Role, fork.FreshSubagent),
			InputTokens:      total.InputTokens,
			CacheWriteTokens: total.CacheWriteTokens,
			CacheReadTokens:  total.CacheReadTokens,
			OutputTokens:     total.OutputTokens,
			CostUSD:          total.CostUSD,
		}
		entry.Model, _ = dominantModel(forkMessages)
		if len(perModel) > 1 {
			entry.Models = perModel
		}
		forks = append(forks, entry)
	}
	if len(sessionTallies) == 0 {
		return false
	}

	total, perModel := sumTallies(sessionTallies)
	record.InputTokens, record.CacheWriteTokens, record.CacheReadTokens, record.OutputTokens = &total.InputTokens, &total.CacheWriteTokens, &total.CacheReadTokens, &total.OutputTokens
	record.CostUSD = total.CostUSD
	if len(perModel) > 1 {
		record.Models = perModel
	}
	record.Forks = forks
	if !mainHasUsage {
		model, _ = dominantModel(messages)
	}
	record.Model = model
	return true
}

// sumTallies returns the four counts of tallies summed, with their cost unless any model is unpriced.
// It also returns one entry per model, sorted by model, each with its cost unless that model is unpriced.
// The total's model is empty.
func sumTallies(tallies map[string]*modelTally) (total shedrun.ModelUsage, perModel []shedrun.ModelUsage) {
	models := make([]string, 0, len(tallies))
	for model := range tallies {
		models = append(models, model)
	}
	sort.Strings(models)

	var totalCost float64
	allPriced := true
	perModel = make([]shedrun.ModelUsage, 0, len(models))
	for _, model := range models {
		tally := tallies[model]
		total.InputTokens += tally.counts.InputTokens
		total.CacheWriteTokens += tally.counts.CacheWriteTokens
		total.CacheReadTokens += tally.counts.CacheReadTokens
		total.OutputTokens += tally.counts.OutputTokens
		entry := tally.counts
		if tally.unpriced {
			allPriced = false
		} else {
			totalCost += tally.costUSD
			cost := tally.costUSD
			entry.CostUSD = &cost
		}
		perModel = append(perModel, entry)
	}
	if allPriced {
		total.CostUSD = &totalCost
	}
	return total, perModel
}

// mergeTallies adds each model tally of from to the tally of the same model in into.
func mergeTallies(into, from map[string]*modelTally) {
	for model, tally := range from {
		merged := into[model]
		if merged == nil {
			merged = &modelTally{counts: shedrun.ModelUsage{Model: model}}
			into[model] = merged
		}
		merged.counts.InputTokens += tally.counts.InputTokens
		merged.counts.CacheWriteTokens += tally.counts.CacheWriteTokens
		merged.counts.CacheReadTokens += tally.counts.CacheReadTokens
		merged.counts.OutputTokens += tally.counts.OutputTokens
		merged.costUSD += tally.costUSD
		merged.unpriced = merged.unpriced || tally.unpriced
	}
}

// tallyTranscript sums the usage of every message of transcript by model.
// It prices each message at its own model.
// A message with no tokens costs nothing whatever its model.
// messages counts the messages carrying usage by model.
func tallyTranscript(transcript shuttleengine.TranscriptRead, pricer shuttleengine.MessagePricer) (tallies map[string]*modelTally, messages map[string]int) {
	tallies = map[string]*modelTally{}
	messages = map[string]int{}
	for _, entry := range transcript.Entries {
		if entry.Usage == nil {
			continue
		}
		tally := tallies[entry.Model]
		if tally == nil {
			tally = &modelTally{counts: shedrun.ModelUsage{Model: entry.Model}}
			tallies[entry.Model] = tally
		}
		usage := *entry.Usage
		tally.counts.InputTokens += int64(usage.Input)
		tally.counts.CacheWriteTokens += int64(usage.CacheWrite)
		tally.counts.CacheReadTokens += int64(usage.CacheRead)
		tally.counts.OutputTokens += int64(usage.Output)
		messages[entry.Model]++
		if usage.Input+usage.CacheWrite+usage.CacheRead+usage.Output == 0 {
			continue
		}
		if pricer == nil {
			tally.unpriced = true
			continue
		}
		usd, priced := pricer.PriceMessage(entry.Model, usage)
		if !priced {
			tally.unpriced = true
			continue
		}
		tally.costUSD += usd
	}
	return tallies, messages
}

// dominantModel returns the model with the most messages, the first by name among equals, and false when counts is empty.
func dominantModel(counts map[string]int) (string, bool) {
	best, bestCount := "", 0
	for model, count := range counts {
		if count > bestCount || (count == bestCount && model < best) {
			best, bestCount = model, count
		}
	}
	return best, bestCount > 0
}
