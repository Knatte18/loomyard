// declarations.go finds the declarations of test code that a test reaches by name, whatever the language.

package impactset

import (
	"slices"
	"strings"
)

// Declaration is one declaration of test code: a function, a method, a variable, a type or another member.
type Declaration struct {
	// Name is the name that code uses the declaration by.
	Name string
	// Owner is the name of the type that holds a member; empty for a declaration its name alone reaches.
	Owner string
	// Text is what two versions of the declaration are compared by; empty for one whose own change does not count.
	Text string
	// Names are the identifiers the declaration holds.
	Names []string
}

// Declarations are declarations by name.
type Declarations map[string][]Declaration

// Add adds declaration.
func (d Declarations) Add(declaration Declaration) {
	d[declaration.Name] = append(d[declaration.Name], declaration)
}

// ReachedText returns the texts of the declarations that code holding the identifiers names reaches.
// A declaration is reached when names, or a reached declaration, holds its name and that of its owner.
// The text is the same whatever the order in which the declarations were added.
func (d Declarations) ReachedText(names []string) string {
	seen := map[string]bool{}
	// waiting holds the declarations whose name was seen before their owner's, by owner.
	waiting := map[string][]Declaration{}
	var texts []string
	queue := slices.Clone(names)
	reach := func(declaration Declaration) {
		if declaration.Text != "" {
			texts = append(texts, declaration.Text)
		}
		queue = append(queue, declaration.Names...)
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if seen[name] {
			continue
		}
		seen[name] = true
		for _, declaration := range d[name] {
			if declaration.Owner == "" || seen[declaration.Owner] {
				reach(declaration)
			} else {
				waiting[declaration.Owner] = append(waiting[declaration.Owner], declaration)
			}
		}
		for _, declaration := range waiting[name] {
			reach(declaration)
		}
	}
	slices.Sort(texts)
	return strings.Join(texts, "\n")
}
