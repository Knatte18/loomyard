// usage.go declares the usage records a run keeps under its worktree's _lym/usage.
// They are one file per agent session, the run's identity and its landed diff size.
// It holds each record's writer and the directory's one parser, and reads one session record or the run's identity alone.

package shedrun

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// Names of the files in the usage directory.
const (
	runUsageFileName       = "run.json"
	landedSizeFileName     = "landed.json"
	sessionUsageFilePrefix = "session-"
	usageFileSuffix        = ".json"
	// usageLockSuffix ends the name of each record's lock, which sits outside the tracked usage directory.
	usageLockSuffix = ".lock"
)

// UsageDirRel returns the worktree-anchor-relative path of the usage directory.
func UsageDirRel() string {
	return filepath.Join(lymdirs.LymDirName, lymdirs.UsageDirName)
}

// UsageDir returns the absolute path of the durable usage directory under l's worktree anchor.
func UsageDir(l *lymcwd.Location) string {
	return filepath.Join(l.AnchorPath(), UsageDirRel())
}

// ModelUsage is the usage of one model within a session: its four token counts and its cost in USD.
// CostUSD is nil when any message of the model had no known price.
type ModelUsage struct {
	Model            string   `json:"model"`
	InputTokens      int64    `json:"input_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	CostUSD          *float64 `json:"cost_usd"`
}

// Suffixes appended to a session's role to name the role its subagents' usage counts under.
const (
	forkRoleSuffix     = "-fork"
	subagentRoleSuffix = "-subagent"
)

// SubagentRole returns the role the usage of a subagent of a session of sessionRole counts under.
// A subagent started with a fresh context gets sessionRole with "-subagent" appended.
// A fork, which inherits its session's context, gets sessionRole with "-fork" appended.
// A session with no role gives "fork" or "subagent".
func SubagentRole(sessionRole string, freshSubagent bool) string {
	suffix := forkRoleSuffix
	if freshSubagent {
		suffix = subagentRoleSuffix
	}
	if sessionRole == "" {
		return strings.TrimPrefix(suffix, "-")
	}
	return sessionRole + suffix
}

// ForkUsage is the usage of one subagent transcript of a session, a fork's or a fresh subagent's.
// ID is the transcript's name, and Role is the role its usage counts under.
// Model is the model most of its messages ran on, and Models is set only when it ran on more than one model.
// CostUSD is nil when any of its messages had no known price.
type ForkUsage struct {
	ID               string       `json:"id"`
	Role             string       `json:"role"`
	Model            string       `json:"model"`
	InputTokens      int64        `json:"input_tokens"`
	CacheWriteTokens int64        `json:"cache_write_tokens"`
	CacheReadTokens  int64        `json:"cache_read_tokens"`
	OutputTokens     int64        `json:"output_tokens"`
	CostUSD          *float64     `json:"cost_usd"`
	Models           []ModelUsage `json:"models,omitempty"`
}

// SessionUsageRecord is the usage of one agent session, written as session-<session id>.json.
// Row is the run row that spawned the session.
// Each token count is nil when the reading is unknown, and CostUSD is nil when any message had no known price.
// The counts, the cost and the models list include the session's forks and subagents.
// CompactionCostUSD is the part of CostUSD that no message accounts for, in practice what writing compact summaries cost.
// It counts under Model, adds no tokens, and is absent when it is zero or unknown.
// Started and Ended are RFC 3339 UTC and absent when unknown.
// Models is set only when the session's messages, a fork's included, ran on more than one model.
// Forks lists each fork or subagent transcript that carries usage, and is absent when the transcripts were not read.
// EarlierSessionIDs is the other ids the session had, oldest first.
// The counts cover those ids too, each message once, as far as their records could be read.
// What the own record of such an id already counts is left out.
// Counts taken from the reading made at the session's end, for lack of transcripts, may not cover the listed ids.
// EngineVersion is the version of the engine's program the session last ran on, absent when unknown.
// LymBuild is the label of the lym build that wrote the record, absent for a build that carries no revision.
type SessionUsageRecord struct {
	SessionID         string       `json:"session_id"`
	EarlierSessionIDs []string     `json:"earlier_session_ids,omitempty"`
	Row               string       `json:"row"`
	Role              string       `json:"role"`
	Model             string       `json:"model"`
	Engine            string       `json:"engine"`
	EngineVersion     string       `json:"engine_version,omitempty"`
	LymBuild          string       `json:"lym_build,omitempty"`
	InputTokens       *int64       `json:"input_tokens"`
	CacheWriteTokens  *int64       `json:"cache_write_tokens"`
	CacheReadTokens   *int64       `json:"cache_read_tokens"`
	OutputTokens      *int64       `json:"output_tokens"`
	CostUSD           *float64     `json:"cost_usd"`
	CompactionCostUSD *float64     `json:"compaction_cost_usd,omitempty"`
	Started           string       `json:"started,omitempty"`
	Ended             string       `json:"ended,omitempty"`
	Models            []ModelUsage `json:"models,omitempty"`
	Forks             []ForkUsage  `json:"forks,omitempty"`
}

// RunUsageRecord is the identity of a run for its cost report, kept as run.json.
// It is written when the run is seeded, and again when the run switches its profile.
type RunUsageRecord struct {
	Recipe       string `json:"recipe"`
	Profile      string `json:"profile"`
	StoredRecord bool   `json:"stored_record"`
	// SwitchedFrom is the profile the run started under, when its writer handed the task back and Profile took its place.
	SwitchedFrom string `json:"switched_from,omitempty"`
	// SwitchReason is the writer's own reason for that switch.
	SwitchReason string `json:"switch_reason,omitempty"`
}

// LandedSizeRecord is the size of the diff a run landed, written as landed.json when the run is finalized.
type LandedSizeRecord struct {
	LinesAdded   int `json:"lines_added"`
	LinesDeleted int `json:"lines_deleted"`
	FilesChanged int `json:"files_changed"`
}

// RunUsage is the content of a usage directory:
// the run record and the landed-size record, each with a flag saying it was found,
// and the session records sorted by file name.
type RunUsage struct {
	Run         RunUsageRecord
	RunFound    bool
	Landed      LandedSizeRecord
	LandedFound bool
	Sessions    []SessionUsageRecord
}

// WriteSessionUsage writes rec as session-<rec.SessionID>.json in dir, replacing the file of the same session id
// and keeping any key of it that SessionUsageRecord does not declare.
func WriteSessionUsage(dir string, rec SessionUsageRecord) error {
	if rec.SessionID == "" || rec.SessionID == "." || rec.SessionID == ".." || rec.SessionID != filepath.Base(rec.SessionID) {
		return fmt.Errorf("shedrun: usage record session id %q is not a single path segment", rec.SessionID)
	}
	return writeUsageRecord(filepath.Join(dir, sessionUsageFilePrefix+rec.SessionID+usageFileSuffix), rec)
}

// WriteRunUsage writes rec as run.json in dir.
func WriteRunUsage(dir string, rec RunUsageRecord) error {
	return writeUsageRecord(filepath.Join(dir, runUsageFileName), rec)
}

// WriteLandedSize writes rec as landed.json in dir.
func WriteLandedSize(dir string, rec LandedSizeRecord) error {
	return writeUsageRecord(filepath.Join(dir, landedSizeFileName), rec)
}

// writeUsageRecord writes rec to the tracked file at path atomically, under the record's lock.
func writeUsageRecord[T any](path string, rec T) error {
	if err := state.WriteJSON(path, lock.TrackedFileLockPath(path, usageLockSuffix), rec); err != nil {
		return fmt.Errorf("shedrun: write usage record %s: %w", path, err)
	}
	return nil
}

// ReadRunUsageRecord reads the identity record run.json in dir and reports whether it was found.
func ReadRunUsageRecord(dir string) (RunUsageRecord, bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, runUsageFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return RunUsageRecord{}, false, nil
	}
	if err != nil {
		return RunUsageRecord{}, false, fmt.Errorf("shedrun: read usage record %s: %w", runUsageFileName, err)
	}
	usage, err := ParseRunUsage(map[string][]byte{runUsageFileName: data})
	if err != nil {
		return RunUsageRecord{}, false, err
	}
	return usage.Run, true, nil
}

// ReadSessionUsage reads the record session-<sessionID>.json in dir and reports whether it was found.
func ReadSessionUsage(dir, sessionID string) (SessionUsageRecord, bool, error) {
	name := sessionUsageFilePrefix + sessionID + usageFileSuffix
	data, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return SessionUsageRecord{}, false, nil
	}
	if err != nil {
		return SessionUsageRecord{}, false, fmt.Errorf("shedrun: read usage record %s: %w", name, err)
	}
	usage, err := ParseRunUsage(map[string][]byte{name: data})
	if err != nil {
		return SessionUsageRecord{}, false, err
	}
	return usage.Sessions[0], true, nil
}

// ParseRunUsage reads a usage directory's files, given as a map from file name to bytes.
// A file of another name is ignored, and a key a record does not declare is accepted.
func ParseRunUsage(files map[string][]byte) (RunUsage, error) {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	var usage RunUsage
	for _, name := range names {
		var err error
		switch {
		case name == runUsageFileName:
			err = json.Unmarshal(files[name], &usage.Run)
			usage.RunFound = err == nil
		case name == landedSizeFileName:
			err = json.Unmarshal(files[name], &usage.Landed)
			usage.LandedFound = err == nil
		case strings.HasPrefix(name, sessionUsageFilePrefix) && strings.HasSuffix(name, usageFileSuffix):
			var record SessionUsageRecord
			if err = json.Unmarshal(files[name], &record); err == nil {
				usage.Sessions = append(usage.Sessions, record)
			}
		}
		if err != nil {
			return RunUsage{}, fmt.Errorf("shedrun: usage record %s does not decode: %w", name, err)
		}
	}
	return usage, nil
}
