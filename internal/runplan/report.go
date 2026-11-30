// report.go defines the batch report contract: the minimal YAML a batch's attempt writes as its final action.
// It also holds the strict parser that reads a report back.
// A report holds the attempt's status, its head SHA and its glyph renames.
// It also holds any step it needs its parent to take, and the result of its batch gate.
// It may hold a journal of what the batch did and a list of the files and spans its cards needed.
// ParseReport fails only on shape violations of Status, HeadSHA, Need, Renames and BatchGate,
// and it drops an incomplete Reads entry.

package runplan

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// The three legal Report.Status values.
// NEEDS_PARENT marks a batch stopped on a step only the run's parent can take.
// No recovery strand could take such a step either.
const (
	ReportStatusOK          = "OK"
	ReportStatusFailed      = "FAILED"
	ReportStatusNeedsParent = "NEEDS_PARENT"
)

// The two legal ReportBatchGate.Result values.
const (
	BatchGateResultPassed = "passed"
	BatchGateResultFailed = "failed"
)

// Report is a batch's return contract.
// It is the in-memory form of the per-batch report YAML file the batch's attempt writes as its final action.
type Report struct {
	// Status is one of ReportStatusOK, ReportStatusFailed or ReportStatusNeedsParent.
	Status string `yaml:"status"`
	// HeadSHA is the commit SHA the attempt left the worktree at.
	HeadSHA string `yaml:"head_sha"`
	// Need names the one step only the parent can take; it is required with ReportStatusNeedsParent and refused otherwise.
	Need string `yaml:"need,omitempty"`
	// Renames lists every glyph the batch renamed, so a later card still naming the old glyph is rewritten to the new one.
	Renames []ReportRename `yaml:"renames,omitempty"`
	// BatchGate is the result of the batch gate the attempt ran after its last card;
	// nil when the attempt reports none, as one that stopped before the gate does.
	BatchGate *ReportBatchGate `yaml:"batch_gate,omitempty"`
	// Journal is the attempt's own account of what the batch did, for the run's journal.
	// It is optional: an implementer that keeps no journal leaves it empty.
	Journal string `yaml:"journal,omitempty"`
	// Reads lists the files and spans the attempt found its cards needed, so a later batch reads them directly.
	// It is optional, as Journal is.
	Reads []ReportRead `yaml:"reads,omitempty"`
}

// ReportRead is one file, or one span of it, that a batch found its cards needed.
type ReportRead struct {
	// Path is the file, worktree-relative.
	Path string `yaml:"path" json:"path"`
	// Lines is the span, such as `120-180`; empty means the whole file.
	Lines string `yaml:"lines,omitempty" json:"lines,omitempty"`
	// Holds is one line on what the span holds.
	Holds string `yaml:"holds" json:"holds"`
}

// ReportBatchGate is the result of a batch's own gate run.
// A batch may report OK over a failed gate when it judged that its cards caused none of the failures,
// so the failures it judged so are named here, and the run's records keep that batch apart from one whose gate passed.
type ReportBatchGate struct {
	// Result is BatchGateResultPassed or BatchGateResultFailed.
	Result string `yaml:"result" json:"result"`
	// Unrelated names, one line each, every failure of a failed gate that the attempt judged its cards did not cause.
	Unrelated []string `yaml:"unrelated,omitempty" json:"unrelated,omitempty"`
}

// RedOnUnrelated reports whether the gate failed on failures the batch judged its cards did not cause.
// A nil gate did not.
func (g *ReportBatchGate) RedOnUnrelated() bool {
	return g != nil && g.Result == BatchGateResultFailed && len(g.Unrelated) > 0
}

// ReportRename is one glyph rename a batch reports.
// It names the glyph before the batch, the glyph that replaced it, and why the attempt could not keep the plan's name.
type ReportRename struct {
	Old    string `yaml:"old" json:"old"`
	New    string `yaml:"new" json:"new"`
	Reason string `yaml:"reason" json:"reason"`
}

// ReportFileName returns the per-batch report file's name, "NN-<slug>.yaml".
func ReportFileName(number int, slug string) string {
	return fmt.Sprintf("%02d-%s.yaml", number, slug)
}

