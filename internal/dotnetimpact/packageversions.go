// packageversions.go tells whether a change to an MSBuild file only adds versions of packages the file did not name.

package dotnetimpact

import (
	"encoding/xml"
	"slices"
	"strings"
)

const (
	// packageVersionItem is the item that gives one package's version under central package management.
	packageVersionItem = "PackageVersion"
	itemGroupElement   = "ItemGroup"
)

// msbuildElement is one element of an MSBuild file, with everything in it but comments.
type msbuildElement struct {
	XMLName    xml.Name
	Attributes []xml.Attr       `xml:",any,attr"`
	Text       string           `xml:",chardata"`
	Children   []msbuildElement `xml:",any"`
}

// AddsOnlyPackageVersions reports whether head is base with nothing but `PackageVersion` items added.
// Both are the texts of an MSBuild file.
// Each added item names packages that no such item of base names, since a second one could change a version.
// Every such item of both names its packages literally.
// Layout and comments may differ.
func AddsOnlyPackageVersions(base, head []byte) bool {
	var before, after msbuildElement
	if xml.Unmarshal(base, &before) != nil || xml.Unmarshal(head, &after) != nil {
		return false
	}
	named := map[string]bool{}
	for _, name := range append(includedItems(base, packageVersionItem), attributeValues(base, packageVersionItem, "Update")...) {
		// Such a name may stand for any package.
		if strings.ContainsAny(name, "$@") {
			return false
		}
		named[strings.ToLower(name)] = true
	}
	return after.addsOnlyVersionsTo(before, named)
}

// addsOnlyVersionsTo reports whether e is base with nothing but versions added of packages that named lacks.
// named holds lower-case package names.
func (e msbuildElement) addsOnlyVersionsTo(base msbuildElement, named map[string]bool) bool {
	if e.XMLName != base.XMLName || !slices.Equal(e.Attributes, base.Attributes) || strings.TrimSpace(e.Text) != strings.TrimSpace(base.Text) {
		return false
	}
	next := 0
	for _, child := range e.Children {
		if next < len(base.Children) && child.addsOnlyVersionsTo(base.Children[next], named) {
			next++
			continue
		}
		if !child.holdsOnlyNewVersions(named) {
			return false
		}
	}
	return next == len(base.Children)
}

// holdsOnlyNewVersions reports whether e is a `PackageVersion` item of packages that named lacks.
// A group of such items counts too.
// named holds lower-case package names.
func (e msbuildElement) holdsOnlyNewVersions(named map[string]bool) bool {
	switch e.XMLName.Local {
	case itemGroupElement:
		return !slices.ContainsFunc(e.Children, func(child msbuildElement) bool { return !child.holdsOnlyNewVersions(named) })
	case packageVersionItem:
		return slices.ContainsFunc(e.Attributes, func(attribute xml.Attr) bool {
			return attribute.Name.Local == "Include" && !slices.ContainsFunc(strings.Split(attribute.Value, ";"), func(name string) bool {
				return strings.ContainsAny(name, "$@") || named[strings.ToLower(strings.TrimSpace(name))]
			})
		})
	}
	return false
}
