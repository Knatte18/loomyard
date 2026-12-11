// export_test.go exposes the settlement table's class and action sets to the external tests.

package stopclass

import (
	"maps"
	"slices"
)

// Actions returns every action the settlement table holds a row for, in the order of its rows.
func Actions() []Action {
	return slices.Clone(actionOrder)
}

// TableActions returns the actions the settlement table holds an action row for, in no fixed order.
func TableActions() []Action {
	return slices.Collect(maps.Keys(actionTable))
}

// RowReports reports whether action's row has the orch report the action to the operator.
func RowReports(action Action) bool {
	return actionTable[action].reports
}

// RowEnforcement returns what enforces action's row: "code", or the repository path of the shipped file that holds it.
func RowEnforcement(action Action) string {
	return string(actionTable[action].enforcedBy)
}

// TableClasses returns the classes the settlement table holds a row for, in no fixed order.
func TableClasses() []Class {
	return slices.Collect(maps.Keys(table))
}
