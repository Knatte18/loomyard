// arbiter.go declares what only an arbiter's attempt holds:
// the role name, the verdict file and its rulings, the envelope and the overridden mark.
// It also parses an attempt directory as it sits in a git tree, and drafts the hub events of a settled stop.

package loomengine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// ArbiterRole is the agent-name role of an arbiter strand; a second arbiter of a run takes the numbered form.
const ArbiterRole = "arbiter"

// ArbiterVerdictResume and ArbiterVerdictHandOn are the two verdict words an arbiter writes.
const (
	ArbiterVerdictResume = sheddriver.ResumeVerdict
	ArbiterVerdictHandOn = "hand-on"
)

// arbiterOverriddenMark is the overridden mark's file name in an attempt directory.
const arbiterOverriddenMark = "overridden"

// IsArbiterStrand reports whether name is a valid agent name whose role is the arbiter role, plain or numbered.
func IsArbiterStrand(name string) bool {
	parsed, err := agentname.Parse(name)
	return err == nil && agentname.MatchesRole(parsed.Role, ArbiterRole)
}

// SettleEventDraft returns the hub event of a stop-settling verb's call on the run slug, with what it did and why.
// A call from an arbiter strand is a call the arbiter takes on its own:
// its actor is ArbiterRole and its class hubevents.ClassLymSettle.
// Any other call's actor is the one the environment names, and it carries no class.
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

// ArbiterRecord is one attempt directory's parsed content.
// Verdict is nil when the directory holds no verdict.yaml.
type ArbiterRecord struct {
	Attempt sheddriver.Attempt
	Verdict *ArbiterVerdict
	Applied bool
}

// ParseArbiterAttemptDir parses an attempt directory's files, keyed by file name, as they sit in a git tree.
// An unknown key in attempt.json or verdict.yaml is ignored, and the verdict is not validated.
func ParseArbiterAttemptDir(files map[string][]byte) (ArbiterRecord, error) {
	var record ArbiterRecord
	attemptData, ok := files[sheddriver.AttemptFileName]
	if !ok {
		return ArbiterRecord{}, fmt.Errorf("loom: arbiter attempt directory has no %s", sheddriver.AttemptFileName)
	}
	if err := json.Unmarshal(attemptData, &record.Attempt); err != nil {
		return ArbiterRecord{}, fmt.Errorf("loom: parse arbiter %s: %w", sheddriver.AttemptFileName, err)
	}
	if verdictData, ok := files[sheddriver.AttemptVerdictFileName]; ok {
		var verdict ArbiterVerdict
		if err := yaml.NewDecoder(bytes.NewReader(verdictData)).Decode(&verdict); err != nil {
			return ArbiterRecord{}, fmt.Errorf("loom: parse arbiter %s: %w", sheddriver.AttemptVerdictFileName, err)
		}
		record.Verdict = &verdict
	}
	_, record.Applied = files[sheddriver.AttemptAppliedMark]
	return record, nil
}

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

// ArbiterEnvelope is envelope.json, the validated result of an attempt.
// Cause is empty for the agent's own verdict and names the failure that caused a hand-on otherwise.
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

// MarkArbiterOverridden writes the overridden mark in the attempt directory dir.
// The mark records that the run's parent settled the attempt's stop itself while the arbiter judged it,
// so the attempt ends as a hand-on whatever verdict its arbiter leaves.
func MarkArbiterOverridden(dir string) error {
	return sheddriver.MarkAttempt(dir, arbiterOverriddenMark)
}

// ArbiterOverridden reports whether the attempt directory dir carries the overridden mark.
func ArbiterOverridden(dir string) (bool, error) {
	return sheddriver.AttemptMarked(dir, arbiterOverriddenMark)
}
