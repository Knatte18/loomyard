// plandefault.go declares which row a plan that names no language is of.

package langtable

// NoLanguage is the name of the row a hub that lists no language is of.
const NoLanguage = "none"

// PlanDefault says which row a plan that names no language is of, by whether its hub lists a language.
// The zero value is the default of a hub that does.
type PlanDefault int

const (
	// HubWithLanguages is the default in a hub that lists a language, and for a reader that knows no hub.
	HubWithLanguages PlanDefault = iota
	// HubWithoutLanguages is the default in a hub that lists none.
	HubWithoutLanguages
)

// Language returns the name of the row a plan that names no language is of.
func (d PlanDefault) Language() string {
	if d == HubWithoutLanguages {
		return NoLanguage
	}
	return AbsentPlanLanguage
}
