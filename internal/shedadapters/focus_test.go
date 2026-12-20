// focus_test.go covers readRoundFocus against the focus file the Bouncer writes.
// Its well-formed rows write through the writer and read through the reader.
// A divergence in filename, format or field set fails here instead of emptying the judge's targeting channel.

package shedadapters

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// assertFocus compares got against the wanted ExcludeLenses contents and DirectivePath.
// A nil and an empty slice compare equal: readRoundFocus's choice between them is not part of its contract.
func assertFocus(t *testing.T, got RoundFocus, wantExclude []string, wantDirective string) {
	t.Helper()
	if !stringSlicesEqual(got.ExcludeLenses, wantExclude) {
		t.Errorf("readRoundFocus() ExcludeLenses = %v; want %v", got.ExcludeLenses, wantExclude)
	}
	if got.DirectivePath != wantDirective {
		t.Errorf("readRoundFocus() DirectivePath = %q; want %q", got.DirectivePath, wantDirective)
	}
}

func stringSlicesEqual(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// writeFocusFile renders f through the Bouncer's own writer into round's focus path and returns that
// path. Every well-formed fixture in this package goes through the real writer rather than a hand-built string.
// A fixture can therefore never assert a shape the writer does not produce.
func writeFocusFile(t *testing.T, runDir string, round int, f focusFile) string {
	t.Helper()
	path := FocusPath(runDir, round)
	if err := writeFocus(path, f); err != nil {
		t.Fatalf("writeFocus(%s): %v", path, err)
	}
	return path
}

// TestReadRoundFocus_DirectivePathOnlyWhenTheFileSaysSomething drives the writer and the reader against one another.
// The directive path appears only when the file says something.
// A CONVERGED judge's mandatory but empty focus file carries no directive path.
// Handing the next round a document that asserts nothing is noise, not targeting.
// The round in the file's name is the round the directives are for, so reading another round must not find the file.
// A missing or broken file degrades to the zero directive, because a targeting hint must not retract a round.
//
//testtiming:keep pins the focus reader against the file the writer produces: the directive path only when the file says something, the exclude lenses, and the target round's filename
func TestReadRoundFocus_DirectivePathOnlyWhenTheFileSaysSomething(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		file focusFile
		// writeAt is the round whose path file is written to; zero writes to the file's own round.
		writeAt int
		// readRound is the round read; zero reads the round written to.
		readRound int
		// raw, when non-empty, replaces the written file with that text.
		raw string
		// directoryAtPath replaces the written file with a directory, which fails the read even for a privileged process.
		directoryAtPath bool
		wantExclude     []string
		wantHydrated    bool
	}{
		{
			name: "EmptyListsAndNoProse",
			file: focusFile{Round: 1, ExcludeLenses: []string{}, Focus: []string{}},
		},
		{
			name:         "FocusDirectiveOnly",
			file:         focusFile{Round: 1, Focus: []string{"look at the card index"}},
			wantHydrated: true,
		},
		{
			name:         "ProseOnly",
			file:         focusFile{Round: 1, Prose: "the plan grew a scope the record does not license"},
			wantHydrated: true,
		},
		{
			name:        "ExcludeLensesAloneIsNotADirectiveToRead",
			file:        focusFile{Round: 1, ExcludeLenses: []string{"lens: with a colon and a space"}},
			wantExclude: []string{"lens: with a colon and a space"},
		},
		{
			name: "ExcludeLensesFocusAndProseTogether",
			file: focusFile{
				Round:         3,
				ExcludeLenses: []string{"lensA", "lensB"},
				Focus:         []string{"check the relocation candidate in the Auto-mode assumptions section"},
				Prose:         "Seed round: nothing has been reviewed yet.",
			},
			wantExclude:  []string{"lensA", "lensB"},
			wantHydrated: true,
		},
		{
			name:      "AnotherRoundsFileIsNotFound",
			file:      focusFile{Round: 3, ExcludeLenses: []string{"lensA"}, Focus: []string{"a directive"}},
			readRound: 4,
		},
		{
			name:    "FrontmatterRoundDisagreeingWithTheFilenameDegrades",
			file:    focusFile{Round: 1, ExcludeLenses: []string{"lensA"}, Focus: []string{"a directive"}},
			writeAt: 3,
		},
		{
			name: "UnparseableFileDegrades",
			file: focusFile{Round: 1},
			raw:  "---\nround: 1\nexclude_lenses: lensA\nfocus: []\n---\n",
		},
		{
			name:            "UnreadableFileDegrades",
			file:            focusFile{Round: 1},
			directoryAtPath: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeAt := tt.writeAt
			if writeAt == 0 {
				writeAt = tt.file.Round
			}
			path := writeFocusFile(t, dir, writeAt, tt.file)
			if tt.raw != "" {
				if err := os.WriteFile(path, []byte(tt.raw), 0o644); err != nil {
					t.Fatalf("WriteFile(%s): %v", path, err)
				}
			}
			if tt.directoryAtPath {
				if err := os.Remove(path); err != nil {
					t.Fatalf("Remove(%s): %v", path, err)
				}
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatalf("Mkdir(%s): %v", path, err)
				}
			}
			readRound := tt.readRound
			if readRound == 0 {
				readRound = writeAt
			}

			got := readRoundFocus("bouncer", dir, readRound)

			wantDirective := ""
			if tt.wantHydrated {
				wantDirective = path
			}
			assertFocus(t, got, tt.wantExclude, wantDirective)
		})
	}
}
