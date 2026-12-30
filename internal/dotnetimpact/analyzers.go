// analyzers.go finds the projects whose build runs the code of another project, as a source generator's is run.

package dotnetimpact

import (
	"bytes"
	"encoding/xml"
	"slices"
	"strings"
)

// projectsThroughAnalyzers returns the projects that a change to the projects of changed reaches through generated code.
// They are those whose build runs one of changed as an analyzer, or an analyzer that references one of them,
// and every project that references such a project, directly or through others.
func (t scannedTree) projectsThroughAnalyzers(changed map[string]bool) map[string]bool {
	generated := map[string]bool{}
	for project, analyzers := range t.texts.analyzerReferences() {
		if slices.ContainsFunc(analyzers, func(analyzer string) bool {
			return changed[analyzer] || referencesAny(analyzer, t.references(), changed, map[string]bool{})
		}) {
			generated[project] = true
		}
	}
	return t.withUsers(generated)
}

// analyzerReferences returns the projects that each project references as an analyzer.
// A reference whose path cannot be resolved counts for each project whose path ends as it does.
func (t projectTexts) analyzerReferences() map[string][]string {
	return t.referencesOf(analyzerIncludes, projectsEndingAs)
}

// analyzerIncludes returns what a project file's project references of the output item type `Analyzer` include or update.
// A file that is no valid XML gives those before its fault.
func analyzerIncludes(project []byte) []string {
	var includes []string
	decoder := xml.NewDecoder(bytes.NewReader(project))
	for {
		token, err := decoder.Token()
		if err != nil {
			return includes
		}
		start, isStart := token.(xml.StartElement)
		if !isStart || start.Name.Local != projectReferenceItem {
			continue
		}
		var item msbuildElement
		if err := decoder.DecodeElement(&item, &start); err != nil {
			return includes
		}
		if strings.EqualFold(item.metadata("OutputItemType"), "Analyzer") {
			includes = append(includes, listEntries(item.metadata("Include"))...)
			includes = append(includes, listEntries(item.metadata("Update"))...)
		}
	}
}

// metadata returns the value that e, an MSBuild item, gives name as an attribute or as an element in it.
func (e msbuildElement) metadata(name string) string {
	for _, attribute := range e.Attributes {
		if strings.EqualFold(attribute.Name.Local, name) {
			return attribute.Value
		}
	}
	for _, child := range e.Children {
		if strings.EqualFold(child.XMLName.Local, name) {
			return strings.TrimSpace(child.Text)
		}
	}
	return ""
}
