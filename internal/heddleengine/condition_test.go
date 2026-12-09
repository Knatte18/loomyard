// condition_test.go drives the check of entries' conditions against a repository's answer to a glob.

package heddleengine

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestApplicable pins which entries a render keeps for a repository's answers.
// An entry with no condition, or with only a condition kind this binary does not know, is kept.
// An entry whose glob the repository tracks is kept, and one whose glob it does not track is dropped.
// An entry whose glob does not read is dropped with a warning naming it and the cause.
// An empty anchor names no repository, so every entry with a glob is dropped.
func TestApplicable(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	entries := []LayeredEntry{
		{Entry: Entry{Slug: "always"}},
		{Entry: Entry{Slug: "notebooks", When: &Condition{Tracks: "*.ipynb"}}},
		{Entry: Entry{Slug: "go-files", When: &Condition{Tracks: "*.go"}}},
		{Entry: Entry{Slug: "newer-kind", When: &Condition{Unknown: map[string]json.RawMessage{"branch": json.RawMessage(`"main"`)}}}},
		{Entry: Entry{Slug: "unreadable", When: &Condition{Tracks: "*.cs"}}},
	}
	answers := func(glob string) (bool, error) {
		switch glob {
		case "*.ipynb":
			return true, nil
		case "*.cs":
			return false, errors.New("git failed")
		}
		return false, nil
	}
	slugsOf := func(kept []LayeredEntry) string {
		var slugs []string
		for _, entry := range kept {
			slugs = append(slugs, entry.Slug)
		}
		return strings.Join(slugs, ",")
	}

	kept, warnings := applicable(entries, answers)
	if got, want := slugsOf(kept), "always,notebooks,newer-kind"; got != want {
		t.Errorf("applicable() kept %q; want %q", got, want)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], `"unreadable"`) || !strings.Contains(warnings[0], "git failed") {
		t.Errorf("applicable() warnings = %v; want one naming the unreadable entry and its cause", warnings)
	}

	kept, warnings = applicable(entries, trackQueryAt(""))
	if got, want := slugsOf(kept), "always,newer-kind"; got != want || len(warnings) != 0 {
		t.Errorf("applicable() at no anchor kept %q, warnings %v; want %q and none", got, warnings, want)
	}
}