// ParseReport reads and strictly decodes the batch report YAML file at path, then validates its fields.
// Status must be one of the three legal values; head_sha must be non-empty.
// need must be non-empty exactly when status is ReportStatusNeedsParent.
// Each renames entry must name two different, non-empty glyphs.
// A batch_gate's result must be passed or failed, and each of its unrelated entries non-empty.
// Only a failed gate lists unrelated failures, and an OK report with a failed gate must list at least one.
// Each violation is returned as its own distinct wrapped error.
// A reads entry without a non-empty path and holds is dropped from the result.
// The list is only advice, so such an entry does not fail the report.
func ParseReport(path string) (*Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("runplan: read report %s: %w", path, err)
	}

	var r Report
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("runplan: report %s: %w", path, err)
	}

	if err := validateReportFields(path, r); err != nil {
		return nil, err
	}
	r.Reads = slices.DeleteFunc(r.Reads, func(read ReportRead) bool {
		return strings.TrimSpace(read.Path) == "" || strings.TrimSpace(read.Holds) == ""
	})

	return &r, nil
}

// validateReportFields checks the status, head_sha, need, renames and batch_gate fields of a decoded report.
func validateReportFields(path string, r Report) error {
	switch r.Status {
	case ReportStatusOK, ReportStatusFailed, ReportStatusNeedsParent:
	default:
		return fmt.Errorf("runplan: report %s: unrecognized status %q; want %q, %q or %q", path, r.Status, ReportStatusOK, ReportStatusFailed, ReportStatusNeedsParent)
	}

	if strings.TrimSpace(r.HeadSHA) == "" {
		return fmt.Errorf("runplan: report %s: missing required field %q", path, "head_sha")
	}

	hasNeed := strings.TrimSpace(r.Need) != ""
	if r.Status == ReportStatusNeedsParent && !hasNeed {
		return fmt.Errorf("runplan: report %s: status %q requires a non-empty %q naming the step only the parent can take", path, r.Status, "need")
	}
	if r.Status != ReportStatusNeedsParent && hasNeed {
		return fmt.Errorf("runplan: report %s: %q is allowed only with status %q, not %q", path, "need", ReportStatusNeedsParent, r.Status)
	}

	for i, rn := range r.Renames {
		if strings.TrimSpace(rn.Old) == "" || strings.TrimSpace(rn.New) == "" {
			return fmt.Errorf("runplan: report %s: renames entry %d needs %q and %q", path, i+1, "old", "new")
		}
		if rn.Old == rn.New {
			return fmt.Errorf("runplan: report %s: renames entry %d names %q as both its old and its new glyph", path, i+1, rn.Old)
		}
	}

	if r.BatchGate != nil {
		return validateBatchGate(path, r.Status, *r.BatchGate)
	}
	return nil
}

// validateBatchGate checks a report's batch_gate against the report's status.
// An OK report whose gate failed must name the failures its cards did not cause:
// those are the only failures a batch may report OK over.
func validateBatchGate(path, status string, gate ReportBatchGate) error {
	switch gate.Result {
	case BatchGateResultPassed, BatchGateResultFailed:
	default:
		return fmt.Errorf("runplan: report %s: unrecognized %s %q; want %q or %q", path, "batch_gate.result", gate.Result, BatchGateResultPassed, BatchGateResultFailed)
	}
	for i, failure := range gate.Unrelated {
		if strings.TrimSpace(failure) == "" {
			return fmt.Errorf("runplan: report %s: %s entry %d is empty", path, "batch_gate.unrelated", i+1)
		}
	}
	if gate.Result == BatchGateResultPassed && len(gate.Unrelated) > 0 {
		return fmt.Errorf("runplan: report %s: %q is allowed only with a %q batch gate", path, "batch_gate.unrelated", BatchGateResultFailed)
	}
	if status == ReportStatusOK && gate.Result == BatchGateResultFailed && len(gate.Unrelated) == 0 {
		return fmt.Errorf("runplan: report %s: status %q with a %q batch gate requires %q naming each failure the batch's cards did not cause", path, status, BatchGateResultFailed, "batch_gate.unrelated")
	}
	return nil
}

// WriteReport serializes r to path, the per-batch report file under the implementer's reports directory.
// The caller supplies path.
func WriteReport(path string, r *Report) error {
	data, err := yaml.Marshal(r)
	if err != nil {
		return fmt.Errorf("runplan: marshal report for %s: %w", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("runplan: write report %s: %w", path, err)
	}
	return nil
}
