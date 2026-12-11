// arbiter.go declares the records of a run's arbiter and their readers and writers:
// the role name, the stop an attempt arbitrates, and the ephemeral in-flight marker.
// An attempt directory holds attempt.json, prompt.md, verdict.yaml and envelope.json.
// It also holds the applied mark and the overridden mark.
// Every function takes the directory or path it works on; internal/shedrun declares where those live.
// The records live here, not in a CLI package, so other packages read them without importing one.

package loomengine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// ArbiterRole is the agent-name role of an arbiter strand; a second arbiter of a run takes the numbered form.
const ArbiterRole = "arbiter"

// ArbiterVerdictResume and ArbiterVerdictHandOn are the two verdict words an arbiter writes.
const (
	ArbiterVerdictResume = "resume"
	ArbiterVerdictHandOn = "hand-on"
)

const (
	arbiterAttemptFileName    = "attempt.json"
	arbiterPromptFileName     = "prompt.md"
	arbiterVerdictFileName    = "verdict.yaml"
	arbiterEnvelopeFileName   = "envelope.json"
	arbiterAppliedFileName    = "applied"
	arbiterOverriddenFileName = "overridden"
)

// IsArbiterStrand reports whether name is a valid agent name whose role is the arbiter role, plain or numbered.
func IsArbiterStrand(name string) bool {
	parsed, err := agentname.Parse(name)
	return err == nil && agentname.MatchesRole(parsed.Role, ArbiterRole)
}

// SettleEventDraft returns the hub event of a stop-settling verb's call on the run slug, with what it did and why.
// A call from an arbiter strand is a call the arbiter takes on its own:
// its actor is ArbiterRole and its class hubevents.ClassLymSettle.
// Any other call's actor is hubevents.ActorFromEnv, and it carries no class.
func SettleEventDraft(slug, what, why string) hubevents.Draft {
	draft := hubevents.Draft{Actor: hubevents.ActorFromEnv(), Entry: hubevents.Entry{Slug: slug}, Kind: hubevents.KindSettle, What: what, Why: why}
	if IsArbiterStrand(draft.Actor) {
		draft.Actor, draft.Class = ArbiterRole, hubevents.ClassLymSettle
	}
	return draft
}

// SettlementEventDraft returns the hub event of the driver's settle record on the run slug.
// The arbiter's resume is a call the arbiter takes on its own, so it carries class hubevents.ClassLymSettle.
// A landing re-run is a call lym takes alone: it carries that class too, with hubevents.ActorLym as its actor.
// Any other settle carries no class.
func SettlementEventDraft(slug string, record sheddriver.SettleRecord) hubevents.Draft {
	draft := hubevents.Draft{Actor: record.Settler, Entry: hubevents.Entry{Slug: slug}, Kind: hubevents.KindSettle, What: sheddriver.SettlementText(record)}
	switch {
	case record.Settler == shedrun.SettlerArbiter && record.Action == shedrun.SettleRestep:
		draft.Class = hubevents.ClassLymSettle
	case record.Action == shedrun.SettleLandingRerun:
		draft.Actor, draft.Class = hubevents.ActorLym, hubevents.ClassLymSettle
	}
	return draft
}

// ArbiterAttempt is attempt.json: the record the arbiter verb writes before it spawns;
// the attempt counts against the spawn budget whatever happens next.
type ArbiterAttempt struct {
	Number       int                `json:"number"`
	StopKey      sheddriver.StopKey `json:"stop_key"`
	PauseBefore  string             `json:"pause_before"`
	PauseAfter   string             `json:"pause_after"`
	SpawnedAt    time.Time          `json:"spawned_at"`
	Deadline     time.Time          `json:"deadline"`
	StrandGUID   string             `json:"strand_guid"`
	EnvelopePath string             `json:"envelope_path"`
	ReportPath   string             `json:"report_path"`
	// CaseBriefPath is the case brief the tackler was given, so a re-run names the same one; empty when there was none.
	CaseBriefPath string `json:"case_brief_path,omitempty"`
	// Snapshot is the task's code worktree as the arbiter found it, so the call reads what the arbiter changed;
	// nil when the run's driver lets its arbiter edit nothing.
	Snapshot *sheddriver.WorktreeSnapshot `json:"snapshot,omitempty"`
	// Changes maps every uncommitted path of the task's code worktree at spawn to the SHA-256 of its content.
	// Untracked files are included, paths are relative to the worktree, and a file that is gone maps to "deleted".
	// The call compares it with the worktree the arbiter left, since the snapshot's dirty map never lists a new file.
	Changes map[string]string `json:"changes,omitempty"`

	// Dir is the attempt's directory, filled by the readers and never serialized.
	Dir string `json:"-"`
}

