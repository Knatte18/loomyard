// formatted.go keeps the formatted-trees record: each tree a behaviour-keeping rewrite made, beside the tree before it.

package sourceformat

import (
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

// formattedFileName is the formatted-trees record's file name in a worktree's gate directory.
const formattedFileName = "formatted.json"

// formattedPairsKept is how many pairs the record keeps: those written last.
const formattedPairsKept = 50

// formattedPair is one rewrite's commit: the tree before it and the tree it made.
type formattedPair struct {
	From    string    `json:"from"`
	To      string    `json:"to"`
	Written time.Time `json:"written"`
}

// formattedRecord is the formatted-trees record.
type formattedRecord struct {
	Pairs []formattedPair `json:"pairs"`
}

// RecordFormatted adds to the record in gateDir that a behaviour-keeping rewrite alone turned the tree from into to.
// Formatting is one such rewrite, and a removal of unused imports whose result still builds is another.
// The record keeps only a bounded number of pairs: those written last.
func RecordFormatted(gateDir, from, to string, now time.Time) error {
	if err := os.MkdirAll(gateDir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(gateDir, formattedFileName)
	return state.UpdateJSON(path, path+".lock", func(record formattedRecord, _ bool) (formattedRecord, error) {
		record.Pairs = append(record.Pairs, formattedPair{From: from, To: to, Written: now})
		if excess := len(record.Pairs) - formattedPairsKept; excess > 0 {
			record.Pairs = record.Pairs[excess:]
		}
		return record, nil
	})
}

// TreesFormattedInto returns every tree that behaviour-keeping rewrites alone turned into tree, nearest first.
// It reads the record in gateDir and follows any number of rewrites back.
// An absent record holds none, and an unreadable or malformed one is logged and holds none.
func TreesFormattedInto(gateDir, tree string) []string {
	path := filepath.Join(gateDir, formattedFileName)
	record, _, err := state.ReadJSON[formattedRecord](path, path+".lock")
	if err != nil {
		logger.Warn("sourceformat: could not read the formatted-trees record; it carries no pass", "path", path, "cause", err)
		return nil
	}
	var from []string
	next := []string{tree}
	for len(next) > 0 {
		current := next[0]
		next = next[1:]
		for _, pair := range record.Pairs {
			if pair.To != current || pair.From == tree || slices.Contains(from, pair.From) {
				continue
			}
			from = append(from, pair.From)
			next = append(next, pair.From)
		}
	}
	return from
}
