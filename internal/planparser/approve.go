// approve.go implements SetApproved, a plan-format write path of this package.
// The write must live here, not in any caller,
// because the Planparser Sole-Parser Invariant reserves every plan-format write,
// the same way it reserves every plan-format read, to this one package.

package planparser

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// approvedLinePrefix is the exact prefix of the frontmatter's `approved:` line.
const approvedLinePrefix = "approved:"

// SetApproved sets the `approved:` frontmatter key of the plan overview in planDir to true.
// It leaves every other byte of the file untouched: the remaining frontmatter keys, their order, the "---" fences,
// the framing paragraph, the Card Index, and every plan-level body section.
// It is idempotent: an overview already carrying `approved: true` is a successful no-op that stays byte-identical.
// A frontmatter block with no `approved:` key gets `approved: true` inserted.
func SetApproved(planDir string) error {
	overviewPath := filepath.Join(planDir, overviewFileName)

	data, err := os.ReadFile(overviewPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("planparser: plan overview not found: %s", overviewPath)
		}
		return fmt.Errorf("planparser: read plan overview %s: %w", overviewPath, err)
	}

	fmBlock, body, found, err := splitFrontmatter(string(data))
	if err != nil {
		return fmt.Errorf("planparser: plan overview %s: %w", overviewPath, err)
	}
	if !found {
		return fmt.Errorf("planparser: plan overview %s: missing required frontmatter", overviewPath)
	}

	newBlock, changed := setApprovedLine(fmBlock)
	if !changed {
		return nil
	}

	newContent := "---\n" + newBlock + "\n---\n" + body
	if err := os.WriteFile(overviewPath, []byte(newContent), 0o644); err != nil {
		return fmt.Errorf("planparser: write plan overview %s: %w", overviewPath, err)
	}

	return nil
}

// IdentityText returns overview, a 00-overview.md's bytes, without the frontmatter's `approved:` line, the one line an approval writes.
// Two overviews that differ only in that line, including an overview an approval inserted it into, return equal bytes, so an approval never changes an overview's identity.
// Every other byte stays, so an edit anywhere else changes the text.
// An overview with no frontmatter block, or an unterminated one, is returned unchanged.
// It is a pure function of overview.
func IdentityText(overview []byte) []byte {
	text := string(overview)
	_, body, found, err := splitFrontmatter(text)
	if err != nil || !found {
		return overview
	}
	prefix := text[:len(text)-len(body)]

	lines := strings.Split(prefix, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if !strings.HasPrefix(line, approvedLinePrefix) {
			kept = append(kept, line)
		}
	}
	return []byte(strings.Join(kept, "\n") + body)
}

// setApprovedLine rewrites block's approved: line to "approved: true",
// inserting that line at the end of the block when none is present.
// It reports whether it made any change.
func setApprovedLine(block string) (newBlock string, changed bool) {
	lines := strings.Split(block, "\n")

	for i, line := range lines {
		if !strings.HasPrefix(line, approvedLinePrefix) {
			continue
		}
		if strings.TrimSpace(line) == "approved: true" {
			return block, false
		}
		lines[i] = "approved: true"
		return strings.Join(lines, "\n"), true
	}

	lines = append(lines, "approved: true")
	return strings.Join(lines, "\n"), true
}
