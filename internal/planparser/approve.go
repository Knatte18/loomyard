// approve.go reads and writes the approval of a plan.
// The approval is a record beside the plan directory, tied to the content of the plan it approves.
// Nothing written in the plan itself approves it.

package planparser

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// approvedLinePrefix is the exact prefix of the frontmatter's `approved:` line.
const approvedLinePrefix = "approved:"

// approvalSuffix follows the plan directory's name in the approval record's.
const approvalSuffix = "-approval.yaml"

// approval is the record of a plan's approval.
type approval struct {
	// Digest identifies the content of the approved plan.
	Digest string `yaml:"digest"`
}

// ApprovalRel returns the worktree-relative path of the approval record, `_lym/plan-approval.yaml`.
// The path is forward-slash on every OS.
func ApprovalRel() string {
	return PlanDirRel() + approvalSuffix
}

// ApprovalPath returns the path of the approval record of the plan in planDir.
func ApprovalPath(planDir string) string {
	return filepath.Clean(planDir) + approvalSuffix
}

// RecordApproval approves the plan in planDir as it now stands.
// A later change of the overview or a card ends the approval.
func RecordApproval(planDir string) error {
	plan, err := parseForApproval(planDir)
	if err != nil {
		return err
	}
	data, err := yaml.Marshal(approval{Digest: approvalDigest(plan)})
	if err != nil {
		return fmt.Errorf("planparser: encode the plan approval: %w", err)
	}
	if err := fsx.AtomicWriteInExistingDir(ApprovalPath(planDir), data, 0o644); err != nil {
		return fmt.Errorf("planparser: write the plan approval: %w", err)
	}
	return nil
}

// KeepApproval runs rewrite, a change of the plan in planDir that needs no new review.
// A plan that was approved before it is approved after it too, also when rewrite fails partway.
func KeepApproval(planDir string, rewrite func() error) error {
	plan, err := parseForApproval(planDir)
	approved := err == nil && plan.Approved
	rewriteErr := rewrite()
	if !approved {
		return rewriteErr
	}
	return errors.Join(rewriteErr, RecordApproval(planDir))
}

// CarryFlag approves the plan in planDir when its overview holds `approved: true` and it has no approval record.
// That flag is how an earlier build marked an approved plan.
// A plan that is absent or does not parse stays unapproved.
func CarryFlag(planDir string) error {
	if _, err := os.Lstat(ApprovalPath(planDir)); err == nil {
		return nil
	}
	plan, err := parseForApproval(planDir)
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return err
	}
	if err != nil || !plan.flagged {
		return nil
	}
	return RecordApproval(planDir)
}

// Approved reports whether the plan in planDir is approved.
func Approved(planDir string) (bool, error) {
	plan, err := parseForApproval(planDir)
	if err != nil {
		return false, err
	}
	return plan.Approved, nil
}

// ApprovedOrFlagged reports whether the plan in planDir is approved.
// A plan with no approval record also counts when its overview holds `approved: true`.
// An earlier build marked an approved plan that way.
// It changes nothing.
func ApprovedOrFlagged(planDir string) (bool, error) {
	plan, err := parseForApproval(planDir)
	if err != nil {
		return false, err
	}
	if plan.Approved {
		return true, nil
	}
	_, err = os.Lstat(ApprovalPath(planDir))
	if errors.Is(err, fs.ErrNotExist) {
		return plan.flagged, nil
	}
	if err != nil {
		return false, fmt.Errorf("planparser: look at the plan approval: %w", err)
	}
	return false, nil
}

// parseForApproval parses the plan in planDir for its approval, which no plan language changes.
func parseForApproval(planDir string) (*Plan, error) {
	return ParsePlan(langtable.HubWithLanguages, planDir)
}

// approvalHolds reports whether the approval record beside planDir approves the content of plan.
// A record that does not decode approves nothing.
func approvalHolds(planDir string, plan *Plan) (bool, error) {
	data, err := os.ReadFile(ApprovalPath(planDir))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("planparser: read the plan approval: %w", err)
	}
	var record approval
	if err := yaml.Unmarshal(data, &record); err != nil {
		return false, nil
	}
	return record.Digest == approvalDigest(plan), nil
}

// approvalDigest returns the digest of plan's overview and cards.
// The overview's `approved:` line has no part in it.
func approvalDigest(plan *Plan) string {
	hash := sha256.New()
	add := func(name, text string) { fmt.Fprintf(hash, "%s %d\n%s", name, len(text), text) }
	add(overviewFileName, string(IdentityText([]byte(plan.OverviewText))))
	for _, card := range plan.Cards {
		add(cardFileName(card.Number, card.Slug), card.Text)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// IdentityText returns overview, the bytes of a plan overview, without the frontmatter's `approved:` line.
// Two overviews that differ only in that line, or in whether they have it, return equal bytes.
// An overview with no frontmatter block, or an unterminated one, is returned unchanged.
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