// WriteArbiterAttempt creates the attempt directory dir and writes a as its attempt.json.
func WriteArbiterAttempt(dir string, a ArbiterAttempt) error {
	return writeArbiterJSON(filepath.Join(dir, arbiterAttemptFileName), a)
}

// ReadArbiterAttempt reads the attempt.json in dir, and sets the result's Dir to dir.
func ReadArbiterAttempt(dir string) (ArbiterAttempt, error) {
	var a ArbiterAttempt
	found, err := readArbiterJSON(filepath.Join(dir, arbiterAttemptFileName), &a)
	if err != nil {
		return ArbiterAttempt{}, err
	}
	if !found {
		return ArbiterAttempt{}, fmt.Errorf("loom: arbiter attempt directory %q has no %s", dir, arbiterAttemptFileName)
	}
	a.Dir = dir
	return a, nil
}

// ListArbiterAttempts reads every subdirectory of arbiterDir as an attempt, sorted by Number.
// An absent arbiterDir lists none.
// A subdirectory with no readable attempt.json is an error naming it;
// the verb writes that file before anything else, and the count of attempts is the spawn budget.
func ListArbiterAttempts(arbiterDir string) ([]ArbiterAttempt, error) {
	entries, err := os.ReadDir(arbiterDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loom: read arbiter directory: %w", err)
	}
	var attempts []ArbiterAttempt
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		attempt, err := ReadArbiterAttempt(filepath.Join(arbiterDir, entry.Name()))
		if err != nil {
			return nil, err
		}
		attempts = append(attempts, attempt)
	}
	slices.SortFunc(attempts, func(a, b ArbiterAttempt) int { return a.Number - b.Number })
	return attempts, nil
}

// ArbiterRecord is one attempt directory's parsed content.
// Verdict is nil when the directory holds no verdict.yaml.
type ArbiterRecord struct {
	Attempt ArbiterAttempt
	Verdict *ArbiterVerdict
	Applied bool
}

// ParseArbiterAttemptDir parses an attempt directory's files, keyed by file name, as they sit in a git tree.
// An unknown key in attempt.json or verdict.yaml is ignored, and the verdict is not validated.
// It errors, naming the file, when attempt.json is absent or does not decode;
// it also errors, naming the file, when verdict.yaml does not decode.
func ParseArbiterAttemptDir(files map[string][]byte) (ArbiterRecord, error) {
	var record ArbiterRecord
	attemptData, ok := files[arbiterAttemptFileName]
	if !ok {
		return ArbiterRecord{}, fmt.Errorf("loom: arbiter attempt directory has no %s", arbiterAttemptFileName)
	}
	if err := json.Unmarshal(attemptData, &record.Attempt); err != nil {
		return ArbiterRecord{}, fmt.Errorf("loom: parse arbiter %s: %w", arbiterAttemptFileName, err)
	}
	if verdictData, ok := files[arbiterVerdictFileName]; ok {
		var verdict ArbiterVerdict
		if err := yaml.NewDecoder(bytes.NewReader(verdictData)).Decode(&verdict); err != nil {
			return ArbiterRecord{}, fmt.Errorf("loom: parse arbiter %s: %w", arbiterVerdictFileName, err)
		}
		record.Verdict = &verdict
	}
	_, record.Applied = files[arbiterAppliedFileName]
	return record, nil
}

// ArbiterPromptPath names the prompt.md of the attempt directory dir.
func ArbiterPromptPath(dir string) string { return filepath.Join(dir, arbiterPromptFileName) }

// ArbiterVerdictPath names the verdict.yaml of the attempt directory dir.
func ArbiterVerdictPath(dir string) string { return filepath.Join(dir, arbiterVerdictFileName) }

// ArbiterEnvelopePath names the envelope.json of the attempt directory dir.
func ArbiterEnvelopePath(dir string) string { return filepath.Join(dir, arbiterEnvelopeFileName) }

// ArbiterVerdict is verdict.yaml, the agent's own result.
// Verdict is the verdict word: resume or hand-on.
// Goto names the row a resume moves the run back to, and is empty for a resume that continues where the run stands.
type ArbiterVerdict struct {
	Verdict  string   `yaml:"verdict"`
	Reason   string   `yaml:"reason"`
	Verbs    []string `yaml:"verbs"`
	Goto     string   `yaml:"goto"`
	Question string   `yaml:"question"`
	// Rulings lists the decision findings a resume ruled on the arbiter's own call; a hand-on carries none.
	Rulings []ArbiterRuling `yaml:"rulings"`
}

