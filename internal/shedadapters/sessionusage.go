// sessionusage.go writes an ended session's usage record, tokens by kind and model, under a run's usage directory.
// It prices them when the engine reads transcripts, records each session of a run's worktree under its current row,
// and estimates a launch from the hub's session history that this recording adds to.

package shedadapters

import (
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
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
// The record names the earlier ids of end, and those an existing record of the session names.
// With a transcript reader in reads, the counts and cost cover all of these ids, forks included.
// A message or fork that several ids hold counts once.
// A message that an earlier id's own record in dir already counts is left out:
// one that id's transcripts hold from before that record's end.
// Each message is priced at its own model by the pricer in reads.
// A message whose model has no price, or no pricer at all, leaves the cost unknown.
// What the provider's own total of the session exceeds the priced messages by is recorded as the compaction cost.
// It is also part of the cost, and of the cost of the record's model.
// The record's model is the one most of the main transcript's messages ran on,
// or most of the forks' messages when the main transcript carries no usage,
// and its models list is set only when more than one model ran.
// Its forks list holds each fork transcript that carries usage apart:
// its own counts, cost and model, under the session's role with "-fork", or "-subagent" for a fresh subagent.
// A session with no role gives them the roles "fork" and "subagent".
// With no transcript reader, or when the session's transcripts cannot be had or carry no usage,
// the counts come from end.Usage, each unknown when it is not split, and the cost is unknown.
// The counts stay unknown instead when a transcript reader is there and an earlier id has a record with counts.
// A record that does not read is taken to have them.
// The engine version is the one end.Usage names, and the lym build is the running one.
// A failure is only logged, at Warn.
func RecordSessionUsage(dir, row string, end shuttleengine.SessionEnd, reads shuttleengine.RecordReads) {
	record := shedrun.SessionUsageRecord{
		SessionID:     end.SessionID,
		Row:           row,
		Role:          end.Role,
		Model:         end.Model,
		Engine:        end.Engine,
		EngineVersion: end.Usage.Version,
		Started:       formatUsageTime(end.StartedAt),
		Ended:         formatUsageTime(end.EndedAt),
	}
	if build := buildvcs.Running(); build.Revision != "" {
		record.LymBuild = build.Label()
	}
	end.EarlierSessionIDs = joinedSessionIDs(dir, end)
	record.EarlierSessionIDs = end.EarlierSessionIDs
	recorded := recordedSessions(dir, end.EarlierSessionIDs)
	switch {
	case fillFromTranscripts(&record, end, reads, recorded):
	case reads.Transcripts == nil || len(recorded) == 0:
		fillFromSessionUsage(&record, end.Usage)
	default:
		logger.Warn("shedadapters: the counts shuttle read cover session ids already recorded; leaving the counts unknown", "sessionID", end.SessionID)
	}
	if err := shedrun.WriteSessionUsage(dir, record); err != nil {
		logger.Warn("shedadapters: write the session usage record failed (non-fatal)", "dir", dir, "sessionID", end.SessionID, "error", err)
	}
}

// joinedSessionIDs returns the earlier ids of end.
// Ahead of them come those that dir's usage record of end's session names and end lacks.
// A failed read is logged at Warn and gives the ids of end.
func joinedSessionIDs(dir string, end shuttleengine.SessionEnd) []string {
	record, _, err := shedrun.ReadSessionUsage(dir, end.SessionID)
	if err != nil {
		logger.Warn("shedadapters: read the session's earlier usage record failed; the ids it names are not kept", "sessionID", end.SessionID, "error", err)
		return end.EarlierSessionIDs
	}
	var ids []string
	for _, id := range record.EarlierSessionIDs {
		if id != end.SessionID && !slices.Contains(end.EarlierSessionIDs, id) {
			ids = append(ids, id)
		}
	}
	return append(ids, end.EarlierSessionIDs...)
}

// recordedSession is what the usage record of a session id already counts.
// ended is when that record says its session ended, zero when its end is absent or does not parse.
// compactionUSD is the compaction cost it holds, zero when it holds none.
type recordedSession struct {
	ended         time.Time
	compactionUSD float64
}

// recordedSessions returns the sessions of sessionIDs whose usage record in dir holds counts, by id.
// A record that does not read is logged at Warn and taken to hold counts, with a zero end.
func recordedSessions(dir string, sessionIDs []string) map[string]recordedSession {
	recorded := map[string]recordedSession{}
	for _, id := range sessionIDs {
		record, found, err := shedrun.ReadSessionUsage(dir, id)
		if err != nil {
			logger.Warn("shedadapters: read the usage record of an earlier session id failed; taking its messages as counted", "sessionID", id, "error", err)
			recorded[id] = recordedSession{}
			continue
		}
		if found && record.InputTokens != nil {
			var session recordedSession
			// A failed parse gives the zero time.
			session.ended, _ = time.Parse(time.RFC3339, record.Ended)
			if record.CompactionCostUSD != nil {
				session.compactionUSD = *record.CompactionCostUSD
			}
			recorded[id] = session
		}
	}
	return recorded
}

// UsageRecorder returns the session-end hook of the run in l's worktree.
// Each ended session is recorded into the run's usage directory under the run's current row.
// The row is the one current when the session ends,
// and it is empty when the run's status is absent or unreadable.
// A session's transcripts are read with the capabilities readers holds for its engine;
// an engine with no entry is recorded from the counts the session ended with, its cost unknown.
// A session that ended done also adds its span to the session history of hub.
// A session whose engine version is known notes it in the engine versions of hub.
// A session already recorded in the usage directory keeps the earlier of its two starts, in the record and in the span.
func UsageRecorder(l *lymcwd.Location, hub shedrun.HubUsageFiles, readers map[string]shuttleengine.RecordReads) func(shuttleengine.SessionEnd) {
	return func(end shuttleengine.SessionEnd) {
		row := currentRunRow(l)
		dir := shedrun.UsageDir(l)
		end.StartedAt = firstStart(dir, end)
		RecordSessionUsage(dir, row, end, readers[end.Engine])
		recordSessionSpan(l, hub.SessionHistory, row, end)
		noteEngineVersion(hub.EngineVersions, end)
	}
}

// noteEngineVersion notes the engine version of the session end describes in the engine versions at versionsPath.
// A session of unknown version notes none, and a failed write is logged at Warn.
func noteEngineVersion(versionsPath string, end shuttleengine.SessionEnd) {
	if end.Usage.Version == "" {
		return
	}
	seen := shedrun.EngineVersion{Version: end.Usage.Version, Since: end.Usage.VersionSince}
	if err := shedrun.NoteEngineVersion(versionsPath, end.Engine, seen); err != nil {
		logger.Warn("shedadapters: note the session's engine version failed (non-fatal)", "sessionID", end.SessionID, "error", err)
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
// both over the files of hub.
// A session's transcripts are read with the capabilities readers holds for its engine.
func TrackSessionUsage(runner *shuttleengine.Runner, l *lymcwd.Location, hub shedrun.HubUsageFiles, readers map[string]shuttleengine.RecordReads) {
	runner.SetSessionEnd(UsageRecorder(l, hub, readers))
	runner.SetLaunchEstimate(LaunchEstimator(l, hub.SessionHistory))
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

// locatedUnder returns the sessions of located that sessionIDs names, in the order of sessionIDs.
// An id that located does not hold is left out.
func locatedUnder(located []shuttleengine.LocatedSession, sessionIDs []string) []shuttleengine.LocatedSession {
	var sessions []shuttleengine.LocatedSession
	for _, id := range sessionIDs {
		at := slices.IndexFunc(located, func(candidate shuttleengine.LocatedSession) bool {
			return candidate.ID == id || strings.TrimSuffix(candidate.ID, path.Ext(candidate.ID)) == id
		})
		if at >= 0 {
			sessions = append(sessions, located[at])
		}
	}
	return sessions
}

// uncountedSession is the transcripts of a session without what earlier usage records count of it.
// compactionUSD is the session's compaction cost that no record holds, nil when it is zero or unknown.
type uncountedSession struct {
	read          shuttleengine.SessionRead
	compactionUSD *float64
}

// readUncountedSession returns the transcripts of every id of the session that end describes, joined.
// A message that the record of an id of recorded already counts carries no usage.
// It reports false when the engine reads no transcripts or no id of the session is located.
// A located transcript that cannot be read gives false too.
func readUncountedSession(end shuttleengine.SessionEnd, reads shuttleengine.RecordReads, recorded map[string]recordedSession) (uncountedSession, bool) {
	if reads.Transcripts == nil {
		return uncountedSession{}, false
	}
	located, err := reads.Transcripts.LocateSessions(end.Worktree)
	if err != nil {
		logger.Warn("shedadapters: locate the session transcripts failed", "sessionID", end.SessionID, "worktree", end.Worktree, "error", err)
		return uncountedSession{}, false
	}
	var sessionReads []shuttleengine.SessionRead
	counted := map[string]bool{}
	recordedCompactionUSD := 0.0
	for _, id := range append(slices.Clone(end.EarlierSessionIDs), end.SessionID) {
		for _, session := range locatedUnder(located, []string{id}) {
			sessionRead, err := reads.Transcripts.ReadSession(session)
			if err != nil {
				logger.Warn("shedadapters: read the session transcripts failed", "sessionID", end.SessionID, "transcript", session.ID, "error", err)
				return uncountedSession{}, false
			}
			sessionReads = append(sessionReads, sessionRead)
			if earlier, ok := recorded[id]; ok {
				addCountedKeys(counted, sessionRead, earlier.ended)
				recordedCompactionUSD += earlier.compactionUSD
			}
		}
	}
	if len(sessionReads) == 0 {
		logger.Warn("shedadapters: no transcript found for the session", "sessionID", end.SessionID, "worktree", end.Worktree)
		return uncountedSession{}, false
	}
	read := shuttleengine.JoinSessionReads(sessionReads)
	compactionUSD := compactionCost(read, reads.Pricer, recordedCompactionUSD)
	read.Main.Entries = shuttleengine.WithoutUsageOf(read.Main.Entries, counted)
	read.Forks = slices.Clone(read.Forks)
	for i := range read.Forks {
		read.Forks[i].Entries = shuttleengine.WithoutUsageOf(read.Forks[i].Entries, counted)
	}
	return uncountedSession{read: read, compactionUSD: compactionUSD}, true
}

// leastCompactionUSD is the smallest difference between two sums of message costs that is no rounding error.
const leastCompactionUSD = 1e-6

// compactionCost returns what the stored cost of read exceeds the cost of its messages and recordedUSD by.
// recordedUSD is the compaction cost that usage records already hold of the session.
// It returns nil when read holds no stored cost, a message has no known price, or nothing is left over.
func compactionCost(read shuttleengine.SessionRead, pricer shuttleengine.MessagePricer, recordedUSD float64) *float64 {
	if read.Main.StoredCostUSD == nil {
		return nil
	}
	left := *read.Main.StoredCostUSD - recordedUSD
	for _, transcript := range append([]shuttleengine.TranscriptRead{read.Main}, read.Forks...) {
		tallies, _ := tallyTranscript(transcript, pricer)
		total, _ := sumTallies(tallies)
		if total.CostUSD == nil {
			return nil
		}
		left -= *total.CostUSD
	}
	// The stored cost falls short of the messages when the session's process was once killed before it stored its cost.
	if left < leastCompactionUSD {
		return nil
	}
	return &left
}

// addCountedKeys adds to counted the key of each message of read that a usage record ending at ended counts.
// Those are the messages with usage from no later than that second.
// A zero ended counts every message, and a message with no time is counted too.
func addCountedKeys(counted map[string]bool, read shuttleengine.SessionRead, ended time.Time) {
	for _, transcript := range append([]shuttleengine.TranscriptRead{read.Main}, read.Forks...) {
		for _, entry := range transcript.Entries {
			if entry.Usage == nil || entry.MessageKey == "" {
				continue
			}
			if ended.IsZero() || entry.At.IsZero() || !entry.At.Truncate(time.Second).After(ended) {
				counted[entry.MessageKey] = true
			}
		}
	}
}

// fillFromTranscripts sets record's counts, cost, model, models list and forks list from the session's transcripts.
// A message that the record of an id of recorded already counts is left out.
// The compaction cost is left out when the session's own transcript has no message left with usage.
// It reports false, leaving record untouched, when the transcripts cannot be had or no message is left with usage.
func fillFromTranscripts(record *shedrun.SessionUsageRecord, end shuttleengine.SessionEnd, reads shuttleengine.RecordReads, recorded map[string]recordedSession) bool {
	uncounted, ok := readUncountedSession(end, reads, recorded)
	if !ok {
		return false
	}
	read := uncounted.read

	sessionTallies, messages := tallyTranscript(read.Main, reads.Pricer)
	// Taken before the forks' messages join the count.
	model, mainHasUsage := dominantModel(messages)
	if mainHasUsage && uncounted.compactionUSD != nil {
		sessionTallies[model].costUSD += *uncounted.compactionUSD
		record.CompactionCostUSD = uncounted.compactionUSD
	}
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
