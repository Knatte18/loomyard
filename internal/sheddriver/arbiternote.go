// arbiternote.go defines the board note an arbiter's settle leaves for the driver to file.
// It also words what the run's parent is told when the filing fails.

package sheddriver

import (
	"fmt"
	"strings"
)

// ArbiterNote is a board note an arbiter's settle leaves for the driver to file.
type ArbiterNote struct {
	// Slug names the note's board entry, the same for every filing of one settle.
	Slug  string
	Title string
	Body  string
	// Label is the note's one type label; empty takes the filer's own.
	Label string
}

// FilingFailure returns what the run's parent is told when the note could not be filed for cause.
// The first entry names the failure and its way forward;
// the others carry the title and body that filing the note by hand needs.
func (n ArbiterNote) FilingFailure(cause error) []string {
	return []string{
		fmt.Sprintf("the board note %s of the arbiter's settle could not be filed: %v; way forward: file it with `lym board upsert`, kind note and one type label, then run `lym loom resume`", n.Slug, cause),
		"the note's title: " + n.Title,
		"the note's body:\n\n      " + strings.ReplaceAll(strings.TrimRight(n.Body, "\n"), "\n", "\n      "),
	}
}