// ArbiterRuling is one decision finding the arbiter ruled on its own.
// Each ruling is recorded on the run, in its decision record, naming the arbiter as the one who ruled.
type ArbiterRuling struct {
	// Finding is the id of the ruled finding in the escalated round's review.
	Finding string `yaml:"finding" json:"finding"`
	// Call is the ruling, in one line.
	Call string `yaml:"call" json:"call"`
	// FollowUp is work the ruling leaves outside the run, filed as a board note the run does not wait on;
	// nil when it leaves none.
	FollowUp *ArbiterFollowUp `yaml:"follow_up" json:"follow_up,omitempty"`
}

// ArbiterFollowUp is the board note a ruling's follow-up work is filed as.
type ArbiterFollowUp struct {
	// Title names the work.
	Title string `yaml:"title" json:"title"`
	// Body says what the work is and why the ruling leaves it.
	Body string `yaml:"body" json:"body"`
	// Labels are the board's module labels of what the work changes.
	Labels []string `yaml:"labels" json:"labels"`
}

// ReadArbiterVerdict reads and validates the verdict file at path; an absent file returns found false.
// It refuses a file that does not parse, has an unknown key, has an unknown verdict word, or has an empty reason;
// it also refuses a hand-on without a question, a goto or a ruling on a hand-on, and a ruling with no finding or call.
// A ruling's follow-up needs a title, a body and at least one label, none of them blank.
// Two rulings may not name one finding.
func ReadArbiterVerdict(path string) (ArbiterVerdict, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ArbiterVerdict{}, false, nil
	}
	if err != nil {
		return ArbiterVerdict{}, false, fmt.Errorf("loom: read arbiter verdict %q: %w", path, err)
	}
	var v ArbiterVerdict
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&v); err != nil {
		return ArbiterVerdict{}, false, fmt.Errorf("loom: parse arbiter verdict %q: %w", path, err)
	}
	switch {
	case v.Verdict != ArbiterVerdictResume && v.Verdict != ArbiterVerdictHandOn:
		return ArbiterVerdict{}, false, fmt.Errorf("loom: arbiter verdict %q: verdict %q is neither %q nor %q", path, v.Verdict, ArbiterVerdictResume, ArbiterVerdictHandOn)
	case strings.TrimSpace(v.Reason) == "":
		return ArbiterVerdict{}, false, fmt.Errorf("loom: arbiter verdict %q: reason is empty", path)
	case v.Verdict == ArbiterVerdictHandOn && strings.TrimSpace(v.Question) == "":
		return ArbiterVerdict{}, false, fmt.Errorf("loom: arbiter verdict %q: a %s needs a question for the parent", path, ArbiterVerdictHandOn)
	case v.Verdict == ArbiterVerdictHandOn && v.Goto != "":
		return ArbiterVerdict{}, false, fmt.Errorf("loom: arbiter verdict %q: a %s moves no run, so it carries no goto", path, ArbiterVerdictHandOn)
	case v.Verdict == ArbiterVerdictHandOn && len(v.Rulings) > 0:
		return ArbiterVerdict{}, false, fmt.Errorf("loom: arbiter verdict %q: a %s closes no segment, so it carries no rulings", path, ArbiterVerdictHandOn)
	}
	ruledAt := make(map[string]int, len(v.Rulings))
	for i, ruling := range v.Rulings {
		finding := strings.TrimSpace(ruling.Finding)
		if finding == "" || strings.TrimSpace(ruling.Call) == "" {
			return ArbiterVerdict{}, false, fmt.Errorf("loom: arbiter verdict %q: ruling %d needs both a finding and a call", path, i+1)
		}
		if first, ruled := ruledAt[finding]; ruled {
			return ArbiterVerdict{}, false, fmt.Errorf("loom: arbiter verdict %q: rulings %d and %d both name finding %q; a finding takes one ruling", path, first, i+1, finding)
		}
		ruledAt[finding] = i + 1
		if f := ruling.FollowUp; f != nil {
			if strings.TrimSpace(f.Title) == "" || strings.TrimSpace(f.Body) == "" || len(f.Labels) == 0 {
				return ArbiterVerdict{}, false, fmt.Errorf("loom: arbiter verdict %q: the follow-up of ruling %d needs a title, a body and at least one module label", path, i+1)
			}
			if slices.ContainsFunc(f.Labels, func(label string) bool { return strings.TrimSpace(label) == "" }) {
				return ArbiterVerdict{}, false, fmt.Errorf("loom: arbiter verdict %q: the follow-up of ruling %d lists a blank label", path, i+1)
			}
		}
	}
	return v, true, nil
}

