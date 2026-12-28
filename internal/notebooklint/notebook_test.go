// notebook_test.go checks the strip of one notebook's text: what it clears, what it keeps and how it writes the result.

package notebooklint_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/notebooklint"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// leanNotebook is a notebook as nbformat writes it, with a markdown cell and a code cell that holds nothing.
const leanNotebook = `{
 "cells": [
  {
   "cell_type": "markdown",
   "metadata": {},
   "source": [
    "# Title <b>&</b>"
   ]
  },
  {
   "cell_type": "code",
   "execution_count": null,
   "metadata": {
    "scale": 1.50
   },
   "outputs": [],
   "source": [
    "print(\"æøå\")"
   ]
  }
 ],
 "metadata": {},
 "nbformat": 4,
 "nbformat_minor": 5
}
`

func TestStripOutputs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	withOutputs := strings.Replace(leanNotebook, `"outputs": [],`, `"outputs": [
    {
     "name": "stdout",
     "output_type": "stream",
     "text": [
      "æøå\n"
     ]
    }
   ],`, 1)
	withOutputs = strings.Replace(withOutputs, `"execution_count": null`, `"execution_count": 3`, 1)
	countOnly := strings.Replace(leanNotebook, `"execution_count": null`, `"execution_count": 7`, 1)
	unsorted := "{\"nbformat\": 4, \"nbformat_minor\": 5, \"metadata\": {}, \"cells\": [{\"cell_type\": \"code\", \"source\": [], \"metadata\": {}, \"outputs\": [{\"output_type\": \"display_data\", \"data\": {}, \"metadata\": {}}], \"execution_count\": 1}]}"
	unsortedStripped := "{\n \"cells\": [\n  {\n   \"cell_type\": \"code\",\n   \"execution_count\": null,\n   \"metadata\": {},\n   \"outputs\": [],\n   \"source\": []\n  }\n ],\n \"metadata\": {},\n \"nbformat\": 4,\n \"nbformat_minor\": 5\n}\n"

	tests := []struct {
		name         string
		content      string
		want         string
		wantStripped bool
	}{
		{"OutputsAndCount_ClearedAndRewrittenAsNbformatWrites", withOutputs, leanNotebook, true},
		{"ExecutionCountAlone_Cleared", countOnly, leanNotebook, true},
		{"LeanNotebook_ReturnedByteForByte", leanNotebook, leanNotebook, false},
		{"OtherLayout_RewrittenSortedWithOneSpaceIndent", unsorted, unsortedStripped, true},
		{"MarkdownOnly_ReturnedAsItIs", `{"cells": [{"cell_type": "markdown", "metadata": {}, "source": []}], "nbformat": 4}`, `{"cells": [{"cell_type": "markdown", "metadata": {}, "source": []}], "nbformat": 4}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, stripped, err := notebooklint.StripOutputs([]byte(tt.content))
			if err != nil {
				t.Fatalf("StripOutputs() error = %v; want nil", err)
			}
			if string(got) != tt.want || stripped != tt.wantStripped {
				t.Errorf("StripOutputs() = %q, %v; want %q, %v", got, stripped, tt.want, tt.wantStripped)
			}
		})
	}

	refused := []struct {
		name      string
		content   string
		wantError string
	}{
		{"Nbformat3_IsAnError", `{"nbformat": 3, "worksheets": [{"cells": [{"cell_type": "code", "outputs": [{"output_type": "stream"}], "prompt_number": 1}]}]}`, "nbformat 3 notebook"},
		{"NotJSON_IsAnError", "not json", "not a notebook's JSON"},
		{"ConflictMarkerAfterTheNotebook_IsAnError", countOnly + "=======\n", "ends on line 25"},
		{"SecondNotebookAfterTheNotebook_IsAnError", countOnly + leanNotebook, "ends on line 25"},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, _, err := notebooklint.StripOutputs([]byte(tt.content)); err == nil || !strings.Contains(err.Error(), tt.wantError) {
				t.Errorf("StripOutputs() error = %v; want one containing %q", err, tt.wantError)
			}
		})
	}
}
