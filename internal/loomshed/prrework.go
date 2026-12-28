// prrework.go declares the disk layout of a run's earlier PR-Rework rounds and reads their plan committed at HEAD.
// round-<N>/ holds record.json and prior-generation/,
// and prior-generation/ holds plan/, weaver/ and reviews/<run_subdir>/.

package loomshed

import (
	"fmt"
	"io/fs"
	"path"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
)

const (
	reworkRoundPrefix = "round-"
	reworkRecordFile  = "record.json"

	// reworkPriorDir holds a round's archived generation: its plan, its run record and its reviews.
	reworkPriorDir = "prior-generation"
	// reworkPriorRunRecord is the slot of a round's archived run record.
	reworkPriorRunRecord = "weaver"

	// ReworkClassExempt and ReworkClassRequired are the two values of a round record's class field.
	ReworkClassExempt   = "exempt"
	ReworkClassRequired = "required"
)

// PRReworkDeps carries the paths and seams a PR-Rework round needs to read its earlier rounds.
// It also carries the seam that archives the run record.
type PRReworkDeps struct {
	// PlanDir is the absolute plan directory.
	PlanDir string
	// PlanDefault says which language a plan that names none is of.
	PlanDefault langtable.PlanDefault
	// ReworkDir is the absolute directory holding the round-<N> directories.
	ReworkDir string
	// ReworkDirRel is ReworkDir relative to the anchor, the form a committed-file read takes.
	ReworkDirRel string
	// ReviewsDir is the absolute root every review segment's run directory lives under.
	ReviewsDir string
	// AmendmentPath is the absolute plan amendment record; empty means the run has none to read.
	AmendmentPath string
	// ReadCommitted returns an anchor-relative file as committed at HEAD; found is false when HEAD has no such file.
	ReadCommitted func(anchorRel string) ([]byte, bool, error)
	// ArchiveRunRecord moves the durable run record into dest, so the next run starts fresh.
	ArchiveRunRecord func(dest string) error
}

// roundRecord is the on-disk form of a round's record.json.
// A record without Class is an archive's completion marker, which a round never committed.
type roundRecord struct {
	PRNumber   int    `json:"pr_number"`
	HeadSHA    string `json:"head_sha"`
	RejectedAt string `json:"rejected_at"`
	FirstCard  int    `json:"first_card"`
	Class      string `json:"class,omitempty"`
}

// ParseCommittedPlan parses the plan at planDir as committed at HEAD;
// readCommitted takes an anchor-relative path.
// The plan it returns is the generation a rework round archives:
// every card it carries was planned, built and committed before that round began.
// planDefault says which language a plan that names none is of.
// A plan file absent at HEAD is an error wrapping fs.ErrNotExist.
func ParseCommittedPlan(planDefault langtable.PlanDefault, planDir string, readCommitted func(anchorRel string) ([]byte, bool, error)) (*planparser.Plan, error) {
	return planparser.ParsePlanFrom(planDefault, planDir, func(name string) ([]byte, error) {
		rel := path.Join(planparser.PlanDirRel(), name)
		data, ok, err := readCommitted(rel)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("%s not committed at HEAD: %w", rel, fs.ErrNotExist)
		}
		return data, nil
	})
}

// NextReworkCardNumber returns the number a rework round's first new card takes:
// one past the highest card of the plan at planDir as committed at HEAD.
// readCommitted takes an anchor-relative path;
// a file absent at HEAD is an error wrapping fs.ErrNotExist.
func NextReworkCardNumber(planDir string, readCommitted func(anchorRel string) ([]byte, bool, error)) (int, error) {
	// Only the cards' numbers are read, which no plan language changes.
	committed, err := ParseCommittedPlan(langtable.HubWithLanguages, planDir, readCommitted)
	if err != nil {
		return 0, err
	}
	highest := 0
	for _, c := range committed.Cards {
		highest = max(highest, c.Number)
	}
	return highest + 1, nil
}