// ArbiterEnvelope is envelope.json, the arbiter verb's validated result for an attempt.
// Cause is empty for the agent's own verdict and names the failure that made the verb hand on otherwise.
// Relaunch is the full re-launch line a resume carries.
// Commits lists the commits the arbiter made on the task branch, newest first, each a short SHA and its subject.
// Rulings lists the rulings of a resume, each of which is recorded in the run's decision record.
type ArbiterEnvelope struct {
	Verdict     string          `json:"verdict"`
	Reason      string          `json:"reason"`
	Question    string          `json:"question"`
	Goto        string          `json:"goto"`
	Verbs       []string        `json:"verbs"`
	Cause       string          `json:"cause"`
	Attempt     int             `json:"attempt"`
	AttemptDir  string          `json:"attempt_dir"`
	VerdictPath string          `json:"verdict_path"`
	Relaunch    string          `json:"relaunch"`
	Commits     []string        `json:"commits,omitempty"`
	Rulings     []ArbiterRuling `json:"rulings,omitempty"`
}

// WriteArbiterEnvelope writes e at path, creating its directory.
func WriteArbiterEnvelope(path string, e ArbiterEnvelope) error {
	return writeArbiterJSON(path, e)
}

// ReadArbiterEnvelope reads the envelope at path; an absent file returns found false.
func ReadArbiterEnvelope(path string) (ArbiterEnvelope, bool, error) {
	var e ArbiterEnvelope
	found, err := readArbiterJSON(path, &e)
	if err != nil || !found {
		return ArbiterEnvelope{}, false, err
	}
	return e, true, nil
}

// MarkArbiterApplied writes the applied mark in the attempt directory dir;
// the mark records that the re-launch consumed the attempt.
func MarkArbiterApplied(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("loom: create arbiter attempt directory: %w", err)
	}
	if err := os.WriteFile(ArbiterAppliedPath(dir), nil, 0o644); err != nil {
		return fmt.Errorf("loom: write arbiter applied mark: %w", err)
	}
	return nil
}

// ArbiterAppliedPath names the applied mark of the attempt directory dir.
func ArbiterAppliedPath(dir string) string { return filepath.Join(dir, arbiterAppliedFileName) }

// ArbiterApplied reports whether the attempt directory dir carries the applied mark.
func ArbiterApplied(dir string) (bool, error) {
	return arbiterMarkPresent(ArbiterAppliedPath(dir), "applied")
}

// MarkArbiterOverridden writes the overridden mark in the attempt directory dir.
// The mark records that the run's parent settled the attempt's stop itself while the arbiter judged it,
// so the attempt ends as a hand-on whatever verdict its arbiter leaves.
func MarkArbiterOverridden(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("loom: create arbiter attempt directory: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, arbiterOverriddenFileName), nil, 0o644); err != nil {
		return fmt.Errorf("loom: write arbiter overridden mark: %w", err)
	}
	return nil
}

// ArbiterOverridden reports whether the attempt directory dir carries the overridden mark.
func ArbiterOverridden(dir string) (bool, error) {
	return arbiterMarkPresent(filepath.Join(dir, arbiterOverriddenFileName), "overridden")
}

// arbiterMarkPresent reports whether the mark file at path exists; kind names the mark in an error.
func arbiterMarkPresent(path, kind string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("loom: stat arbiter %s mark: %w", kind, err)
	}
	return true, nil
}

// ArbiterMarker is the ephemeral in-flight marker: it exists while an arbiter of the run may be live.
type ArbiterMarker struct {
	Attempt    int       `json:"attempt"`
	StrandGUID string    `json:"strand_guid"`
	Deadline   time.Time `json:"deadline"`
}

// WriteArbiterMarker writes m at path, creating its directory.
func WriteArbiterMarker(path string, m ArbiterMarker) error {
	return writeArbiterJSON(path, m)
}

// ReadArbiterMarker reads the marker at path; an absent file reports found as false.
func ReadArbiterMarker(path string) (ArbiterMarker, bool, error) {
	var m ArbiterMarker
	found, err := readArbiterJSON(path, &m)
	if err != nil || !found {
		return ArbiterMarker{}, false, err
	}
	return m, true, nil
}

// RemoveArbiterMarker removes the marker at path; an absent one is not an error.
func RemoveArbiterMarker(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("loom: remove arbiter marker: %w", err)
	}
	return nil
}

// writeArbiterJSON creates path's directory and writes v there as indented JSON.
// It replaces the file whole, so a kill or a full disk mid-write leaves the prior record and never a torn one.
func writeArbiterJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("loom: encode arbiter record %q: %w", path, err)
	}
	if err := fsx.AtomicWriteBytes(path, append(data, '\n')); err != nil {
		return fmt.Errorf("loom: write arbiter record %q: %w", path, err)
	}
	return nil
}

// readArbiterJSON decodes the JSON file at path into v; an absent file reports found as false.
func readArbiterJSON(path string, v any) (found bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("loom: read arbiter record %q: %w", path, err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return false, fmt.Errorf("loom: parse arbiter record %q: %w", path, err)
	}
	return true, nil
}
