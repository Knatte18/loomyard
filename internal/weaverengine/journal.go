// journal.go names the files each Weaver strand writes, and appends the run journal.
// An attempt's report path and a fixer's reply path fix the strand's identity on disk before it spawns.

package weaverengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/runplan"
)

// AttemptReportPath returns the report file of one batch attempt, <reportsDir>/NN-<slug>-a<attempt>.yaml.
// It is unique to the batch and the attempt number, so every attempt's strand has its own output file.
func AttemptReportPath(reportsDir string, number int, slug string, attempt int) string {
	base := runplan.ReportFileName(number, slug)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	return filepath.Join(reportsDir, fmt.Sprintf("%s-a%d%s", stem, attempt, filepath.Ext(base)))
}

// FixerReplyPath returns the reply file of verify fixer number fixer, <reportsDir>/fix-<n>.md.
// It is the fixer's only output file.
func FixerReplyPath(reportsDir string, fixer int) string {
	return filepath.Join(reportsDir, fmt.Sprintf("fix-%d.md", fixer))
}

// journalReadsLabel opens the list of files and spans a journal entry carries.
const journalReadsLabel = "Reads:"

// JournalEntry returns the journal text of one attempt's report, which opens with the report's journal.
// A `signature change:` line follows for each target built with another signature than its card declared,
// so a later batch builds against what was built.
// When the report lists reads, a `Reads:` list follows, with one bullet per file or span and what it holds.
// A later batch reads a listed span directly instead of searching for it and reading whole files again.
func JournalEntry(report runplan.Report) string {
	var blocks []string
	if text := strings.TrimRight(report.Journal, "\n"); text != "" {
		blocks = append(blocks, text)
	}
	if len(report.SignatureChanges) > 0 {
		lines := make([]string, len(report.SignatureChanges))
		for i, change := range report.SignatureChanges {
			lines[i] = "signature change: " + signatureChangeText(change)
		}
		blocks = append(blocks, strings.Join(lines, "\n"))
	}
	if len(report.Reads) > 0 {
		lines := []string{journalReadsLabel}
		for _, read := range report.Reads {
			span := "`" + oneLine(read.Path) + "`"
			if read.Lines != "" {
				span += " lines " + oneLine(read.Lines)
			}
			lines = append(lines, fmt.Sprintf("- %s: %s", span, oneLine(read.Holds)))
		}
		blocks = append(blocks, strings.Join(lines, "\n"))
	}
	return strings.Join(blocks, "\n\n")
}

// signatureChangeText renders change as `<target>: <declared> -> <built> (<reason>)`, each field on one line.
func signatureChangeText(change runplan.ReportSignatureChange) string {
	return fmt.Sprintf("%s: %s -> %s (%s)", oneLine(change.Target), oneLine(change.Declared), oneLine(change.Built), oneLine(change.Reason))
}

// oneLine joins the words of value with single spaces,
// so a multi-line value cannot write a line of its own into the journal, such as a batch heading.
func oneLine(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

// JournalHeading returns the journal heading of one attempt of batch, `## Batch <NN-slug>, attempt <n>`.
func JournalHeading(batch string, attempt int) string {
	return fmt.Sprintf("## Batch %s, attempt %d", batch, attempt)
}

// AppendJournal appends heading and text to the journal at path, creating the file.
// It does nothing when the file already holds the heading as a line.
// Recording a report again after a crash therefore adds no second entry.
// An empty text appends the heading alone.
// It writes through a temp file and a rename, so a crash never leaves half an entry.
func AppendJournal(path, heading, text string) error {
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("weaver: read journal %s: %w", path, err)
	}
	for _, line := range strings.Split(string(existing), "\n") {
		if line == heading {
			return nil
		}
	}

	entry := heading + "\n"
	if text != "" {
		entry += "\n" + strings.TrimRight(text, "\n") + "\n"
	}
	content := string(existing)
	if content != "" {
		if !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		content += "\n"
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("weaver: create journal dir %s: %w", dir, err)
	}
	if err := runplan.WriteFileAtomic(dir, path, []byte(content+entry)); err != nil {
		return fmt.Errorf("weaver: write journal %s: %w", path, err)
	}
	return nil
}
