// passagereader_test.go pins what the production passage reader hands a launch from a heddle store.

package main

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReadStandingPassages_SplitsPromptAndFileEntries(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	boltDir := t.TempDir()
	store := heddleengine.Store{Entries: []heddleengine.Entry{
		{Slug: "stand-in-prompt", Text: "the prompt rule", Order: 1, Targets: []string{"claude-prompt"}},
		{Slug: "stand-in-file", Text: "the file rule", Order: 2, Targets: []string{"claude-file"}},
	}}
	if err := heddleengine.Save(boltDir, store); err != nil {
		t.Fatalf("Save() error: %v", err)
	}

	standing, err := readStandingPassages(boltDir, "claude", "writer")
	if err != nil {
		t.Fatalf("readStandingPassages() error: %v", err)
	}

	prompt := shuttleengine.Passage{Slug: "stand-in-prompt", Text: "the prompt rule", Engine: "claude"}
	file := shuttleengine.Passage{Slug: "stand-in-file", Text: "the file rule", Engine: "claude"}
	if !slices.Contains(standing.Passages, prompt) || slices.Contains(standing.Passages, file) {
		t.Errorf("Passages = %+v; want %+v and not %+v", standing.Passages, prompt, file)
	}
	if !slices.Contains(standing.FileEntries, file) || slices.Contains(standing.FileEntries, prompt) {
		t.Errorf("FileEntries = %+v; want %+v and not %+v", standing.FileEntries, file, prompt)
	}
}
