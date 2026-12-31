// Package audittask holds what the verbs that file an audit share.
// An audit is one darn task.
// Its writer reads what computed figures point at and commits a report of proposals.
// The package renders such a task's body from its stencil, gives its board fields, and files and releases it.
package audittask

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

const (
	// ResearchIndexRel is the worktree-relative index that lists every research report, the audits' reports included.
	ResearchIndexRel = "docs/research/README.md"

	// StampLayout is the form of the UTC time that ends an audit's slug: the end of what the audit covers.
	StampLayout = "20060102-150405"

	// Profile is the run profile of an audit task, the darn profile for studies that end in a committed report.
	Profile = runprofile.ResearchProfile

	// Writer is the model-spec of an audit task's darn writer.
	// The writer judges transcripts and routes proposals, work a weaker model turns into board noise.
	Writer = "opus"

	// Label is the type label of an audit task.
	Label = "research"

	// ReadCap is the most moments an audit's writer reads, unless the audit needs more to reach all it is to read.
	ReadCap = 12
)

// Task is one audit task: what the board shows of it, and the body its writer works from.
type Task struct {
	Slug  string
	Title string
	Brief string
	Body  string
}

// Slug returns the slug of the audit that opens with prefix and covers what happened up to until.
func Slug(prefix string, until time.Time) string {
	return prefix + until.UTC().Format(StampLayout)
}

// Body renders the board body of an audit task from the stencil named name under stencilsDir, its fragments included.
// indexSection is the section of the research index that lists the audit's report.
// readCap is the most moments the writer reads, a whole number above zero.
// values fills the stencil's own markers.
func Body(stencilsDir, name, indexSection string, readCap int, values map[string]string) (string, error) {
	template, err := stencilstore.ReadForEngine(stencilsDir, "", name)
	if err != nil {
		return "", err
	}
	filled := maps.Clone(values)
	filled["research_index"] = ResearchIndexRel
	filled["index_section"] = indexSection
	filled["read_cap"] = strconv.Itoa(readCap)
	body, err := stencil.Fill(template, filled)
	if err != nil {
		return "", fmt.Errorf("render stencil %q: %w", name, err)
	}
	return strings.TrimSpace(stencil.StripLeadingComment(string(body))) + "\n", nil
}

// Fields returns the board fields of the task:
// a darn task on Profile whose run settings put the writer on Writer.
func (t Task) Fields() map[string]any {
	return map[string]any{
		"slug":         t.Slug,
		"title":        t.Title,
		"brief":        t.Brief,
		"kind":         boardengine.KindTask,
		"recipe":       shedrun.RecipeDarn,
		"profile":      Profile,
		"labels":       []string{Label},
		"body":         t.Body,
		"run_settings": map[string]any{"darn": map[string]any{"writer": Writer}},
	}
}
