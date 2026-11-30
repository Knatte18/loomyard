// summary.go implements webster's write-side helpers over the final-summary artifact:
// archiving a stale artifact and appending sections to it.
// The artifact's read contract, its path and its parse, lives in internal/summaryparser, the sole owner of that shape.

package websterengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

// ArchiveStaleSummary renames websterDir's final-summary artifact to summary-<UTC compact timestamp>.md.
// It preserves the artifact rather than deleting it.
// It returns ("", nil) when the artifact is absent.
// A collision within the same clock-second appends a numeric suffix.
func ArchiveStaleSummary(websterDir string, now func() time.Time) (archivedTo string, err error) {
	path := summaryparser.Path(websterDir)

	if _, statErr := os.Stat(path); statErr != nil {
		if os.IsNotExist(statErr) {
			return "", nil
		}
		return "", fmt.Errorf("webster: stat summary file %s: %w", path, statErr)
	}

	stamp := now().UTC().Format(archiveTimestampFormat)
	target, err := firstFreeArchivePath(func(suffix string) string {
		return filepath.Join(websterDir, fmt.Sprintf("summary-%s%s.md", stamp, suffix))
	})
	if err != nil {
		return "", fmt.Errorf("webster: find archive target for summary file %s: %w", path, err)
	}

	if err := os.Rename(path, target); err != nil {
		return "", fmt.Errorf("webster: archive stale summary file %s: %w", path, err)
	}
	return target, nil
}

// AppendIntegrationTriage appends a section listing what the verify gate passed on rerun.
// flaky holds the failing test and package identities;
// commandLogs holds the first-run logs of verify command failures that named no failing test.
// It is a no-op when both are empty.
func AppendIntegrationTriage(websterDir string, flaky, commandLogs []string) error {
	if len(flaky) == 0 && len(commandLogs) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("\n\n## Integration suite triage\n\nThe `final` gate failed, but webster's triage did not attribute the failure to this run.\n")
	writeTriageList(&b, "Flaky (passed on rerun)", flaky)
	writeTriageList(&b, "Verify command failed naming no failing test (passed on rerun), first run's log", commandLogs)
	return appendToSummary(websterDir, "integration triage", b.String())
}

// AppendAuditWarnings appends an "Audit warnings" section listing the findings recorded as warnings.
// It lists one bullet per warning, in the order given.
// It is a no-op when warnings is empty.
func AppendAuditWarnings(websterDir string, warnings []string) error {
	if len(warnings) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("\n\n## Audit warnings\n\nThese findings (fork-audit policy findings, and drift about a later card) were recorded as warnings and did not stop the run.\n\n")
	for _, w := range warnings {
		fmt.Fprintf(&b, "- %s\n", w)
	}
	return appendToSummary(websterDir, "audit warnings", b.String())
}

// AppendBatchGateFailures appends a "Batch gates red on unrelated failures" section.
// It lists every batch gate red on unrelated failures that any attempt of a batch reported, whatever the batch's status.
// Each gate is one bullet, in the order of batches and then oldest first.
// Unrelated failures are those an attempt judged its cards did not cause, and the section names each one.
// An attempt can end done over such a gate, so the section keeps it visible in the run's summary.
// It is a no-op when no batch has one.
func AppendBatchGateFailures(websterDir string, batches []batcher.Batch, st *State) error {
	var b strings.Builder
	for _, batch := range batches {
		number, slug := runplan.BatchIdentity(batch)
		for _, gate := range recordedBatchGates(st.Batches[number]) {
			fmt.Fprintf(&b, "- `%02d-%s`: %s\n", number, slug, unrelatedFailuresText(gate.Unrelated))
		}
	}
	if b.Len() == 0 {
		return nil
	}
	section := "\n\n## Batch gates red on unrelated failures\n\nAn attempt of each batch below judged that its cards did not cause these failures of its batch gate.\n\n" + b.String()
	return appendToSummary(websterDir, "batch gate failures", section)
}

// AppendBackgroundShells appends a "Background shells at the run's end" section.
// It lists the shells still outstanding when Master's run ended, one bullet each in the order given.
// Each bullet carries the shell's label, signal and time outstanding.
// It is a no-op when shells is empty.
func AppendBackgroundShells(websterDir string, shells []shuttleengine.EndedShell) error {
	if len(shells) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("\n\n## Background shells at the run's end\n\nMaster's run ended while these background shells were still outstanding, and the run never read their results.\n\n")
	for _, shell := range shells {
		fmt.Fprintf(&b, "- `%s` (%s signal, outstanding %s)\n", shell.Label, shell.Signal, shell.Outstanding.Round(time.Second))
	}
	return appendToSummary(websterDir, "background shells", b.String())
}

// appendRebaselineWarning appends warning to the summary as its "Plan rebaselined" section.
// It keeps the summary that a step's Done points at naming the rebaseline the run began with.
// An empty warning appends nothing.
func appendRebaselineWarning(websterDir, warning string) error {
	if warning == "" {
		return nil
	}
	return appendToSummary(websterDir, "plan rebaselined", "\n\n## Plan rebaselined\n\n"+warning+"\n")
}

// writeTriageList writes one titled sub-list of identities, or nothing when ids is empty.
func writeTriageList(b *strings.Builder, title string, ids []string) {
	if len(ids) == 0 {
		return
	}
	fmt.Fprintf(b, "\n%s:\n\n", title)
	for _, id := range ids {
		fmt.Fprintf(b, "- `%s`\n", id)
	}
}

// appendToSummary appends section to the final-summary artifact; what names the section in errors.
func appendToSummary(websterDir, what, section string) error {
	path := summaryparser.Path(websterDir)

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("webster: append %s to summary file %s: %w", what, path, err)
	}
	defer f.Close()

	if _, err := f.WriteString(section); err != nil {
		return fmt.Errorf("webster: append %s to summary file %s: %w", what, path, err)
	}
	return nil
}
