// passages.go decides which passages of the writer's prompt a run cannot need, from its entry's labels and its config.
// A passage is left out only when these rule its case out.

package darnengine

import (
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// onlyWritesReport reports whether the run of an entry with labels changes nothing but its report, so it touches no test.
// It holds for a dossier run, and for a run that commits a report when research is its entry's only type label.
func onlyWritesReport(labels []string, vocabulary boardengine.Vocabulary, cfg Config) bool {
	if cfg.Dossier {
		return true
	}
	return cfg.ReportDir != "" && slices.Equal(typeLabels(labels, vocabulary), []string{boardengine.LabelResearch})
}

// typeLabels returns the labels that vocabulary configures as types, in order.
func typeLabels(labels []string, vocabulary boardengine.Vocabulary) []string {
	var types []string
	for _, label := range labels {
		if vocabulary.IsType(label) {
			types = append(types, label)
		}
	}
	return types
}
